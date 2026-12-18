package main

import (
	"go/parser"
	"go/token"
	"io/fs"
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

// Outside its tests, the driver, its command and its image tooling import,
// of buildwarden's module, only the kit's boundary: every file, whatever
// system or build tag it is for. A test may import more: the static tier
// runs the contract's suite.
func TestImportsStayInsideTheKit(t *testing.T) {
	const module = "github.com/buildwarden/buildwarden/"
	checked := 0
	for _, root := range []string{".", "../../internal", "../../tools"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") ||
				strings.HasSuffix(path, "_test.go") {
				return err
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			checked++
			for _, imp := range f.Imports {
				p, _ := strconv.Unquote(imp.Path.Value)
				if rest, ok := strings.CutPrefix(p, module); ok &&
					!slices.Contains(kit, rest) {
					t.Errorf("%s imports %s, outside the kit's boundary", path, p)
				}
			}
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
