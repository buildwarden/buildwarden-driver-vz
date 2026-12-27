// Package guestfiles holds the one file the driver puts into a macOS image:
// warden-io for darwin/arm64, the only guest. make assets writes it into this
// directory, untracked, and make build embeds it in the driver (build tag
// guestfiles). Nothing else in the driver finds it: no other place is looked
// in and nothing is built at run time.
package guestfiles

import "github.com/buildwarden/buildwarden/driver"

// What a driver built without its guest files says, in the words of every
// driver that embeds some.
const (
	Missing    = "this warden-driver-vz was built without its guest files"
	MissingFix = "build it with 'make build' in buildwarden-driver-vz, which embeds them"
)

// WardenIO returns the warden-io that image-prepare installs, or a fixable
// error from a driver built without it.
func WardenIO() ([]byte, error) {
	if wardenIO == nil {
		return nil, driver.Fixable(MissingFix, "%s", Missing)
	}
	return wardenIO, nil
}
