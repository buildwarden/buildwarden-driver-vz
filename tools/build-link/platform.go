package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/buildwarden/buildwarden-driver-vz/tools/build-link/report"
)

// platformFile is the name of the snapshot of the virtual Mac's own
// platform devices, here and in a run's evidence.
const platformFile = "platform-devices.json"

// platformJSON is the snapshot: the PCI devices every macOS guest of
// Virtualization.framework shows beside those the build configures (its NIC,
// its disk and NVRAM, bridges), which come with the virtual Mac platform
// (VZMacPlatformConfiguration) and which no setting removes. It is a
// snapshot, as of the date and the guest's macOS it names: a guest that
// shows another device, or not one of these, fails case 2 saying so, and
// each run writes what it saw as platformFile in its evidence. Updating it
// is copying that file here, once each new device is read to be the
// platform's own and no channel to the host (docs/guide.md, "The build
// link").
//
//go:embed platform-devices.json
var platformJSON []byte

// platformSnapshot is platformJSON. Devices are matched by ID alone; class
// and attached say what each is, attached being the classes the guest
// attached to it when the snapshot was taken.
type platformSnapshot struct {
	Taken   string           `json:"taken"`
	Guest   string           `json:"guest"`
	Devices []platformDevice `json:"devices"`
}

type platformDevice struct {
	ID       string   `json:"id"`
	Class    string   `json:"class"`
	Attached []string `json:"attached,omitempty"`
}

// platform is the snapshot the program was built with.
func platform() (platformSnapshot, error) {
	var s platformSnapshot
	if err := json.Unmarshal(platformJSON, &s); err != nil {
		return s, fmt.Errorf("tools/build-link/%s: %w", platformFile, err)
	}
	return s, nil
}

// pciID is a device's vendor and device ID as the snapshot keeps it, the
// form lspci -n prints.
func pciID(d report.Device) string {
	return fmt.Sprintf("%04x:%04x", d.Vendor, d.Device)
}

// configured says whether the build configures d, or d is a bridge of the
// virtual platform: its NIC (a virtio NIC, the transitional or the modern
// ID), its disk and its NVRAM (Apple's virtio block ID, two of them), and
// what bridges them. Those are judged by count, not by the snapshot.
func configured(d report.Device) (net, block, ok bool) {
	switch {
	case d.Vendor == virtioVendor && slices.Contains(virtioNet, d.Device):
		return true, false, true
	case d.Vendor == appleVendor && d.Device == appleVirtioBlock:
		return false, true, true
	case d.Vendor != virtioVendor && d.Class>>16 == 0x06:
		return false, false, true
	}
	return false, false, false
}

// snapshotOf is what a guest shows beside the devices the build configures,
// as a snapshot taken now: the file a run writes to its evidence.
func snapshotOf(g *report.Guest, guestOS string, now time.Time) platformSnapshot {
	s := platformSnapshot{Taken: now.UTC().Format(time.DateOnly), Guest: guestOS,
		Devices: []platformDevice{}}
	if g == nil {
		return s
	}
	for _, d := range g.Devices {
		if _, _, ok := configured(d); !ok {
			s.Devices = append(s.Devices, platformDevice{ID: pciID(d),
				Class: fmt.Sprintf("%06x", d.Class), Attached: d.Drivers})
		}
	}
	slices.SortStableFunc(s.Devices, func(a, b platformDevice) int {
		return strings.Compare(a.ID, b.ID)
	})
	return s
}

// marshal is s as the snapshot's file holds it.
func (s platformSnapshot) marshal() []byte {
	b, _ := json.MarshalIndent(s, "", "  ")
	return append(b, '\n')
}
