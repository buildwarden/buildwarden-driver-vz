package vz

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/buildwarden/buildwarden/driver"
	"github.com/buildwarden/buildwarden/driver/drivercmd"
	"github.com/buildwarden/buildwarden/driver/relaysource"
)

// replace makes *p v until the test ends.
func replace[T any](t *testing.T, p *T, v T) {
	t.Helper()
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

// settingsOf are command's settings from a config file with body, read
// through the kit as a build reads them, and the file.
func settingsOf(t *testing.T, command, body string) (driver.Settings, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "warden.toml")
	if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	set, err := drivercmd.ResolveRelay("vz", Settings,
		drivercmd.RelayKeys{Compatible: []string{relayEntry}}, command, nil, file, nil)
	if err != nil {
		t.Fatal(err)
	}
	return set, file
}

// useMac makes this host a Mac, and this a driver make build made, and gives a VM at most
// cpus and memory MiB.
func useMac(t *testing.T, cpus, memory int) {
	t.Helper()
	replace(t, &platformCheck, func() error { return nil })
	replace(t, &signatureCheck, func() error { return nil })
	haveWardenIO(t, "")
	replace(t, &hostVMLimits, func() (int, int, error) { return cpus, memory, nil })
}

func fixOf(err error) string {
	var fe *driver.FixableError
	if errors.As(err, &fe) {
		return fe.Fix
	}
	return ""
}

func msgOf(err error) string {
	var fe *driver.FixableError
	if errors.As(err, &fe) {
		return fe.Msg
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

// With nothing set the relay is the pinned release's Linux VM, of which
// nothing is checked (GLOBAL-12) and whose VM's size is the kit's to decide.
// Each key is read from [driver.vz] before [driver], for run and doctor
// alike, and replaces no default but its own.
func TestRelaySettings(t *testing.T) {
	const digest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	byDefaults := relayChoice{source: defaultRelaySource, where: byDefault,
		shapes: relaysource.Preference{Entries: []string{"linux-vm/v1"}, Where: byDefault}}
	if got, err := relaySettings(nil); err != nil || !reflect.DeepEqual(got, byDefaults) {
		t.Errorf("no settings: %+v, %v", got, err)
	}
	for _, command := range []string{drivercmd.CmdRun, drivercmd.CmdDoctor} {
		set, _ := settingsOf(t, command, "")
		if got, err := relaySettings(set); err != nil || !reflect.DeepEqual(got, byDefaults) {
			t.Errorf("%s, nothing set: %+v, %v", command, got, err)
		}

		set, file := settingsOf(t, command, "[driver]\nrelay_source = \"/other\"\n"+
			"relay_verify = \"manifest\"\nrelay_cpus = 3\nrelay_memory_mb = 700\n"+
			"[driver.vz]\nrelay_source = \"/srv/relay\"\n"+
			"relay_shapes = [\"linux-vm/v1\"]\nrelay_verify = \"sha256:"+digest+"\"\n"+
			"relay_memory_mb = 900\n")
		got, err := relaySettings(set)
		want := relayChoice{source: "/srv/relay", where: "in " + file,
			shapes: relaysource.Preference{Entries: []string{"linux-vm/v1"}, Where: "in " + file},
			check: relaysource.Check{Kind: relaysource.CheckSHA256, Digest: digest,
				Asked: "relay_verify = sha256:" + digest + " in " + file},
			memory: relaysource.VMSetting{Set: true, Value: 900,
				Where: file + " [driver.vz] relay_memory_mb"},
			cpus: relaysource.VMSetting{Set: true, Value: 3,
				Where: file + " [driver] relay_cpus"}}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s, the keys set:\n%+v, %v\nwant\n%+v", command, got, err, want)
		}
	}
}

// describe lists the relay's five keys for run and doctor, with no flag, and
// each key's help states its default.
func TestDescribeRelayKeys(t *testing.T) {
	desc, err := Command().Description()
	if err != nil {
		t.Fatal(err)
	}
	help := map[string]string{"driver.relay_source": defaultRelaySource,
		"driver.relay_shapes": `["linux-vm/v1"]`, "driver.relay_verify": "none (default)",
		"driver.relay_memory_mb": "default and least: what the relay's release states",
		"driver.relay_cpus":      "default 4, or half"}
	for _, k := range desc.Keys {
		want, ok := help[k.Key]
		if !ok {
			continue
		}
		delete(help, k.Key)
		if !strings.Contains(k.Usage, want) ||
			!slices.Equal(k.Commands, []string{"run", "doctor"}) {
			t.Errorf("%s for %v: %q does not say %q", k.Key, k.Commands, k.Usage, want)
		}
	}
	if len(help) != 0 {
		t.Errorf("describe lists no %v", help)
	}
	for _, f := range desc.Flags {
		if strings.HasPrefix(f.Name, "relay") {
			t.Errorf("the flag --%s", f.Name)
		}
	}
}

// The relay is asked of the kit for a VM on Apple Silicon, whatever this
// binary's own architecture, into the build's directory, as the one entry the
// driver runs.
func TestGetRelayRequest(t *testing.T) {
	var got relaysource.Request
	replace(t, &getRelay, func(_ context.Context, q relaysource.Request) (*relaysource.Relay,
		error) {
		q.Log("Downloading")
		got = q
		return nil, errors.New("stop")
	})
	c, _ := relaySettings(nil)
	c.check = relaysource.Check{Kind: relaysource.CheckManifest}
	var logged string
	if _, err := c.get(context.Background(), "/w", func(s string) { logged = s }); err == nil {
		t.Error("the kit's error is lost")
	}
	got.Log = nil
	want := relaysource.Request{Source: defaultRelaySource, Where: byDefault,
		Shapes: c.shapes, Compatible: []string{"linux-vm/v1"}, Arch: "arm64",
		Check: c.check, Dir: "/w", CacheDir: driver.CacheDir()}
	if !reflect.DeepEqual(got, want) || logged != "Downloading" {
		t.Errorf("asked %+v (logged %q), want %+v", got, logged, want)
	}
}

// The VM's size is what the kit decides from the two keys, the release's
// figure and Virtualization.framework's two limits on this Mac; without a
// relay, a memory nobody set is left open, and what is set is judged already.
func TestRelayVMSize(t *testing.T) {
	useMac(t, 8, 2048)
	rel := &relaysource.Relay{Entry: relayEntry, MemoryMiB: 512, Version: "9", Origin: "/r"}
	set := func(n int, where string) relaysource.VMSetting {
		return relaysource.VMSetting{Set: true, Value: n, Where: where}
	}
	// The kit's own default, which depends on this host's CPUs.
	kit, err := relaysource.CheckVMSize(relaysource.VMSizeRequest{Driver: "vz"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		c        relayChoice
		relay    *relaysource.Relay
		want     relaysource.VMSize
		msg, fix string
	}{
		{name: "unset", relay: rel, want: relaysource.VMSize{MemoryMiB: 512, CPUs: kit.CPUs}},
		{name: "unset, before the relay", want: relaysource.VMSize{CPUs: kit.CPUs}},
		{name: "set, at the limits", c: relayChoice{memory: set(2048, "m"), cpus: set(8, "c")},
			relay: rel, want: relaysource.VMSize{MemoryMiB: 2048, CPUs: 8}},
		{name: "too many CPUs", c: relayChoice{cpus: set(9, "f [driver] relay_cpus")},
			msg: "f [driver] relay_cpus: 9 is more than the 8 CPUs that " +
				"Virtualization.framework allows on this Mac", fix: "set it to 8 or less"},
		{name: "too much memory", c: relayChoice{memory: set(65536, "f [driver] relay_memory_mb")},
			msg: "f [driver] relay_memory_mb: 65536 is more than the 2048 MiB that " +
				"Virtualization.framework allows on this Mac", fix: "set it to 2048 or less"},
		{name: "below the release's figure", c: relayChoice{memory: set(256, "f")}, relay: rel,
			msg: "f: 256 MiB is below the floor of 512 MiB, which the relay release 9 from " +
				"/r states for linux-vm/v1", fix: "set it to 512 or more, or remove it to " +
				"use 512"},
	} {
		got, err := tc.c.size(tc.relay)
		if got != tc.want || msgOf(err) != tc.msg || fixOf(err) != tc.fix {
			t.Errorf("%s: %+v, %q (%s)", tc.name, got, msgOf(err), fixOf(err))
		}
	}
}

// The probe of run and doctor refuse a relay VM's size this Mac cannot give,
// with no relay asked for.
func TestSizeRefusedBeforeTheRelay(t *testing.T) {
	useMac(t, 8, 2048)
	replace(t, &getRelay, func(context.Context, relaysource.Request) (*relaysource.Relay,
		error) {
		t.Error("the relay was asked for")
		return nil, errors.New("asked")
	})
	for body, want := range map[string]string{
		"":                           "",
		"[driver]\nrelay_cpus = 9\n": "the 8 CPUs that Virtualization.framework allows",
		"[driver]\nrelay_memory_mb = 4096\n": "the 2048 MiB that Virtualization.framework " +
			"allows",
	} {
		vm := &driver.StartVM{DNS: []string{"9.9.9.9"}}
		run, _ := settingsOf(t, drivercmd.CmdRun, body)
		// An IPSW's URL, so that the probe needs no prepared image.
		probe := preflight(context.Background(), &driver.Start{
			Image: "https://example.com/r.ipsw", VM: vm, Settings: run})
		set, _ := settingsOf(t, drivercmd.CmdDoctor, body)
		_, doc := doctor(context.Background(), &drivercmd.DoctorRequest{VM: vm,
			Settings: set, Streams: drivercmd.Streams{Stdout: &strings.Builder{}}})
		for name, err := range map[string]error{"probe": probe, "doctor": doc} {
			if want == "" && err != nil || want != "" && !strings.Contains(msgOf(err), want) {
				t.Errorf("%s with %q: %v, want %q", name, body, err, want)
			}
		}
	}
}

const startLineText = "relay v9 started: mode vm, claim address 192.168.64.7:8301, " +
	"build interface eth0"

// The claim endpoint is read from the relay's start line (LINUXVM-20) alone,
// whatever a console puts around it, and no other line passes for one.
func TestRelayEndpoint(t *testing.T) {
	for line, want := range map[string]string{
		startLineText:                 "192.168.64.7:8301",
		startLineText + "\r":          "192.168.64.7:8301",
		"[    1.23] " + startLineText: "192.168.64.7:8301",
		"mode vm, at 10.0.0.9:8301":   "10.0.0.9:8301",
		"":                            "",
		"relay v9 started: mode native, claim address 192.168.64.7:8301": "",
		"relay v9 started: mode vm, claim address 192.168.64.7:83010":    "",
		"relay v9 started: mode vm, claim address 192.168.64.777:8301":   "",
		"relay v9 started: mode vm, claim address 0.0.0.0:8301":          "",
		"relay v9 started: mode vm, claim address [fd00::1]:8301":        "",
	} {
		got := ""
		if ep, ok := RelayEndpoint(line); ok {
			got = ep.String()
		}
		if got != want {
			t.Errorf("%q: %q, want %q", line, got, want)
		}
	}
}

// The start line is found however the console's bytes are cut, and only once
// it is whole; a later one changes nothing, and a console with none gives
// none.
func TestStartLineInChunks(t *testing.T) {
	text := "booting 192.168.64.1:8301\n" + startLineText + "\n" +
		strings.Replace(startLineText, "64.7", "64.8", 1) + "\nready\n"
	for size := 1; size <= len(text); size++ {
		s := newStartLine()
		for p := range slices.Chunk([]byte(text), size) {
			if n, err := s.Write(p); n != len(p) || err != nil {
				t.Fatalf("Write = %d, %v", n, err)
			}
		}
		select {
		case ep := <-s.found:
			if ep.String() != "192.168.64.7:8301" {
				t.Fatalf("in writes of %d: %s", size, ep)
			}
		default:
			t.Fatalf("in writes of %d: no start line", size)
		}
		if len(s.found) != 0 {
			t.Fatalf("in writes of %d: a second start line", size)
		}
	}
	for _, none := range []string{startLineText, // with no end yet
		strings.Repeat("x", 3*maxLine), "boot\npanic\n"} {
		s := newStartLine()
		_, _ = s.Write([]byte(none))
		if len(s.found) != 0 {
			t.Errorf("a start line in %.60q", none)
		}
		if len(s.line) > maxLine {
			t.Errorf("%d bytes of one line are kept", len(s.line))
		}
	}
}

// The end of the relay VM's one boot is found however the console's bytes are
// cut, and once: a panic by either of the lines that name it, a restart the
// kernel announces, and a reset nothing announces by the next boot's init. One
// boot has none, nor has one whose image prints its kernel's log.
func TestBootWatch(t *testing.T) {
	const boot = "[    0.08] Run /init as init process\r\ninit: keys: none\r\n"
	for _, tc := range []struct{ name, in, want string }{
		{"one boot", boot + startLineText + "\n[    0.9] reboot: Power down\n", ""},
		{"the kernel's log printed", boot + "<6>[    0.08] Run /init as init process\n", ""},
		{"a panic", "[    0.05] Kernel panic - not syncing: VFS: Unable to mount root fs\r\n",
			kernelPanicked},
		{"a panic after the relay's start", boot + startLineText +
			"\n[    9.1] Kernel panic - not syncing: Attempted to kill init!\n", kernelPanicked},
		// The image wrote to the console while the kernel said why.
		{"a panic whose first line is broken up", boot + "[    9.1] Kernel pa2026 INFO x\nnic - " +
			"not syncing: y\n[    9.2] ---[ end Kernel panic - not syncing: y ]---\n",
			kernelPanicked},
		{"a restart", boot + "[    0.9] reboot: Restarting system\r\n" + boot, kernelRestarted},
		{"a reset", boot + startLineText + "\n" + boot + boot, kernelBootedAgain},
		{"a reset, with the CPU in each line",
			strings.Repeat("[    0.08][    T1] Run /init as init process\n", 2), kernelBootedAgain},
	} {
		for size := 1; size <= len(tc.in); size++ {
			b := newBootWatch()
			for p := range slices.Chunk([]byte(tc.in), size) {
				_, _ = b.Write(p)
			}
			got := ""
			select {
			case got = <-b.ended:
			default:
			}
			if got != tc.want || len(b.ended) != 0 {
				t.Fatalf("%s, in writes of %d: %q, want %q once", tc.name, size, got, tc.want)
			}
		}
	}
}
