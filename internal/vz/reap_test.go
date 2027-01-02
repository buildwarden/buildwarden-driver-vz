package vz

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/buildwarden/buildwarden/driver"
	"github.com/buildwarden/buildwarden/driver/drivercmd"
)

// fakeProcesses is a process table for reap's tests: the processes in it
// are live until killed.
type fakeProcesses struct {
	procs  []process
	killed []int
	// immortal are processes a kill does not end, and noKill ones it fails on.
	immortal, noKill map[int]bool
}

func (f *fakeProcesses) table() *processes {
	find := func(pid int) *process {
		for i := range f.procs {
			if f.procs[i].PID == pid {
				return &f.procs[i]
			}
		}
		return nil
	}
	return &processes{
		started: func(pid int) (string, bool, error) {
			if p := find(pid); p != nil {
				return p.Started, true, nil
			}
			return "", false, nil
		},
		executable: func(pid int) (string, error) {
			if p := find(pid); p != nil {
				return p.Executable, nil
			}
			return "", errors.New("no such process")
		},
		kill: func(pid int) error {
			if f.noKill[pid] {
				return errors.New("operation not permitted")
			}
			f.killed = append(f.killed, pid)
			if f.immortal[pid] {
				return nil
			}
			for i := range f.procs {
				if f.procs[i].PID == pid {
					f.procs = append(f.procs[:i], f.procs[i+1:]...)
					break
				}
			}
			return nil
		},
	}
}

const reapID = "k3v9x2ab"

// deadBuild is what a killed build left under a fresh root: its work
// directory with a disk clone, and a state file naming run.
func deadBuild(t *testing.T, run process) (root, workDir, stateFile string) {
	t.Helper()
	root = t.TempDir()
	workDir = filepath.Join(root, "warden-vz-"+reapID+"-1234")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "build-disk.img"), []byte("disk"),
		0o600); err != nil {
		t.Fatal(err)
	}
	stateFile = filepath.Join(t.TempDir(), "build-vz-"+reapID+".state")
	if err := drivercmd.SaveState(stateFile, state{Run: run, TmpRoot: root}); err != nil {
		t.Fatal(err)
	}
	return root, workDir, stateFile
}

func wantFixable(t *testing.T, err error, part string) {
	t.Helper()
	var fe *driver.FixableError
	if !errors.As(err, &fe) || fe.Fix == "" || !strings.Contains(fe.Msg, part) {
		t.Errorf("error %v, want a fixable error with a fix that names %q", err, part)
	}
}

// reap kills the surviving run process only when its ID, start time and
// executable all match the state file, and no other process: both VMs live in
// the run process and end with it. Then it removes the work directory. A
// second reap removes nothing.
func TestReapThreeWayMatch(t *testing.T) {
	run := process{PID: 4242, Started: "1700000000.000001",
		Executable: "/opt/warden/warden-driver-vz"}
	for _, tc := range []struct {
		name string
		live process
		kill bool
	}{
		{"all three match", run, true},
		{"another start time", process{PID: run.PID, Started: "1700000999.000000",
			Executable: run.Executable}, false},
		{"another executable", process{PID: run.PID, Started: run.Started,
			Executable: "/usr/bin/vim"}, false},
		{"another process ID", process{PID: 4243, Started: run.Started,
			Executable: run.Executable}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, workDir, stateFile := deadBuild(t, run)
			// The driver of another build in the same root is left alone, and so
			// is that build's work directory.
			other := process{PID: 5002, Started: "1", Executable: run.Executable}
			otherDir := filepath.Join(root, "warden-vz-zzzzzzzz-1")
			if err := os.Mkdir(otherDir, 0o700); err != nil {
				t.Fatal(err)
			}
			f := &fakeProcesses{procs: []process{tc.live, other}}
			var log bytes.Buffer
			removed, err := reapBuild(f.table(), &log, reapID, stateFile)
			if err != nil {
				t.Fatal(err)
			}
			wantKilled, wantRemoved := []int(nil), 1
			if tc.kill {
				wantKilled, wantRemoved = []int{run.PID}, 2
			}
			if removed != wantRemoved || !slices.Equal(f.killed, wantKilled) {
				t.Errorf("removed %d and killed %v, want %d and %v\n%s", removed,
					f.killed, wantRemoved, wantKilled, log.String())
			}
			if _, err := os.Stat(workDir); !os.IsNotExist(err) {
				t.Errorf("the work directory is left: %v", err)
			}
			if _, err := os.Stat(otherDir); err != nil {
				t.Errorf("another build's work directory: %v", err)
			}
			if again, err := reapBuild(f.table(), &log, reapID, stateFile); err != nil ||
				again != 0 {
				t.Errorf("a second reap removed %d, %v", again, err)
			}
		})
	}
}

// With no state file the build created nothing: reap removes nothing and
// looks nowhere, whatever the process table would answer.
func TestReapWithoutStateFile(t *testing.T) {
	removed, err := reapBuild(&hostProcesses, os.Stderr, reapID,
		filepath.Join(t.TempDir(), "none.state"))
	if removed != 0 || err != nil {
		t.Errorf("reap with no state file = %d, %v", removed, err)
	}
}

// reap never reports success for what it could not look at, kill or see
// gone: each is a fixable error, and the work directory is left for the
// next reap.
func TestReapFailures(t *testing.T) {
	run := process{PID: 4242, Started: "1700000000.000001",
		Executable: "/opt/warden/warden-driver-vz"}
	t.Run("a process that cannot be killed", func(t *testing.T) {
		_, workDir, stateFile := deadBuild(t, run)
		f := &fakeProcesses{procs: []process{run}, noKill: map[int]bool{run.PID: true}}
		_, err := reapBuild(f.table(), &bytes.Buffer{}, reapID, stateFile)
		wantFixable(t, err, "process 4242")
		if _, err := os.Stat(workDir); err != nil {
			t.Errorf("the work directory was removed over a live driver: %v", err)
		}
	})
	t.Run("a process that is not gone after the wait", func(t *testing.T) {
		saved := reapWait
		reapWait = 10 * time.Millisecond
		defer func() { reapWait = saved }()
		_, _, stateFile := deadBuild(t, run)
		f := &fakeProcesses{procs: []process{run}, immortal: map[int]bool{run.PID: true}}
		_, err := reapBuild(f.table(), &bytes.Buffer{}, reapID, stateFile)
		wantFixable(t, err, "is not gone")
	})
	t.Run("a process that cannot be looked up", func(t *testing.T) {
		_, _, stateFile := deadBuild(t, run)
		ps := (&fakeProcesses{}).table()
		ps.started = func(int) (string, bool, error) {
			return "", false, errors.New("denied")
		}
		_, err := reapBuild(ps, &bytes.Buffer{}, reapID, stateFile)
		wantFixable(t, err, "could not look at process 4242")
	})
	t.Run("a state file with no temporary directory", func(t *testing.T) {
		stateFile := filepath.Join(t.TempDir(), "s.state")
		if err := drivercmd.SaveState(stateFile, state{Run: run}); err != nil {
			t.Fatal(err)
		}
		_, err := reapBuild((&fakeProcesses{}).table(), &bytes.Buffer{}, reapID,
			stateFile)
		wantFixable(t, err, "names no temporary directory")
	})
}

// run saves the state file before the work directory exists (DRV-61): it
// names this process and the root the work directory is made in, also when
// the work directory then cannot be made.
func TestStateSavedBeforeWorkDir(t *testing.T) {
	self := process{PID: os.Getpid(), Started: "1700000000.000001",
		Executable: "/opt/warden/warden-driver-vz"}
	f := &fakeProcesses{procs: []process{self}}
	d := &Driver{procs: f.table()}

	root := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "build.state")
	workDir, err := d.newWorkDir(&driver.BuildRequest{TempDir: root},
		&driver.Start{BuildID: reapID, StateFile: stateFile})
	if err != nil {
		t.Fatal(err)
	}
	var st state
	if found, err := drivercmd.LoadState(stateFile, &st); err != nil || !found ||
		st.Run != self || st.TmpRoot != root || filepath.Dir(workDir) != root {
		t.Errorf("state %+v (found %v, %v) for the work directory %s in %s", st, found,
			err, workDir, root)
	}

	// A root that cannot hold a directory: the state is there all the same.
	file := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(file, "tmp")
	stateFile = filepath.Join(t.TempDir(), "build.state")
	if _, err := d.newWorkDir(&driver.BuildRequest{TempDir: blocked},
		&driver.Start{BuildID: reapID, StateFile: stateFile}); err == nil {
		t.Fatal("a work directory was made under a file")
	}
	if found, err := drivercmd.LoadState(stateFile, &st); err != nil || !found ||
		st.TmpRoot != blocked {
		t.Errorf("no state before the work directory: %+v, found %v, %v", st, found, err)
	}

	// With no request tmpdir the root is the system's, as the build sees it.
	if got, err := tmpRoot(""); err != nil || got != filepath.Clean(os.TempDir()) {
		t.Errorf("tmpRoot(\"\") = %q, %v, want %q", got, err, os.TempDir())
	}
}
