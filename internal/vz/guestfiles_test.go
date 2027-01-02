package vz

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/buildwarden/buildwarden/driver"
	"github.com/buildwarden/buildwarden/driver/drivercmd"
)

// haveWardenIO gives the driver a stand-in for the warden-io it embeds: a
// test build embeds none.
func haveWardenIO(t *testing.T, content string) {
	t.Helper()
	replace(t, &wardenIO, func() ([]byte, error) { return []byte(content), nil })
}

// junkBesideTheDriver puts a file of the name the driver once looked for
// beside itself there, beside the running test binary.
func junkBesideTheDriver(t *testing.T) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(filepath.Dir(exe), "warden-io-darwin-arm64")
	if err := os.WriteFile(p, []byte("junk"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(p) })
}

// A driver built without its guest files, as this test binary is, refuses
// every build, doctor and image-prepare on a Mac, whatever lies beside it:
// before its signature or root is asked about, and before anything is made.
// What needs no Mac works.
func TestNoGuestFiles(t *testing.T) {
	junkBesideTheDriver(t)
	t.Setenv("HOME", t.TempDir()) // the image cache prepare and list use
	replace(t, &platformCheck, func() error { return nil })
	replace(t, &signatureCheck, func() error {
		t.Error("the signature was asked about")
		return nil
	})
	start := &driver.Start{BuildID: reapID, TempDir: filepath.Join(t.TempDir(), "tmp"),
		StateFile: filepath.Join(t.TempDir(), "state")}
	streams := drivercmd.Streams{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	_, runErr := run(context.Background(), start, nil)
	_, doctorErr := doctor(context.Background(), &drivercmd.DoctorRequest{Streams: streams})
	_, prepareErr := prepare(context.Background(),
		&drivercmd.PrepareRequest{OS: imageOS, Streams: streams})
	for name, err := range map[string]error{"the probe": preflight(context.Background(),
		start), "run": runErr, "doctor": doctorErr, "image-prepare": prepareErr} {
		if msgOf(err) != "this warden-driver-vz was built without its guest files" ||
			fixOf(err) != "build it with 'make build' in buildwarden-driver-vz, which "+
				"embeds them" {
			t.Errorf("%s: %q (%s)", name, msgOf(err), fixOf(err))
		}
	}
	for _, p := range []string{start.TempDir, start.StateFile, DefaultCacheDir()} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a refusal made %s (%v)", p, err)
		}
	}

	if d := Command().Describe; d.Name != "vz" || len(d.Guests) == 0 {
		t.Errorf("describe = %+v", d)
	}
	if _, err := list(context.Background(),
		&drivercmd.ListRequest{Streams: streams}); err != nil {
		t.Errorf("image-list: %v", err)
	}
	if _, _, err := verify(context.Background(),
		&drivercmd.VerifyRequest{Streams: streams}); err != nil {
		t.Errorf("image-verify: %v", err)
	}
}

// Off a Mac the host is what refuses, not the missing guest files, whose fix
// would not help there.
func TestTheHostRefusesFirst(t *testing.T) {
	if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
		t.Skip("this host is one the driver runs on")
	}
	if err := checkPlatform(); !strings.Contains(msgOf(err), "requires macOS on Apple Silicon") {
		t.Errorf("checkPlatform() = %v", err)
	}
}

// image-prepare installs the warden-io the driver embeds, and not the file
// beside the driver, as an executable, over the one of an image it refreshes.
func TestInstallWardenIO(t *testing.T) {
	junkBesideTheDriver(t)
	haveWardenIO(t, "embedded")
	mount := t.TempDir()
	p := filepath.Join(mount, "usr", "local", "bin", "warden-io")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("an older, longer warden-io"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installWardenIO(mount); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(p)
	if err != nil || string(got) != "embedded" {
		t.Errorf("the image has %q, %v", got, err)
	}
	if fi, err := os.Stat(p); err != nil || runtime.GOOS != "windows" &&
		fi.Mode().Perm() != 0o755 {
		t.Errorf("its mode is %v, %v", fi.Mode(), err)
	}
}
