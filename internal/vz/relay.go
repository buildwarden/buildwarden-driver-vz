package vz

import (
	"context"
	"strings"

	"github.com/buildwarden/buildwarden/driver"
	"github.com/buildwarden/buildwarden/driver/relaysource"
)

// defaultRelaySource is the relay release a build runs when nothing names
// another: one release, moved by an ordinary change here, so that the relay
// a build gets does not depend on the day.
const defaultRelaySource = "https://github.com/buildwarden/buildwarden-relay/releases/" +
	"download/v1.0.0-dev.1/"

// relayEntry is the one entry this driver runs, and its default
// relay_shapes: the release's own Linux VM, a kernel and an initramfs. A
// binary entry would need an image the driver builds itself.
const relayEntry = "linux-vm/v1"

// byDefault is where a value nobody set comes from, as relaysource's
// messages put it.
const byDefault = "by the driver's default"

// relayChoice is the relay a build runs and the size of its VM, as the
// relay's five keys name them, in the kit's terms.
type relayChoice struct {
	// source is relay_source or the driver's default, and where the place
	// that set it.
	source, where string
	shapes        relaysource.Preference
	check         relaysource.Check
	memory, cpus  relaysource.VMSetting
}

// relaySettings reads the relay the settings set name; nil settings are none
// set. The kit has already refused a value that is not one. Nothing is
// downloaded.
func relaySettings(set driver.Settings) (relayChoice, error) {
	c := relayChoice{source: defaultRelaySource, where: byDefault,
		shapes: relaysource.Preference{Entries: []string{relayEntry}, Where: byDefault}}
	if set == nil {
		return c, nil
	}
	if v, ok := set.String("relay-source"); ok {
		c.source, c.where = v, inFile(set, "relay-source")
	}
	var shapes []string
	if ok, err := set.Decode("relay-shapes", &shapes); err != nil {
		return relayChoice{}, err
	} else if ok {
		c.shapes = relaysource.Preference{Entries: shapes,
			Where: inFile(set, "relay-shapes")}
	}
	if v, ok := set.String("relay-verify"); ok {
		var err error
		c.check, err = relaysource.ParseCheck(v, inFile(set, "relay-verify"))
		if err != nil {
			return relayChoice{}, err
		}
	}
	c.memory = vmSetting(set, "relay-memory")
	c.cpus = vmSetting(set, "relay-cpus")
	return c, nil
}

// inFile is where a key was set, as relaysource's messages put it: they name
// the key themselves, so only the file is left of the source the kit gives,
// "<file> [table] key".
func inFile(set driver.Settings, name string) string {
	source := set.Source(name)
	if i := strings.LastIndex(source, " ["); i >= 0 {
		source = source[:i]
	}
	return "in " + source
}

func vmSetting(set driver.Settings, name string) relaysource.VMSetting {
	v, ok := set.Int(name)
	if !ok {
		return relaysource.VMSetting{}
	}
	return relaysource.VMSetting{Set: true, Value: v, Where: set.Source(name)}
}

// hostVMLimits is vmLimits; tests replace it.
var hostVMLimits = vmLimits

// size is the relay VM's size, which the kit decides (DRV-86), within the two
// limits this driver knows, Virtualization.framework's own: its validation
// would refuse more, without saying which key to change. r is nil before the
// relay was got, in the probe of run and in doctor.
func (c relayChoice) size(r *relaysource.Relay) (relaysource.VMSize, error) {
	cpus, memory, err := hostVMLimits()
	if err != nil {
		return relaysource.VMSize{}, err
	}
	const by = "Virtualization.framework allows on this Mac"
	return relaysource.CheckVMSize(relaysource.VMSizeRequest{Driver: "vz",
		Memory: c.memory, CPUs: c.cpus,
		MaxMemory: &relaysource.VMLimit{Max: memory, By: by},
		MaxCPUs:   &relaysource.VMLimit{Max: cpus, By: by},
		Relay:     r})
}

// getRelay is relaysource.Get; tests replace it.
var getRelay = relaysource.Get

// get gets the relay's files into dir, a directory of the build's own, from
// which the relay VM boots them: what relay_verify checked is what runs. No
// other source is tried when this one fails (GLOBAL-10).
func (c relayChoice) get(ctx context.Context, dir string,
	log func(string)) (*relaysource.Relay, error) {
	return getRelay(ctx, relaysource.Request{Source: c.source, Where: c.where,
		Shapes: c.shapes, Compatible: []string{relayEntry}, Arch: "arm64",
		Check: c.check, Dir: dir, CacheDir: driver.CacheDir(), Log: log})
}

// oldRelayFix is the fix of a relay that refuses a claim field it does not
// know: the relay is a release's, so another release is the remedy.
const oldRelayFix = "set relay_source to a newer relay release, or remove it to use " +
	"the driver's own"
