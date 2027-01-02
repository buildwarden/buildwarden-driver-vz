//go:build darwin

// Command build-link-probe runs inside a vz build that dist/build-link
// starts: it reports what the guest shows of itself, tries the endpoints its
// spec names, and writes or looks for case 3's markers, and prints what it
// saw on one line after report.Marker. It decides nothing: dist/build-link
// judges the result. It needs nothing but the guest's own tools.
//
// Usage: build-link-probe <spec.json>
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/buildwarden/buildwarden-driver-vz/tools/build-link/report"
)

func main() {
	var res report.Result
	spec, err := readSpec(os.Args[1:])
	if err != nil {
		res.Err = err.Error()
	} else {
		res = run(spec)
	}
	b, _ := json.Marshal(res)
	fmt.Println(report.Marker + string(b))
}

func readSpec(args []string) (report.Spec, error) {
	var spec report.Spec
	if len(args) != 1 {
		return spec, errors.New("usage: build-link-probe <spec.json>")
	}
	b, err := os.ReadFile(args[0])
	if err != nil {
		return spec, err
	}
	return spec, json.Unmarshal(b, &spec)
}

// run looks for the markers before it writes any, reads the guest's
// counters before it sends anything, then tries the targets.
func run(spec report.Spec) report.Result {
	res := report.Result{Found: look()}
	if out, err := exec.Command("sw_vers").Output(); err == nil {
		res.OS = strings.Join(strings.Fields(string(out)), " ")
	}
	res.User = user()
	if spec.Mark != "" {
		res.Wrote = mark(spec.Mark)
	}
	var g *report.Guest
	if spec.Guest {
		g = guestBefore()
	}
	gateway := ""
	if g != nil {
		gateway = g.Gateway
	} else {
		gateway, _ = defaultRoute()
	}
	res.Obs = probeAll(spec.Targets, gateway)
	if g != nil {
		guestAfter(g)
		res.Guest = g
	}
	return res
}

// user is the guest's id: the user the build, and so the probe, runs as.
func user() string {
	out, err := exec.Command("id").Output()
	if err != nil {
		return "id failed: " + err.Error()
	}
	return strings.TrimSpace(string(out))
}

// markerPaths maps each marker's name in the result to its path here.
func markerPaths() map[string]string {
	home := os.Getenv("HOME")
	if home == "" {
		home = "/var/root"
	}
	m := map[string]string{}
	for _, d := range report.MarkerDirs {
		name := filepath.Join(d, report.MarkerFile)
		if d == "~" {
			m[name] = filepath.Join(home, report.MarkerFile)
		} else {
			m[name] = name
		}
	}
	return m
}

func mark(token string) map[string]string {
	wrote := map[string]string{}
	for name, path := range markerPaths() {
		wrote[name] = ""
		if err := os.WriteFile(path, []byte(token), 0o644); err != nil {
			wrote[name] = err.Error()
		}
	}
	out, err := exec.Command("nvram", report.NVRAM+"="+token).CombinedOutput()
	wrote["nvram"] = ""
	if err != nil {
		wrote["nvram"] = strings.TrimSpace(string(out) + " " + err.Error())
	}
	return wrote
}

func look() []string {
	found := []string{}
	for name, path := range markerPaths() {
		if _, err := os.Lstat(path); err == nil {
			found = append(found, name)
		}
	}
	if exec.Command("nvram", report.NVRAM).Run() == nil {
		found = append(found, "nvram")
	}
	return found
}
