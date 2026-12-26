package vz

import "github.com/buildwarden/buildwarden/driver/drivercmd"

// relayCommands are the commands that read the relay's keys.
var relayCommands = []string{drivercmd.CmdRun, drivercmd.CmdDoctor}

// Settings are the vz driver's flags and keys
// (specs/driver-contract/v1.md, Configuration): the five keys of the relay's
// release and its VM's size, read in [driver.vz] and then in [driver]; and
// image prepare's --update.
var Settings = []drivercmd.Setting{
	{Name: "relay-source", Type: drivercmd.String, Common: "relay_source",
		Commands: relayCommands,
		Usage: "where the relay's release comes from, a path or an https URL " +
			"(default " + defaultRelaySource + ")"},
	{Name: "relay-shapes", Type: drivercmd.StringList, Common: "relay_shapes",
		Commands: relayCommands,
		Usage: "what to take from the relay's release, in order (default [\"" +
			relayEntry + "\"], the one entry this driver runs)"},
	{Name: "relay-verify", Type: drivercmd.String, Common: "relay_verify",
		Commands: relayCommands,
		Usage: "what to check of the relay's release: none (default), manifest or " +
			"sha256:<hex>"},
	{Name: "relay-memory", Type: drivercmd.Int, Common: "relay_memory_mb",
		Commands: relayCommands,
		Usage: "the relay VM's memory in MiB (default and least: what the relay's " +
			"release states)"},
	{Name: "relay-cpus", Type: drivercmd.Int, Common: "relay_cpus",
		Commands: relayCommands,
		Usage: "the relay VM's CPUs, from 1 (default 4, or half this Mac's, rounded " +
			"up, whichever is lower)"},
	{Name: "update", Type: drivercmd.Bool, Flag: "update",
		Commands: []string{drivercmd.CmdImagePrepare},
		Usage: "move to the newest supported OS release: restore it, or refresh " +
			"it when already prepared"},
}
