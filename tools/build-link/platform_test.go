package main

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/buildwarden/buildwarden-driver-vz/tools/build-link/report"
)

// TestPlatformSnapshot: the snapshot names the date and the guest's macOS it
// was taken on, and holds the five platform devices macos-vz's first run
// showed; what a run writes of the same guest is the same list, so that
// updating the snapshot is copying that file.
func TestPlatformSnapshot(t *testing.T) {
	snap := testSnapshot(t)
	if _, err := time.Parse(time.DateOnly, snap.Taken); err != nil {
		t.Errorf("taken %q: %v", snap.Taken, err)
	}
	if !strings.Contains(snap.Guest, "macOS") {
		t.Errorf("guest %q names no macOS version", snap.Guest)
	}
	seen := snapshotOf(testGuest(), snap.Guest, time.Date(2026, 12, 18, 23, 0, 0, 0,
		time.FixedZone("PST", -8*3600)))
	if seen.Taken != "2026-12-19" {
		t.Errorf("taken %q, want the UTC date 2026-12-19", seen.Taken)
	}
	ids := func(s platformSnapshot) []string {
		var out []string
		for _, d := range s.Devices {
			out = append(out, d.ID+" "+d.Class)
		}
		return out
	}
	if got, want := ids(seen), ids(snap); !slices.Equal(got, want) {
		t.Errorf("a run's snapshot %v, the program's %v", got, want)
	}
	var back platformSnapshot
	if err := json.Unmarshal(seen.marshal(), &back); err != nil ||
		!slices.Equal(ids(back), ids(seen)) || back.Devices[0].Attached[0] != "AppleUSBXHCI" {
		t.Errorf("a run's snapshot does not read back: %v %+v", err, back)
	}
	if got := snapshotOf(nil, "", time.Now()); len(got.Devices) != 0 {
		t.Errorf("no guest: %+v", got)
	}
	// The file a run writes has the shape of the program's, so that it can
	// be copied over it.
	file, err := os.ReadFile(platformFile)
	if err != nil {
		t.Fatal(err)
	}
	seen.Taken, seen.Guest = snap.Taken, snap.Guest
	for i := range seen.Devices {
		seen.Devices[i].Attached = nil
	}
	if string(seen.marshal()) != string(file) {
		t.Errorf("a run's snapshot is not in the file's form:\n%s\nwant\n%s",
			seen.marshal(), file)
	}
}

// TestJudgeDevices: the build's own devices and exactly the snapshot's pass,
// each platform device listed with what the guest attached to it; any
// other device, an Apple one included, fails naming it, as does a snapshot
// device the guest does not show, and the line says how to update it.
func TestJudgeDevices(t *testing.T) {
	snap := testSnapshot(t)
	l := judgeDevices(testGuest(), snap)
	if l.result != pass || l.what != devicesWhat {
		t.Fatalf("a sound guest: %s", l)
	}
	if len(l.notes) != 6 || !strings.HasPrefix(l.notes[0], "judged against the platform "+
		"snapshot of 2026-12-18 (guest ProductName: macOS ProductVersion: 27.2.1") ||
		l.notes[5] != "platform device pci106b,1a01@B (vendor 0x106b device 0x1a01 "+
			"class 0x0c03fe, attached AppleUSBXHCI)" ||
		l.notes[1] != "platform device pci106b,1a11@5 (vendor 0x106b device 0x1a11 "+
			"class 0xff0000, attached nothing)" {
		t.Errorf("notes %q", l.notes)
	}
	const update = "the snapshot no longer holds"
	for name, tc := range map[string]struct {
		change func(*report.Guest)
		want   string
	}{
		"a new Apple device": {func(g *report.Guest) {
			g.Devices = append(g.Devices, report.Device{Name: "pci106b,1a99@C",
				Vendor: 0x106b, Device: 0x1a99, Class: 0x078000,
				Drivers: []string{"AppleVirtIOConsole"}})
		}, "not the build's and not in the platform snapshot of 2026-12-18 (guest " +
			snap.Guest + "): pci106b,1a99@C (vendor 0x106b device 0x1a99 class " +
			"0x078000, attached AppleVirtIOConsole)"},
		"a platform device twice": {func(g *report.Guest) {
			g.Devices = append(g.Devices, testPlatform()[0])
		}, "pci106b,1a11@5 (vendor 0x106b device 0x1a11"},
		"a platform device gone": {func(g *report.Guest) {
			g.Devices = slices.DeleteFunc(g.Devices, func(d report.Device) bool {
				return d.Device == 0x1a0d
			})
		}, "in the platform snapshot of 2026-12-18 (guest " + snap.Guest +
			") but not shown: 106b:1a0d class 078000"},
		"a virtio socket": {func(g *report.Guest) {
			g.Devices = append(g.Devices, report.Device{Name: "pci1af4,1053@3",
				Vendor: 0x1af4, Device: 0x1053, Drivers: []string{"AppleVirtIOSocket"}})
		}, "pci1af4,1053@3 (vendor 0x1af4 device 0x1053 class 0x000000, attached " +
			"AppleVirtIOSocket)"},
	} {
		g := testGuest()
		tc.change(g)
		l := judgeDevices(g, snap)
		if l.result != fail || !strings.Contains(l.detail, tc.want) {
			t.Errorf("%s: %s\nwant it to fail with %q", name, l, tc.want)
		}
		if last := l.notes[len(l.notes)-1]; !strings.HasPrefix(last, update) ||
			!strings.Contains(last, "tools/build-link/"+platformFile) {
			t.Errorf("%s: no update step under the line: %q", name, l.notes)
		}
	}
}
