package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/buildwarden/buildwarden-driver-vz/tools/build-link/report"
)

// The snapshot tests derive what they expect from the snapshot itself, and
// each runs twice: on the repository's snapshot, and on one a later run
// wrote (another date and macOS, a device gone, a new one, what the guest
// attached to each) put in its place, as the guide's update step does. So
// updating the snapshot is copying a run's file, and nothing else.

// forEachSnapshot runs test with the repository's snapshot, then with a
// run's copied over it.
func forEachSnapshot(t *testing.T, test func(*testing.T, platformSnapshot)) {
	t.Helper()
	repo := platformJSON
	run := runSnapshot(t, repo)
	if bytes.Equal(run, repo) {
		t.Fatal("a later run's snapshot is the repository's")
	}
	for _, tc := range []struct {
		name string
		file []byte
	}{{"the repository's snapshot", repo}, {"a run's snapshot copied over it", run}} {
		t.Run(tc.name, func(t *testing.T) {
			platformJSON = tc.file
			t.Cleanup(func() { platformJSON = repo })
			test(t, testSnapshot(t))
		})
	}
}

// runSnapshot is the file a later run writes, on another macOS whose guest
// shows the repository's platform devices but the first, and one more.
func runSnapshot(t *testing.T, repo []byte) []byte {
	t.Helper()
	var snap platformSnapshot
	if err := json.Unmarshal(repo, &snap); err != nil {
		t.Fatal(err)
	}
	g := soundGuest()
	plat := testPlatform(snap)
	if len(plat) > 0 {
		plat = plat[1:]
	}
	plat = append(plat, report.Device{Name: "pci106b,new@D", Vendor: appleVendor,
		Device: unusedID(snap), Class: 0xff0000})
	for i := range plat {
		plat[i].Drivers = []string{"AppleVirtIOPCITransport"}
	}
	g.Devices = append(g.Devices, plat...)
	return snapshotOf(g, "ProductName: macOS ProductVersion: 28.0 BuildVersion: 27A100",
		time.Date(2027, 9, 20, 18, 0, 0, 0, time.UTC)).marshal()
}

// testSnapshot is the snapshot the program is built with.
func testSnapshot(t *testing.T) platformSnapshot {
	t.Helper()
	s, err := platform()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// testPlatform is the platform devices of snap as a guest's probe reports
// them, each with what the snapshot says the guest attached to it. An ID or
// class not in the form a run writes reads as zero, which
// TestPlatformSnapshot fails.
func testPlatform(snap platformSnapshot) []report.Device {
	var out []report.Device
	for i, p := range snap.Devices {
		var d report.Device
		_, _ = fmt.Sscanf(p.ID, "%04x:%04x", &d.Vendor, &d.Device)
		_, _ = fmt.Sscanf(p.Class, "%06x", &d.Class)
		d.Name = fmt.Sprintf("pci%x,%x@%X", d.Vendor, d.Device, i+5)
		d.Drivers = p.Attached
		out = append(out, d)
	}
	return out
}

// testGuest is a sound build VM that shows the platform devices of snap.
func testGuest(snap platformSnapshot) *report.Guest {
	g := soundGuest()
	g.Devices = append(g.Devices, testPlatform(snap)...)
	return g
}

// unusedID is an Apple device ID the snapshot does not hold.
func unusedID(snap platformSnapshot) uint16 {
	id := uint16(0x1a99)
	for slices.ContainsFunc(snap.Devices, func(p platformDevice) bool {
		return p.ID == fmt.Sprintf("%04x:%04x", appleVendor, id)
	}) {
		id++
	}
	return id
}

// snapshotText is how the device line names snap.
func snapshotText(snap platformSnapshot) string {
	return "the platform snapshot of " + snap.Taken + " (guest " + snap.Guest + ")"
}

// notShown is the device line's part for snapshot devices a guest does not
// show.
func notShown(snap platformSnapshot, gone []platformDevice) string {
	if len(gone) == 0 {
		return ""
	}
	var ids []string
	for _, p := range gone {
		ids = append(ids, p.ID+" class "+p.Class)
	}
	return "; in " + snapshotText(snap) + " but not shown: " + strings.Join(ids, "; ")
}

// TestPlatformSnapshot: the snapshot names the date and the guest's macOS it
// was taken on, and is, byte for byte, the file a run writes of a guest that
// shows its devices, so that the one can be copied over the other.
func TestPlatformSnapshot(t *testing.T) {
	forEachSnapshot(t, testPlatformSnapshot)
	got := snapshotOf(nil, "", time.Date(2026, 12, 18, 23, 0, 0, 0,
		time.FixedZone("PST", -8*3600)))
	if got.Taken != "2026-12-19" || len(got.Devices) != 0 {
		t.Errorf("no guest, at 23:00 PST: %+v, want the UTC date 2026-12-19 and no device",
			got)
	}
}

func testPlatformSnapshot(t *testing.T, snap platformSnapshot) {
	taken, err := time.Parse(time.DateOnly, snap.Taken)
	if err != nil {
		t.Errorf("taken %q: %v", snap.Taken, err)
	}
	if !strings.Contains(snap.Guest, "macOS") {
		t.Errorf("guest %q names no macOS version", snap.Guest)
	}
	seen := snapshotOf(testGuest(snap), snap.Guest, taken.Add(12*time.Hour))
	if string(seen.marshal()) != string(platformJSON) {
		t.Errorf("not the file a run writes of its devices:\n%s\nthe run's:\n%s",
			platformJSON, seen.marshal())
	}
	var back platformSnapshot
	if err := json.Unmarshal(seen.marshal(), &back); err != nil || !reflect.DeepEqual(back, seen) {
		t.Errorf("a run's snapshot does not read back: %v\n%+v\n%+v", err, back, seen)
	}
}

// TestJudgeDevices: the build's own devices and exactly the snapshot's pass,
// each platform device listed with what the guest attached to it; any
// other device, an Apple one included, fails naming it, as does a snapshot
// device the guest does not show, and the line says how to update it.
func TestJudgeDevices(t *testing.T) {
	forEachSnapshot(t, testJudgeDevices)
}

func testJudgeDevices(t *testing.T, snap platformSnapshot) {
	plat := testPlatform(snap)
	l := judgeDevices(testGuest(snap), snap)
	if l.result != pass || l.what != devicesWhat {
		t.Fatalf("a sound guest: %s", l)
	}
	want := []string{"judged against " + snapshotText(snap)}
	for _, d := range plat {
		want = append(want, "platform device "+describe(d))
	}
	if !slices.Equal(l.notes, want) {
		t.Errorf("notes %q\nwant %q", l.notes, want)
	}
	newID := unusedID(snap)
	cases := map[string]struct {
		change func(*report.Guest)
		want   string
	}{
		"a new Apple device": {func(g *report.Guest) {
			g.Devices = append(g.Devices, report.Device{Name: "pci106b,new@C",
				Vendor: appleVendor, Device: newID, Class: 0x078000,
				Drivers: []string{"AppleVirtIOConsole"}})
		}, fmt.Sprintf("not the build's and not in %s: pci106b,new@C (vendor 0x106b "+
			"device %#04x class 0x078000, attached AppleVirtIOConsole)",
			snapshotText(snap), newID)},
		"a virtio socket": {func(g *report.Guest) {
			g.Devices = append(g.Devices, report.Device{Name: "pci1af4,1053@3",
				Vendor: 0x1af4, Device: 0x1053, Drivers: []string{"AppleVirtIOSocket"}})
		}, "pci1af4,1053@3 (vendor 0x1af4 device 0x1053 class 0x000000, attached " +
			"AppleVirtIOSocket)"},
	}
	if len(plat) > 0 {
		cases["a platform device twice"] = struct {
			change func(*report.Guest)
			want   string
		}{func(g *report.Guest) { g.Devices = append(g.Devices, plat[0]) },
			"not in " + snapshotText(snap) + ": " + describe(plat[0])}
		cases["a platform device gone"] = struct {
			change func(*report.Guest)
			want   string
		}{func(g *report.Guest) {
			g.Devices = slices.DeleteFunc(g.Devices, func(d report.Device) bool {
				return d.Name == plat[0].Name
			})
		}, notShown(snap, snap.Devices[:1])[2:]}
	}
	const update = "the snapshot no longer holds"
	for name, tc := range cases {
		g := testGuest(snap)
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
