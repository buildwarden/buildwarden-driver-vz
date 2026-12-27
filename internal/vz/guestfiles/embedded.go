//go:build guestfiles

package guestfiles

import _ "embed"

// The file make assets wrote here. With the tag and the file absent, the
// build stops.
//
//go:embed warden-io-darwin
var wardenIO []byte
