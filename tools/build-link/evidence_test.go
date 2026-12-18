package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestEvidenceDir: without -out the evidence goes to a new directory in the
// host's temporary directory, so the binary make build-link writes at
// dist/build-link does not stand in its way; with -out it goes there.
func TestEvidenceDir(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	repo := t.TempDir()
	t.Chdir(repo)
	if err := os.Mkdir("dist", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("dist", "build-link"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 18, 16, 37, 41, 0, time.FixedZone("CET", 3600))
	first, err := evidenceDir("", now)
	if err != nil {
		t.Fatalf("the default beside a built dist/build-link: %v", err)
	}
	if filepath.Dir(first) != tmp ||
		!strings.HasPrefix(filepath.Base(first), "build-link-20261218T153741Z-") {
		t.Errorf("default %s, want build-link-20261218T153741Z-* in %s", first, tmp)
	}
	if fi, err := os.Stat(first); err != nil || !fi.IsDir() {
		t.Errorf("default %s not made: %v", first, err)
	}
	second, err := evidenceDir("", now)
	if err != nil || second == first {
		t.Errorf("a second run in the same second: %s, %v; the first's %s", second, err, first)
	}
	given, err := evidenceDir(filepath.Join("dist", "evidence", "run"), now)
	if err != nil {
		t.Fatalf("-out: %v", err)
	}
	if want := filepath.Join(repo, "dist", "evidence", "run"); given != want {
		t.Errorf("-out: %s, want %s", given, want)
	}
	if fi, err := os.Stat(given); err != nil || !fi.IsDir() {
		t.Errorf("-out %s not made: %v", given, err)
	}
}
