package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// kit is the kit's boundary: the packages of buildwarden's module a driver
// may import (buildwarden's docs/book/src/contributing/structure.md, "The
// kit boundary").
var kit = []string{"driver", "driver/buildlink", "driver/drivercmd",
	"driver/linuxguest", "driver/relaysource", "driver/relayvm",
	"driver/resolvers", "driver/winguest", "ledger", "relaycfg"}

const module = "github.com/buildwarden/buildwarden/"

// eachGoFile calls f with every Go file of the repository, whatever system or
// build tag it is for.
func eachGoFile(t *testing.T, f func(path string, file *ast.File)) {
	t.Helper()
	checked := 0
	for _, root := range []string{".", "../../internal", "../../tools"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			checked++
			f(path, file)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if checked < 20 {
		t.Fatalf("checked %d Go files; the walk missed the repository", checked)
	}
}

// Outside its tests, the driver, its command and its image tooling import,
// of buildwarden's module, only the kit's boundary. A test may import more:
// the static tier runs the contract's suite.
func TestImportsStayInsideTheKit(t *testing.T) {
	eachGoFile(t, func(path string, f *ast.File) {
		if strings.HasSuffix(path, "_test.go") {
			return
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if rest, ok := strings.CutPrefix(p, module); ok && !slices.Contains(kit, rest) {
				t.Errorf("%s imports %s, outside the kit's boundary", path, p)
			}
		}
	})
}

// lookups are the kit's searches for guest files beside the program and in a
// source tree, by package. The kit at v0.7.0-dev.11 has relayvm's and
// relaysource's no more; they stay listed, so that a pin that has them, older or
// newer, gives the driver neither.
var lookups = map[string][]string{
	"driver":             {"GuestBinary", "ModuleRoot", "SetModuleRootForTests"},
	"driver/linuxguest":  {"Seed"},
	"driver/relayvm":     {"Find"},
	"driver/relaysource": {"Bundled"},
}

// TestNoGuestFileLookup holds the driver to being one file: no Go file of
// this repository, a test included, names one of the kit's lookups, so every
// guest file comes from internal/vz/guestfiles.
func TestNoGuestFileLookup(t *testing.T) {
	eachGoFile(t, func(file string, f *ast.File) {
		for _, name := range lookupsIn(f) {
			t.Errorf("%s names %s, which searches for files beside the program and in a "+
				"source tree; take them from internal/vz/guestfiles", file, name)
		}
	})
}

// lookupsIn are the lookups f names, whatever name it imports their package
// by. A dot import of one of the packages counts as naming it, since a bare
// name in f could then be a lookup.
func lookupsIn(f *ast.File) []string {
	var found []string
	banned := map[string]string{} // the name f gives a package: the package
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		pkg, ok := strings.CutPrefix(p, module)
		if !ok || lookups[pkg] == nil {
			continue
		}
		local := path.Base(p)
		if imp.Name != nil {
			local = imp.Name.Name
		}
		if local == "." {
			found = append(found, pkg)
		}
		banned[local] = pkg
	}
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if x, ok := sel.X.(*ast.Ident); ok &&
			slices.Contains(lookups[banned[x.Name]], sel.Sel.Name) {
			found = append(found, banned[x.Name]+"."+sel.Sel.Name)
		}
		return true
	})
	return found
}

// The check above sees a lookup under the package's own name, under another
// and through a dot import, and nothing in what the driver does use.
func TestLookupsIn(t *testing.T) {
	for src, want := range map[string]string{
		`import "github.com/buildwarden/buildwarden/driver"
		var p, _ = driver.GuestBinary("warden-io", "linux", "amd64")`: "driver.GuestBinary",
		`import kit "github.com/buildwarden/buildwarden/driver/linuxguest"
		var seed = kit.Seed`: "driver/linuxguest.Seed",
		`import . "github.com/buildwarden/buildwarden/driver/relayvm"`: "driver/relayvm",
		`import "github.com/buildwarden/buildwarden/driver/linuxguest"
		var seed = linuxguest.SeedFrom`: "",
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "x.go", "package x\n"+src, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(lookupsIn(f), " "); got != want {
			t.Errorf("%s: found %q, want %q", src, got, want)
		}
	}
}
