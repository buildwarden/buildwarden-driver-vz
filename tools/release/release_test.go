//go:build linux

// Package release_test runs the steps of .github/workflows/release.yml that
// decide what a release publishes and refuses, as the workflow has them: bash
// and its tools are real, and GitHub, Go and Apple's tools are this test binary
// under their names. The real build and signature are the workflow's own dry
// run's to show, a real build with the file macos-vz's (AGENTS.md, Tests), and
// the real upload a release's. It is for Linux, as the publish job is.
package release_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	workflows = "../../.github/workflows"
	file      = "warden-driver-vz-darwin-arm64"
	entry     = "registry-entry-vz-darwin-arm64.json"
	licenses  = "third-party-licenses.txt"
	tag       = "v1.0.0-dev.1"
	commit    = "4969086b6ab58085da81e95b1d9d3154d5f76b39"
	repo      = "buildwarden/buildwarden-driver-vz"
)

// stands are the programs the test binary stands in for.
var stands = map[string]func(args []string, fault string) error{
	"gh": fakeGH, "codesign": fakeCodesign, "xcrun": fakeXcrun, "go": fakeGo,
	"make": fakeMake,
}

func TestMain(m *testing.M) {
	stand := stands[filepath.Base(os.Args[0])]
	if stand == nil {
		os.Exit(m.Run())
	}
	if err := stand(os.Args[1:], os.Getenv("FAULT")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func fakeCodesign(args []string, fault string) error {
	if args[0] == "--verify" && fault == "a broken signature" {
		return fmt.Errorf("codesign: invalid signature")
	}
	if args[0] == "-d" && fault != "no entitlement" {
		fmt.Println("\t[Key] com.apple.security.virtualization")
	}
	return nil
}

// fakeXcrun is xcrun vtool -show-build <file>.
func fakeXcrun(_ []string, fault string) error {
	minos := "13.0"
	if fault == "the builder's own macOS" {
		minos = "26.0"
	}
	fmt.Printf(" platform MACOS\n    minos %s\n      sdk 26.5\n", minos)
	return nil
}

// fakeGo is go version -m <file>, and go tool driver-release check-tag <tag>,
// which prints the version of a tag that may be released.
func fakeGo(args []string, fault string) error {
	if args[0] == "tool" {
		if !slices.Equal(args[1:], []string{"driver-release", "check-tag", tag}) {
			return fmt.Errorf("go %q is not the tag's check", args)
		}
		if fault == "a tag of another branch" {
			return fmt.Errorf("driver-release: the tag releases nothing")
		}
		fmt.Println(strings.TrimPrefix(tag, "v"))
		return nil
	}
	revision, modified := commit, "false"
	switch fault {
	case "another commit":
		revision = strings.Repeat("0", 40)
	case "a changed tree":
		modified = "true"
	}
	fmt.Printf("\tbuild\tvcs.revision=%s\n\tbuild\tvcs.modified=%s\n", revision, modified)
	return nil
}

// fakeMake is make for the two targets that check the file the build made.
func fakeMake(args []string, fault string) error {
	switch strings.Join(args, " ") {
	case "test-assets":
		if fault == "the embedded files are wrong" {
			return fmt.Errorf("make: test-assets failed")
		}
	case "driver-conformance DRIVER_CONFORMANCE_FLAGS=--tier static":
		if fault == "the static checks fail" {
			return fmt.Errorf("make: driver-conformance failed")
		}
	default:
		return fmt.Errorf("make %q is no check of a release", args)
	}
	return nil
}

// release is a release of the tag as GitHub has it: its files, by name.
type release struct {
	Draft  bool
	Edit   string // how it was published
	Assets map[string]string
}

func digest(data string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(data))) }

// fakeGH answers the publish job's calls from GITHUB_STATE, printing what the
// job's --jq makes of GitHub's answer. A release's ID is its place there.
func fakeGH(args []string, fault string) error {
	state := os.Getenv("GITHUB_STATE")
	releases, err := load(state)
	if err != nil {
		return err
	}
	switch {
	case args[0] == "api" && args[1] == "--paginate":
		for i, r := range releases {
			fmt.Println(r.Draft, i)
		}
		return nil
	case args[0] == "api": // --method DELETE repos/<repo>/releases/<id>
		id, err := strconv.Atoi(filepath.Base(args[3]))
		if err != nil || !releases[id].Draft {
			return fmt.Errorf("deleting %s: %v, or it is published", args[3], err)
		}
		return save(state, slices.Delete(releases, id, id+1))
	case args[1] == "create":
		if len(releases) != 0 || !slices.Contains(args, "--draft") {
			return fmt.Errorf("gh %v, with %d releases there", args, len(releases))
		}
		r := release{Draft: true, Assets: map[string]string{}}
		for _, path := range args {
			if !strings.HasPrefix(path, "./") {
				continue
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if fault == "a damaged upload" {
				data = data[1:]
			}
			r.Assets[filepath.Base(path)] = string(data)
			if fault == "the network, in the upload" {
				break
			}
		}
		if err := save(state, []release{r}); err != nil || fault != "the network, in the upload" {
			return err
		}
		return fmt.Errorf("gh: connection reset")
	case args[1] == "view":
		for name, data := range releases[0].Assets {
			fmt.Printf("%s  %s\n", digest(data), name)
		}
		return nil
	}
	if fault == "the network, in the publishing" {
		return fmt.Errorf("gh: connection reset")
	}
	releases[0].Draft = false
	releases[0].Edit = strings.Join(args[3:], " ")
	return save(state, releases)
}

func load(state string) (releases []release, err error) {
	data, err := os.ReadFile(state)
	if err == nil {
		err = json.Unmarshal(data, &releases)
	}
	return releases, err
}

func save(state string, releases []release) error {
	data, err := json.Marshal(releases)
	if err != nil {
		return err
	}
	return os.WriteFile(state, data, 0o644)
}

// step is the script of release.yml's step of that name: the lines under its
// run, which are indented by ten. Between the two may be an id and an env, and
// nothing that would let the step be skipped or fail unseen. An expression of GitHub's in one would be
// text of a tag's or a pull request's that the shell runs, so none may be.
func step(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(workflows, "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	head := regexp.MustCompile(`(?m)^      - name: ` + regexp.QuoteMeta(name) +
		`\n(        id: .*\n)?(        env:\n(          .*\n)+)?        run: \|\n`).FindIndex(data)
	if head == nil {
		t.Fatalf("release.yml has no step %q with a script", name)
	}
	rest := string(data[head[1]:])
	var script strings.Builder
	for line := range strings.Lines(rest) {
		text, ok := strings.CutPrefix(line, "          ")
		if !ok {
			break
		}
		script.WriteString(text)
	}
	if script.Len() == 0 || strings.Contains(script.String(), "${{") {
		t.Fatalf("the script of %q is empty or has an expression: %s", name, script.String())
	}
	return script.String()
}

// scene is the workspace of a job, with the files the build left in release/,
// and GitHub's releases.
type scene struct {
	t   *testing.T
	dir string
	env []string
}

func newScene(t *testing.T, tag string, releases ...release) *scene {
	t.Helper()
	s := &scene{t: t, dir: t.TempDir()}
	bin := filepath.Join(s.dir, "bin")
	for _, d := range []string{bin, filepath.Join(s.dir, "release")} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for name := range stands {
		if err := os.Symlink(exe, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(s.dir, "github.json")
	if err := save(state, releases); err != nil {
		t.Fatal(err)
	}
	s.env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "RUNNER_TEMP="+s.dir,
		"GITHUB_STATE="+state, "GH_REPO="+repo, "TAG="+tag, "SHA="+commit)
	s.write(file, "the driver")
	s.write(licenses, "texts")
	s.write(entry, `{"location": "https://github.com/`+repo+`/releases/download/`+tag+"/"+
		file+"#sha256:"+digest("the driver")+`"}`)
	return s
}

func (s *scene) write(name, content string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.dir, "release", name), []byte(content),
		0o644); err != nil {
		s.t.Fatal(err)
	}
}

// run runs the steps one after another, as a job does, up to one that fails:
// what they printed, and whether all passed. The shell is GitHub's for
// "shell: bash".
func (s *scene) run(fault string, steps ...string) (string, bool) {
	s.t.Helper()
	var printed strings.Builder
	for _, name := range steps {
		cmd := exec.Command("bash", "--noprofile", "--norc", "-eo", "pipefail", "-c",
			step(s.t, name))
		cmd.Dir, cmd.Env = filepath.Join(s.dir, "release"), append(s.env, "FAULT="+fault)
		out, err := cmd.CombinedOutput()
		printed.Write(out)
		if err != nil {
			return printed.String(), false
		}
	}
	return printed.String(), true
}

func (s *scene) publish(fault string) (string, bool) {
	s.t.Helper()
	return s.run(fault, "Check the files", "Remove a failed run's draft", "Publish")
}

func (s *scene) releases() []release {
	s.t.Helper()
	releases, err := load(filepath.Join(s.dir, "github.json"))
	if err != nil {
		s.t.Fatal(err)
	}
	return releases
}

// wantPublished checks that GitHub has one release, published by edit with the
// three files as the build left them.
func (s *scene) wantPublished(edit string) {
	s.t.Helper()
	releases := s.releases()
	if len(releases) != 1 || releases[0].Draft || releases[0].Edit != edit {
		s.t.Fatalf("GitHub has %+v, want one release, published with %q", releases, edit)
	}
	assets := releases[0].Assets
	if names := slices.Sorted(maps.Keys(assets)); !slices.Equal(names,
		[]string{entry, licenses, file}) {
		s.t.Errorf("the release has %v", names)
	}
	if assets[file] != "the driver" {
		s.t.Errorf("the driver is %q", assets[file])
	}
}

// A pre-release is published as one and never the latest, a release as GitHub
// has one by default, the latest.
func TestPublishes(t *testing.T) {
	for tag, edit := range map[string]string{
		tag:      "--draft=false --prerelease --latest=false",
		"v1.2.0": "--draft=false",
	} {
		s := newScene(t, tag)
		if out, ok := s.publish(""); !ok {
			t.Fatalf("%s: %s", tag, out)
		}
		s.wantPublished(edit)
	}
}

// Whatever a failed run left is a draft, and the next run publishes the whole
// release in its place.
func TestRunsAgainAfterAFailure(t *testing.T) {
	for _, fault := range []string{"the network, in the upload", "a damaged upload",
		"the network, in the publishing"} {
		s := newScene(t, tag)
		if out, ok := s.publish(fault); ok || len(s.releases()) != 1 || !s.releases()[0].Draft {
			t.Fatalf("%s: passed %v, %+v, want a failure that leaves a draft: %s", fault, ok,
				s.releases(), out)
		}
		if out, ok := s.publish(""); !ok {
			t.Fatalf("after %s: %s", fault, out)
		}
		s.wantPublished("--draft=false --prerelease --latest=false")
	}
}

// A published release stays as it is.
func TestRefusesAReleasedTag(t *testing.T) {
	was := release{Edit: "before", Assets: map[string]string{file: "the first"}}
	s := newScene(t, tag, was)
	out, ok := s.publish("")
	now := s.releases()
	if ok || !strings.Contains(out, "is already released") || len(now) != 1 ||
		now[0].Edit != was.Edit || !maps.Equal(now[0].Assets, was.Assets) {
		t.Errorf("passed %v, GitHub has %+v: %s", ok, now, out)
	}
}

// Files that are not a release's three, or a driver that is not its entry's,
// make no release, not even a draft.
func TestRefusesOtherFiles(t *testing.T) {
	for name, change := range map[string]func(*scene) error{
		"no licences": func(s *scene) error {
			return os.Remove(filepath.Join(s.dir, "release", licenses))
		},
		"one more":       func(s *scene) error { s.write("another", "file"); return nil },
		"another driver": func(s *scene) error { s.write(file, "another"); return nil },
	} {
		s := newScene(t, tag)
		if err := change(s); err != nil {
			t.Fatal(err)
		}
		if out, ok := s.publish(""); ok || len(s.releases()) != 0 {
			t.Errorf("%s: passed %v, GitHub has %+v: %s", name, ok, s.releases(), out)
		}
	}
}

// A tag that check-tag refuses gives no version, and its failure stops the job
// that every other one needs. Only a dry run, which publishes nothing, goes on
// without asking it.
func TestChecksTheTag(t *testing.T) {
	const refusal = "a tag of another branch"
	for _, c := range []struct{ event, fault, want string }{
		{"push", "", "version=1.0.0-dev.1\n"},
		{"push", refusal, ""},
		{"pull_request", refusal, "version=0.0.0-dryrun\n"},
	} {
		s := newScene(t, tag)
		output := filepath.Join(s.dir, "output")
		if err := os.WriteFile(output, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		s.env = append(s.env, "EVENT="+c.event, "GITHUB_OUTPUT="+output)
		out, ok := s.run(c.fault, "Check the tag")
		got, err := os.ReadFile(output)
		if err != nil {
			t.Fatal(err)
		}
		if ok != (c.want != "") || string(got) != c.want {
			t.Errorf("%s, %q: passed %v with %q, want %q: %s", c.event, c.fault, ok, got,
				c.want, out)
		}
	}
}

// The build job stops at a file whose embedded guest file fails its test, or
// which fails the contract's static tier, so that neither is released.
func TestChecksTheFile(t *testing.T) {
	for fault, want := range map[string]string{
		"":                             "",
		"the embedded files are wrong": "test-assets failed",
		"the static checks fail":       "driver-conformance failed",
	} {
		out, ok := newScene(t, tag).run(fault, "Check the guest file inside",
			"Run the contract's static tier")
		if ok != (fault == "") || !strings.Contains(out, want) {
			t.Errorf("%q: passed %v, want %q in: %s", fault, ok, want, out)
		}
	}
}

// The build job stops at a driver that is not signed, is for another macOS
// than the documents say, or is not the commit's.
func TestChecksTheDriver(t *testing.T) {
	for fault, want := range map[string]string{
		"":                        "",
		"a broken signature":      "invalid signature",
		"no entitlement":          "is not signed with",
		"the builder's own macOS": "does not say that it is for macOS 13",
		"another commit":          "does not say that it was built from " + commit,
		"a changed tree":          "with nothing changed",
	} {
		out, ok := newScene(t, tag).run(fault, "Check the driver")
		if ok != (fault == "") || !strings.Contains(out, want) {
			t.Errorf("%q: passed %v, want %q in: %s", fault, ok, want, out)
		}
	}
}

// Only the release's build runs on a GitHub Mac, by the owner's word
// (docs/releasing.md); CI and the tests stay off them. A comment may name
// macOS. GitHub takes a label in any case.
func TestOnlyTheReleaseUsesAMac(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(workflows, "*.y*ml"))
	if err != nil {
		t.Fatal(err)
	}
	mac := regexp.MustCompile(`(?im)^[^#\n]*\b(macos|xcode)-(\d|latest).*$`)
	var found []string
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range mac.FindAllString(string(data), -1) {
			found = append(found, filepath.Base(path)+":"+line)
		}
	}
	if !slices.Equal(found, []string{"release.yml:    runs-on: macos-26"}) {
		t.Errorf("the lines with a GitHub Mac are %q, want the release's build alone", found)
	}
}
