//go:build unix

package vz

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The file is Apple's and undocumented, so the driver writes, byte for byte, the
// one that was seen to work in a macOS 27.2.1 guest, testdata/Admin.plist. The
// fixture's certificate went with its build; the values are read from the file.
func TestTrustPlistIsTheOneThatWorked(t *testing.T) {
	want, err := os.ReadFile("testdata/Admin.plist")
	if err != nil {
		t.Fatal(err)
	}
	var hash [sha1.Size]byte
	if _, err := hex.Decode(hash[:], []byte("47B3BB262721C328BA36BB301F51790225BD9402")); err != nil {
		t.Fatal(err)
	}
	issuer, err := base64.StdEncoding.DecodeString("MDkxFDASBgNVBAoTC0J1aWxkV2FyZGVuMSEw" +
		"HwYDVQQDExhCdWlsZFdhcmRlbiBFcGhlbWVyYWwgQ0E=")
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := new(big.Int).SetString("e1020bbb721d70481ded22df45714e7c", 16)
	got, err := trustPlist(hash, issuer, serial,
		time.Date(2026, 12, 29, 18, 46, 58, 999, time.FixedZone("PST", -8*3600)))
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("got (%v)\n%s\nwant\n%s", err, got, want)
	}
}

// macOS compares the serial number's bytes as they are in the certificate: a first
// bit that is set has a zero byte before it, and 0 is one byte, not none.
func TestTrustPlistSerialNumbers(t *testing.T) {
	for serial, want := range map[string]string{
		"0": "00", "1": "01", "7f": "7f", "80": "0080", "ff": "00ff", "100": "0100",
		"7fffffffffffffffffffffffffffffffffffffff": "7fffffffffffffffffffffffffffffffffffffff",
		"80000000000000000000000000000000":         "0080000000000000000000000000000000",
	} {
		n, _ := new(big.Int).SetString(serial, 16)
		got, err := trustPlist([sha1.Size]byte{}, nil, n, time.Now())
		raw, _ := hex.DecodeString(want)
		if data := "<key>serialNumber</key><data>" + base64.StdEncoding.EncodeToString(raw) +
			"</data>"; err != nil || !bytes.Contains(got, []byte(data)) {
			t.Errorf("serial number %s: %v, no %s in\n%s", serial, err, data, got)
		}
	}
}

// relayCA is a certificate as the relay's is, in PEM and DER form.
func relayCA(t *testing.T) (certificate []byte, cert *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := new(big.Int).SetString("e1020bbb721d70481ded22df45714e7c", 16)
	tmpl := &x509.Certificate{SerialNumber: serial, IsCA: true, BasicConstraintsValid: true,
		Subject:   pkix.Name{Organization: []string{"BuildWarden"}, CommonName: "Ephemeral"},
		NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	if cert, err = x509.ParseCertificate(der); err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), cert
}

// The file's three names of a certificate are the certificate's own, and what is
// no certificate makes no file.
func TestTrustSettings(t *testing.T) {
	certificate, cert := relayCA(t)
	got, err := trustSettings(certificate, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{fmt.Sprintf("<key>%X</key>", sha1.Sum(cert.Raw)),
		"<data>" + base64.StdEncoding.EncodeToString(cert.RawIssuer) + "</data>"} {
		if !bytes.Contains(got, []byte(part)) {
			t.Errorf("no %s in\n%s", part, got)
		}
	}
	for name, bad := range map[string][]byte{
		"empty": nil, "no PEM": cert.Raw,
		"a key":         pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: cert.Raw}),
		"cut off":       pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw[:40]}),
		"no PEM at all": []byte("<html>"),
	} {
		if got, err := trustSettings(bad, time.Now()); err == nil {
			t.Errorf("%s: no error, and\n%s", name, got)
		}
	}
}

// fakeMac plays hdiutil and ps: one disk image, whose Data volume is a directory
// that is under the mount root while the image is attached, and nowhere else.
type fakeMac struct {
	image, mnt string
	volume     string // the Data volume while it is not mounted
	attached   bool
	attachErr  error
	attachSays string // printed by attach, in place of the devices
	busy       int    // how many detaches fail; with -force, only when negative
	pending    int    // for how many looks at ps a killed driver's hdiutil still attaches
	ran        []string
}

const devices = "/dev/disk4          \tGUID_partition_scheme          \t\n" +
	"/dev/disk4s2        \tApple_APFS                     \t\n" +
	"/dev/disk5          \tEF57347C-0000-11AA-AA11-0030654\t\n" +
	"/dev/disk5s5        \t41504653-0000-11AA-AA11-0030654\t%s\n"

func (m *fakeMac) mount() error {
	m.attached = true
	return os.Rename(m.volume, filepath.Join(m.mnt, "Data"))
}

func (m *fakeMac) run(name string, args ...string) (string, error) {
	line := name + " " + strings.Join(args, " ")
	m.ran = append(m.ran, line)
	switch {
	case name == "ps":
		if m.pending > 0 {
			m.pending--
			if m.pending == 0 { // seen once more, and attached by the next look
				defer func() { _ = m.mount() }()
			}
			return "/sbin/launchd\nhdiutil attach -nobrowse -mountroot " + m.mnt + " " +
				m.image + "\n", nil
		}
		return "/sbin/launchd\nhdiutil attach /Users/me/other/disk.img\n", nil
	case args[0] == "info":
		out := "framework       : 700\n" +
			"================================================\n" +
			"image-path      : /Users/me/other/disk.img\n" +
			"/dev/disk9\tGUID_partition_scheme\t\n"
		if m.attached {
			out += "================================================\n" +
				"image-path      : /private" + m.image + "\nshadow-path     : <none>\n" +
				fmt.Sprintf(devices, filepath.Join(m.mnt, "Data"))
		}
		return out, nil
	case args[0] == "attach":
		if m.attachErr != nil {
			return "", m.attachErr
		}
		if err := m.mount(); err != nil {
			return "", err
		}
		if m.attachSays != "" {
			return m.attachSays, nil
		}
		return fmt.Sprintf(devices, filepath.Join(m.mnt, "Data")), nil
	case strings.HasPrefix(line, "hdiutil detach /dev/disk4") && m.attached:
		forced := slices.Contains(args, "-force")
		if m.busy < 0 || m.busy > 0 && !forced {
			if m.busy > 0 {
				m.busy--
			}
			return "", errors.New("hdiutil detach: exit status 16: Resource busy")
		}
		m.attached = false
		return "", os.Rename(filepath.Join(m.mnt, "Data"), m.volume)
	}
	return "", fmt.Errorf("%s: not expected here", line)
}

// newFakeMac is a Mac with a build's work directory and its clone, and shorter
// waits.
func newFakeMac(t *testing.T, workDir string) *fakeMac {
	t.Helper()
	m := &fakeMac{image: filepath.Join(workDir, "build-disk.img"),
		mnt: filepath.Join(workDir, mountDir), volume: filepath.Join(t.TempDir(), "volume")}
	if err := os.MkdirAll(filepath.Join(m.volume, filepath.Dir(trustFile)), 0o755); err != nil {
		t.Fatal(err)
	}
	tool, tries, pause, settle, wait := macTool, detachTries, detachPause, detachSettle, reapWait
	t.Cleanup(func() {
		macTool, detachTries, detachPause, detachSettle, reapWait = tool, tries, pause, settle, wait
	})
	macTool, detachTries = m.run, 3
	detachPause, detachSettle, reapWait = time.Millisecond, 0, 20*time.Millisecond
	return m
}

// useFakeMac is newFakeMac for a whole build, which names its own work directory:
// the Mac learns the clone and where it is mounted from the attach. It tells log of
// each attach, and of the detach that ends one.
func useFakeMac(t *testing.T, log func(string)) *fakeMac {
	t.Helper()
	m := newFakeMac(t, "")
	macTool = func(name string, args ...string) (string, error) {
		if args[0] == "attach" {
			m.mnt, m.image = args[len(args)-2], args[len(args)-1]
			log("attach")
		}
		was := m.attached
		out, err := m.run(name, args...)
		if was && !m.attached {
			log("detach")
		}
		return out, err
	}
	return m
}

// The clone, and no other disk, is attached, gets the file and is detached before
// the guest can boot from it. The guest can read the file whatever the umask of
// the user who builds.
func TestTrustRelay(t *testing.T) {
	workDir := filepath.Join(t.TempDir(), "warden-vz-k3v9x2ab-1")
	if err := os.Mkdir(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	m := newFakeMac(t, workDir)
	m.busy = 2 // Spotlight reads the new disk for a moment
	defer unix.Umask(unix.Umask(0o077))
	certificate, cert := relayCA(t)
	if err := trustRelay(m.image, workDir, certificate); err != nil {
		t.Fatal(err)
	}
	want := []string{"hdiutil attach -nobrowse -mountroot " + m.mnt + " " + m.image,
		"hdiutil detach /dev/disk4", "hdiutil detach /dev/disk4", "hdiutil detach /dev/disk4"}
	if m.attached || !slices.Equal(m.ran, want) {
		t.Errorf("attached %v, ran %q, want %q", m.attached, m.ran, want)
	}
	file := filepath.Join(m.volume, trustFile)
	got, err := os.ReadFile(file)
	if err != nil || !bytes.Contains(got, fmt.Appendf(nil, "<key>%X</key>", sha1.Sum(cert.Raw))) {
		t.Errorf("the trust file: %v\n%s", err, got)
	}
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("the trust file's mode: %v, %v", fi, err)
	}
	if _, err := os.Stat(m.mnt); !os.IsNotExist(err) {
		t.Errorf("the mount directory is left: %v", err)
	}
}

// An image with trust settings of its own works as before: the relay's
// certificate takes their place in the clone.
func TestTrustRelayReplacesTheImagesOwn(t *testing.T) {
	workDir := t.TempDir()
	m := newFakeMac(t, workDir)
	file := filepath.Join(m.volume, trustFile)
	if err := os.WriteFile(file, []byte("the image's own"), 0o400); err != nil {
		t.Fatal(err)
	}
	certificate, _ := relayCA(t)
	if err := trustRelay(m.image, workDir, certificate); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); !bytes.HasPrefix(got, []byte("<?xml")) {
		t.Errorf("the trust file is %q", got)
	}
}

// Whatever fails, the build stops with an error that says what, and no disk stays
// attached, nor a mount directory.
func TestTrustRelayFailures(t *testing.T) {
	certificate, _ := relayCA(t)
	outside := filepath.Join(t.TempDir(), "of-the-macs")
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, m *fakeMac)
		cert   []byte
		want   string
	}{
		{name: "no certificate", cert: []byte("no"), want: "not in PEM form"},
		{name: "attach", want: "no mountable file systems", change: func(_ *testing.T, m *fakeMac) {
			m.attachErr = errors.New("hdiutil attach: exit status 1: no mountable file systems")
		}},
		{name: "attached with no known device", want: "named no disk: /dev/disk4 something else",
			change: func(_ *testing.T, m *fakeMac) { m.attachSays = "/dev/disk4\tsomething else\n" }},
		{name: "a macOS that keeps the file elsewhere", want: "writing /" + trustFile,
			change: func(t *testing.T, m *fakeMac) {
				if err := os.RemoveAll(filepath.Join(m.volume, "private/var/protected")); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "no Data volume", want: "writing /" + trustFile,
			change: func(_ *testing.T, m *fakeMac) {
				if err := os.RemoveAll(m.volume); err == nil {
					_ = os.WriteFile(m.volume, nil, 0o600)
				}
			}},
		// An image cannot have the driver write a file of the Mac's.
		{name: "a link out of the volume", want: "writing /" + trustFile,
			change: func(t *testing.T, m *fakeMac) {
				dir := filepath.Join(m.volume, filepath.Dir(trustFile))
				if err := errors.Join(os.Mkdir(outside, 0o755), os.Remove(dir),
					os.Symlink(outside, dir)); err != nil {
					t.Fatal(err)
				}
			}},
		// The guest does not boot from a disk that had to be forced off the Mac.
		{name: "detach", want: "Resource busy",
			change: func(_ *testing.T, m *fakeMac) { m.busy = 1000 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workDir := t.TempDir()
			m := newFakeMac(t, workDir)
			if tc.change != nil {
				tc.change(t, m)
			}
			if tc.cert == nil {
				tc.cert = certificate
			}
			err := trustRelay(m.image, workDir, tc.cert)
			wantFixable(t, err, tc.want)
			wantFixable(t, err, "making the relay's certificate trusted")
			if err != nil && strings.Contains(err.Error(), "\n") {
				t.Errorf("the error has more than one line: %q", err)
			}
			if _, err := os.Stat(m.mnt); m.attached || !os.IsNotExist(err) {
				t.Errorf("attached %v; the mount directory: %v", m.attached, err)
			}
			if left, _ := os.ReadDir(outside); len(left) != 0 {
				t.Errorf("a file was written outside the volume: %v", left)
			}
		})
	}
	t.Run("a disk that stays attached is named, with the command", func(t *testing.T) {
		workDir := t.TempDir()
		m := newFakeMac(t, workDir)
		m.busy = -1
		err := trustRelay(m.image, workDir, certificate)
		wantFixable(t, err, "still attached (/dev/disk4; hdiutil detach -force <disk>")
	})
}

// reap detaches the disk of a driver that was killed over it, before it removes
// the work directory the disk is mounted in: also one that the driver's hdiutil,
// which outlives it, only then attaches. No other image is touched.
func TestReapDetaches(t *testing.T) {
	run := process{PID: 4242, Started: "1700000000.000001",
		Executable: "/opt/warden/warden-driver-vz"}
	for name, tc := range map[string]struct{ attached, stuck bool }{
		"attached": {attached: true}, "still attaching": {}, "stuck": {attached: true, stuck: true},
	} {
		t.Run(name, func(t *testing.T) {
			_, workDir, stateFile := deadBuild(t, run)
			m := newFakeMac(t, workDir)
			if err := os.Mkdir(m.mnt, 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.attached {
				if err := m.mount(); err != nil {
					t.Fatal(err)
				}
			} else {
				m.pending = 3
			}
			if tc.stuck {
				m.busy = -1
			}
			var log bytes.Buffer
			removed, err := reapBuild((&fakeProcesses{}).table(), &log, reapID, stateFile)
			_, statErr := os.Stat(workDir)
			if tc.stuck {
				wantFixable(t, err, "still attached (/dev/disk4;")
				if removed != 0 || statErr != nil {
					t.Errorf("removed %d; the work directory: %v", removed, statErr)
				}
				return
			}
			if err != nil || removed != 1 || !os.IsNotExist(statErr) || m.attached {
				t.Errorf("removed %d, %v; the work directory: %v; attached %v\n%s", removed, err,
					statErr, m.attached, log.String())
			}
			// Detached whole, before anything of it was removed.
			if _, err := os.Stat(filepath.Join(m.volume, filepath.Dir(trustFile))); err != nil {
				t.Errorf("the volume: %v", err)
			}
			for _, line := range m.ran {
				if strings.HasPrefix(line, "hdiutil detach") && !strings.Contains(line, "/dev/disk4 ") {
					t.Errorf("another image was detached: %s", line)
				}
			}
		})
	}
}
