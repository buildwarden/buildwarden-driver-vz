//go:build unix

// Package release_test runs release.sh, the Mac's half of a release, on any
// host: git and the shell are real, and GitHub, the build, Go and codesign are
// this test binary under their names. What it protects is what the script
// publishes and refuses; the real build and signature are macos-vz's to check
// (AGENTS.md, Tests), and the real upload is a release's.
package release_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	file     = "warden-driver-vz-darwin-arm64"
	entry    = "registry-entry-vz-darwin-arm64.json"
	licenses = "third-party-licenses.txt"
	tag      = "v1.0.0-dev.1"

	// identity is the caller's CODESIGN_IDENTITY, which does reach the build,
	// whole.
	identity = "Developer ID Application: A Person (0000000000)"
)

// callers are what the caller's shell may export and no command that builds,
// signs or checks the driver may see: each could change the file or skip a
// check. The last means nothing, so only an environment that is written in
// full, and not one with known names taken out, keeps it away.
var callers = map[string]string{
	"GOFLAGS": "-tags=other", "GOEXPERIMENT": "other", "GOARM64": "v9.0",
	"CGO_CPPFLAGS": "-DOTHER", "CC": "other-cc", "SDKROOT": "/other",
	"MAKEFLAGS": "i", "MFLAGS": "-i", "KIT": "example.invalid/kit",
	"WARDEN_TEST_CALLER": "1",
}

// stands are the programs the test binary stands in for.
var stands = map[string]func(args []string, fault string) error{
	"uname": fakeUname, "make": fakeMake, "go": fakeGo, "codesign": fakeCodesign,
	"gh": fakeGH,
}

func TestMain(m *testing.M) {
	name := filepath.Base(os.Args[0])
	stand := stands[name]
	if stand == nil {
		os.Exit(m.Run())
	}
	if name != "uname" {
		record(name + " " + strings.Join(os.Args[1:], " "))
	}
	fault, err := os.ReadFile(filepath.Join(standDir(), "fault"))
	if err == nil && (name == "make" || name == "go" || name == "codesign") {
		err = checkEnvironment()
	}
	if err == nil {
		err = stand(os.Args[1:], string(fault))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// standDir is the scratch directory of the test a stand-in runs in, which has
// the fault of the run and keeps github.json and calls. A stand-in finds it by
// its own place, first in PATH, as the script gives some of them no other
// variable of the test's.
func standDir() string { return filepath.Dir(filepath.SplitList(os.Getenv("PATH"))[0]) }

func checkEnvironment() error {
	for name := range callers {
		if value, ok := os.LookupEnv(name); ok {
			return fmt.Errorf("the caller's %s=%s reached the build", name, value)
		}
	}
	if got := os.Getenv("CODESIGN_IDENTITY"); got != identity {
		return fmt.Errorf("CODESIGN_IDENTITY is %q, want the caller's %q", got, identity)
	}
	return nil
}

func record(call string) {
	f, err := os.OpenFile(filepath.Join(standDir(), "calls"),
		os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		_, err = fmt.Fprintln(f, call)
	}
	if err != nil {
		panic(err)
	}
}

func fakeUname(args []string, fault string) error {
	switch {
	case args[0] == "-s":
		fmt.Println("Darwin")
	case fault == "an Intel Mac":
		fmt.Println("x86_64")
	default:
		fmt.Println("arm64")
	}
	return nil
}

// fakeMake is make -C <dir> <target> ...: build writes a driver whose content
// is what go version -m would say of it, with the version and the source it was
// built from.
func fakeMake(args []string, fault string) error {
	dir, target := args[1], args[2]
	if target == "driver-conformance" && fault == "the static checks fail" ||
		target == "test-assets" && fault == "the embedded files are wrong" {
		return fmt.Errorf("make: %s failed", target)
	}
	if target != "build" {
		return nil
	}
	commit, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		return err
	}
	source, err := os.ReadFile(filepath.Join(dir, "source"))
	if err != nil {
		return err
	}
	modified := "false"
	switch fault {
	case "another commit":
		commit = []byte(strings.Repeat("0", 40))
	case "a changed tree":
		modified = "true"
	}
	if err := os.Mkdir(filepath.Join(dir, "dist"), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "dist", "warden-driver-vz"),
		fmt.Appendf(nil, "%s %s\nvcs.revision=%s\nvcs.modified=%s\n", args[3], source,
			strings.TrimSpace(string(commit)), modified), 0o755)
}

// fakeGo is go version -m <file> and go tool driver-release <command> ....
func fakeGo(args []string, fault string) error {
	if args[0] == "version" {
		data, err := os.ReadFile(args[2])
		fmt.Printf("%s", data)
		return err
	}
	if got := os.Getenv("GOTOOLCHAIN"); got != "go1.26.3" {
		return fmt.Errorf("GOTOOLCHAIN is %q, want go.mod's go1.26.3", got)
	}
	if args[2] == "check-tag" {
		if fault == "a tag of another branch" {
			return fmt.Errorf("the tag %s is not on program/componentization", args[3])
		}
		fmt.Println(strings.TrimPrefix(args[3], "v"))
		return nil
	}
	// entry -name vz -o <dir> -url <base> <file>
	data, err := os.ReadFile(args[9])
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(args[6], entry),
		fmt.Appendf(nil, "%s/%s#%s", args[8], file, digest(data)), 0o644)
}

func fakeCodesign(args []string, fault string) error {
	if args[0] == "--verify" && fault == "a broken signature" {
		return fmt.Errorf("codesign: invalid signature")
	}
	if args[0] == "-d" && fault != "no entitlement" {
		fmt.Fprintln(os.Stderr, "com.apple.security.virtualization")
	}
	return nil
}

// release is a release of the tag as GitHub has it: its files, by name.
type release struct {
	Draft  bool
	Edit   string // how it was published
	Assets map[string]string
}

func digest(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

// fakeGH answers the script's calls from github.json, printing what the script's
// --jq makes of GitHub's answer. A release's ID is its place there.
func fakeGH(args []string, fault string) error {
	state := filepath.Join(standDir(), "github.json")
	data, err := os.ReadFile(state)
	if err != nil {
		return err
	}
	var releases []release
	if err := json.Unmarshal(data, &releases); err != nil {
		return err
	}
	switch {
	case args[0] == "api" && args[1] == "--paginate":
		for i, r := range releases {
			fmt.Println(r.Draft, i)
		}
		return nil
	case args[0] == "api":
		assets := releases[0].Assets
		for _, name := range slices.Sorted(maps.Keys(assets)) {
			if name == licenses {
				fmt.Println(name)
			} else {
				fmt.Println(name, digest([]byte(assets[name])))
			}
		}
		return nil
	case args[1] == "upload":
		for _, path := range args[6:] {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if fault == "a damaged upload" {
				data = data[1:]
			}
			releases[0].Assets[filepath.Base(path)] = string(data)
			if fault == "the network, in the upload" {
				err = fmt.Errorf("gh: connection reset")
			}
			if err := save(state, releases, err); err != nil {
				return err
			}
		}
		return nil
	}
	if fault == "the network, in the publishing" {
		return fmt.Errorf("gh: connection reset")
	}
	releases[0].Draft = false
	releases[0].Edit = strings.Join(args[5:], " ")
	return save(state, releases, nil)
}

// save writes the releases, then returns its error or, with none, then.
func save(state string, releases []release, then error) error {
	data, err := json.Marshal(releases)
	if err == nil {
		err = os.WriteFile(state, data, 0o644)
	}
	if err != nil {
		return err
	}
	return then
}

// scene is a checkout of the tag, with the stand-ins and GitHub's releases.
type scene struct {
	t             *testing.T
	dir, checkout string
	env           []string
}

func newScene(t *testing.T, tagged string, releases ...release) *scene {
	t.Helper()
	dir := t.TempDir()
	s := &scene{t: t, dir: dir, checkout: filepath.Join(dir, "checkout")}
	bin, tmp := filepath.Join(dir, "bin"), filepath.Join(dir, "tmp")
	script := filepath.Join(s.checkout, "tools", "release")
	for _, d := range []string{bin, tmp, script} {
		if err := os.MkdirAll(d, 0o755); err != nil {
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
	// The script's clone of GitHub is one of a bare repository here.
	hub := filepath.Join(dir, "hub")
	s.env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "TMPDIR="+tmp,
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=url."+hub+".insteadOf",
		"GIT_CONFIG_VALUE_0=https://github.com/buildwarden/buildwarden-driver-vz.git",
		"GOTOOLCHAIN=local", "CODESIGN_IDENTITY="+identity)
	for name, value := range callers {
		s.env = append(s.env, name+"="+value)
	}
	data, err := os.ReadFile("release.sh")
	if err != nil {
		t.Fatal(err)
	}
	s.write("tools/release/release.sh", string(data))
	s.write("go.mod", "module m\n\ngo 1.26.3\n")
	s.write("source", "tagged")
	s.git("init", "-q")
	s.git("add", ".")
	s.git("commit", "-q", "-m", "one")
	s.git("tag", tagged)
	s.git("clone", "-q", "--bare", ".", hub)
	if err := save(filepath.Join(dir, "github.json"), releases, nil); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *scene) write(name, content string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.checkout, name), []byte(content),
		0o755); err != nil {
		s.t.Fatal(err)
	}
}

func (s *scene) git(args ...string) {
	s.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = s.checkout, s.env
	if out, err := cmd.CombinedOutput(); err != nil {
		s.t.Fatalf("git %v: %v %s", args, err, out)
	}
}

// run runs the script with arg and the fault, returning what it printed and
// whether it exited 0. It must leave nothing in the temporary directory.
func (s *scene) run(arg, fault string) (string, bool) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.dir, "fault"), []byte(fault), 0o644); err != nil {
		s.t.Fatal(err)
	}
	cmd := exec.Command("tools/release/release.sh", arg)
	cmd.Dir, cmd.Env = s.checkout, s.env
	out, err := cmd.CombinedOutput()
	if left, _ := os.ReadDir(filepath.Join(s.dir, "tmp")); len(left) != 0 {
		s.t.Errorf("the script left %v in the temporary directory", left)
	}
	return string(out), err == nil
}

func (s *scene) releases() []release {
	s.t.Helper()
	data, err := os.ReadFile(filepath.Join(s.dir, "github.json"))
	if err != nil {
		s.t.Fatal(err)
	}
	var out []release
	if err := json.Unmarshal(data, &out); err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s *scene) called(what string) bool {
	data, _ := os.ReadFile(filepath.Join(s.dir, "calls"))
	return strings.Contains("\n"+string(data), "\n"+what)
}

// draft is the release that release.yml leaves for the script.
func draft() release {
	return release{Draft: true, Assets: map[string]string{licenses: "texts"}}
}

// wantPublished checks that the release is published by edit with the three
// files, the driver being the tag's commit's and of version.
func (s *scene) wantPublished(version, edit string) {
	s.t.Helper()
	r := s.releases()[0]
	if r.Draft || r.Edit != edit {
		s.t.Errorf("draft %v, edited with %q, want it published with %q", r.Draft, r.Edit,
			edit)
	}
	if names := slices.Sorted(maps.Keys(r.Assets)); !slices.Equal(names,
		[]string{entry, licenses, file}) {
		s.t.Errorf("the release has %v", names)
	}
	if !strings.HasPrefix(r.Assets[file], "VERSION="+version+" tagged\n") {
		s.t.Errorf("the driver is %q, want version %s of the tag's source", r.Assets[file],
			version)
	}
	if want := "https://github.com/buildwarden/buildwarden-driver-vz/releases/download/v" +
		version + "/" + file + "#" + digest([]byte(r.Assets[file])); r.Assets[entry] != want {
		s.t.Errorf("the entry is %q, want %q", r.Assets[entry], want)
	}
}

// A pre-release is published as one and never the latest, a release as the
// latest; and what the checkout holds beside its commit is in neither.
func TestPublishes(t *testing.T) {
	for tag, edit := range map[string]string{
		tag:      "--draft=false --prerelease=true --latest=false",
		"v1.2.0": "--draft=false --prerelease=false --latest=true",
	} {
		s := newScene(t, tag, draft())
		s.write("source", "changed and not committed")
		if out, ok := s.run(tag, ""); !ok {
			t.Fatalf("%s: %s", tag, out)
		}
		s.wantPublished(strings.TrimPrefix(tag, "v"), edit)
	}
}

// Whatever a failed run left, the next one publishes the whole release.
func TestRunsAgainAfterAFailure(t *testing.T) {
	for _, fault := range []string{"the static checks fail", "the network, in the upload",
		"a damaged upload", "the network, in the publishing"} {
		s := newScene(t, tag, draft())
		if out, ok := s.run(tag, fault); ok || !s.releases()[0].Draft {
			t.Fatalf("%s: exit 0 %v, draft %v, want a failure that leaves the draft: %s",
				fault, ok, s.releases()[0].Draft, out)
		}
		if out, ok := s.run(tag, ""); !ok {
			t.Fatalf("after %s: %s", fault, out)
		}
		s.wantPublished("1.0.0-dev.1", "--draft=false --prerelease=true --latest=false")
	}
}

// A refusal says why and changes nothing on GitHub.
func TestRefuses(t *testing.T) {
	published := draft()
	published.Draft = false
	for _, c := range []struct {
		name, tag, fault string
		releases         []release
		want             string
	}{
		{"not an Apple Silicon Mac", tag, "an Intel Mac", []release{draft()},
			"only on an Apple Silicon Mac"},
		{"no such tag", "v1.0.0-dev.2", "", []release{draft()}, "no tag v1.0.0-dev.2"},
		{"a tag that releases nothing", tag, "a tag of another branch", []release{draft()},
			"is not on program/componentization"},
		{"no draft yet", tag, "", nil, "no draft release of " + tag},
		{"two drafts", tag, "", []release{draft(), draft()}, "more than one release"},
		{"already released", tag, "", []release{published}, "is already released"},
		{"embedded files that fail their test", tag, "the embedded files are wrong",
			[]release{draft()}, "test-assets failed"},
		{"a signature that does not hold", tag, "a broken signature", []release{draft()},
			"invalid signature"},
		{"unsigned", tag, "no entitlement", []release{draft()}, "is not signed with"},
		{"built from another commit", tag, "another commit", []release{draft()},
			"does not say that it was built from"},
		{"built from a changed tree", tag, "a changed tree", []release{draft()},
			"does not say that it was built from"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newScene(t, tag, c.releases...)
			out, ok := s.run(c.tag, c.fault)
			if ok || !strings.Contains(out, c.want) {
				t.Errorf("exit 0 %v, %q, want a refusal with %q", ok, out, c.want)
			}
			if s.called("gh release") {
				t.Error("it changed the release")
			}
		})
	}
}

// A draft whose files are not a release's three is not published, though the
// upload worked.
func TestRefusesADraftOfOtherFiles(t *testing.T) {
	for name, assets := range map[string]map[string]string{
		"no licences": {},
		"one more":    {licenses: "texts", "another": "file"},
	} {
		s := newScene(t, tag, release{Draft: true, Assets: assets})
		if out, ok := s.run(tag, ""); ok || !strings.Contains(out, "nothing is published") ||
			!s.releases()[0].Draft {
			t.Errorf("%s: exit 0 %v, draft %v: %s", name, ok, s.releases()[0].Draft, out)
		}
	}
}

// The script that runs is the released commit's own: another's checks are not
// those the commit was reviewed with.
func TestRefusesAnotherCommitsScript(t *testing.T) {
	for _, arg := range []string{tag, "-dry-run"} {
		s := newScene(t, tag, draft())
		data, err := os.ReadFile("release.sh")
		if err != nil {
			t.Fatal(err)
		}
		s.write("tools/release/release.sh", string(data)+"# changed\n")
		if out, ok := s.run(arg, ""); ok || !strings.Contains(out, "check that commit out") ||
			s.called("make") {
			t.Errorf("%s: exit 0 %v, or it built: %s", arg, ok, out)
		}
	}
}

// A dry run leaves the driver and its entry in dist/release, of the checkout's
// commit, and does not speak to GitHub.
func TestDryRun(t *testing.T) {
	s := newScene(t, tag)
	s.write("source", "changed and not committed")
	for range 2 { // the second replaces what the first left
		if out, ok := s.run("-dry-run", ""); !ok {
			t.Fatal(out)
		}
	}
	made, err := os.ReadDir(filepath.Join(s.checkout, "dist", "release"))
	if err != nil || len(made) != 2 || made[0].Name() != entry || made[1].Name() != file {
		t.Fatalf("dist/release has %v, %v", made, err)
	}
	data, err := os.ReadFile(filepath.Join(s.checkout, "dist", "release", file))
	if err != nil || !strings.HasPrefix(string(data), "VERSION=0.0.0-dryrun tagged\n") {
		t.Errorf("the driver is %q, %v", data, err)
	}
	if s.called("gh") {
		t.Error("it called gh")
	}
}
