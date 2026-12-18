package main

import (
	"os"
	"path/filepath"
	"time"
)

// evidenceDir makes the run's evidence directory and returns its absolute
// path: out when it is given, else a new directory
// build-link-<UTC time>-<random> in the host's temporary directory
// (os.TempDir: $TMPDIR, on a Mac the user's own under /var/folders).
func evidenceDir(out string, now time.Time) (string, error) {
	if out == "" {
		stamp := now.UTC().Format("20060102T150405Z")
		dir, err := os.MkdirTemp("", "build-link-"+stamp+"-")
		if err != nil {
			return "", err
		}
		return filepath.Abs(dir)
	}
	abs, err := filepath.Abs(out)
	if err != nil {
		return "", err
	}
	return abs, os.MkdirAll(abs, 0o755)
}
