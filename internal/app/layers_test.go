package app_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	module     = "github.com/freQuensy23-coder/Tank/"
	features   = 7
	ownImports = 3
)

var layers = [][]string{
	{"clock", "pydec", "pyrepr", "pyjson", "pytime", "pyval", "configtree", "buildinfo", "fault"},
	{"record", "num", "pytext", "redact"},
	{"timeprec", "budget"},
	{
		"eventtime", "condexpr", "config", "httpx", "clickhouse", "ratebudget", "workloop", "rows", "marketdata",
		"captureapi",
	},
	{"store", "marketdb"},
	{"store/newsdb", "store/eventsdb", "store/agentdb", "store/telegramdb", "store/capturedb", "items"},
	{"contracts", "eventdom"},
	{},
	{"app", "cli", "serve"},
	{"compare"},
}

type source struct {
	folder, name string
	test         bool
	file         *ast.File
}

func sources(t *testing.T) []source {
	t.Helper()
	root := testkit.RepoRoot(t)
	var found []source
	for _, top := range []string{"cmd", "internal", "capture"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || filepath.Ext(path) != ".go" {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			name, err := filepath.Rel(root, path)
			found = append(found, source{
				folder: filepath.ToSlash(filepath.Dir(name)), name: name, test: strings.HasSuffix(path, "_test.go"), file: file,
			})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return found
}

func imports(file *ast.File) []string {
	var paths []string
	for _, one := range file.Imports {
		path, _ := strconv.Unquote(one.Path.Value)
		paths = append(paths, path)
	}
	return paths
}

func layerOf(folder string) int {
	name, inside := strings.CutPrefix(folder, "internal/")
	if !inside {
		if folder == "cmd/tank-compare" {
			return len(layers) - 1
		}
		return len(layers) - 2
	}
	for i, names := range layers {
		if slices.Contains(names, name) {
			return i
		}
	}
	return features
}

func testOnly(all []source) map[string]bool {
	folders := map[string]bool{"internal/testkit": true, "internal/golden": true}
	for _, one := range all {
		if !one.test && slices.Contains(imports(one.file), module+"internal/testkit") {
			folders[one.folder] = true
		}
	}
	return folders
}

func TestPackagesImportOnlyLowerLayers(t *testing.T) {
	all, seen := sources(t), map[string]bool{}
	helpers := testOnly(all)
	for _, from := range all {
		seen[from.folder] = true
		for _, path := range imports(from.file) {
			to, own := strings.CutPrefix(path, module)
			if !own || from.test || helpers[from.folder] {
				continue
			}
			switch {
			case helpers[to]:
				t.Errorf("%s imports %s outside a test", from.name, to)
			case strings.HasPrefix(from.folder, "capture/"):
				if !strings.HasPrefix(to, "capture/") && layerOf(to) >= features-1 {
					t.Errorf("%s: capture imports %s", from.name, to)
				}
			case strings.HasPrefix(to, "capture/"):
				t.Errorf("%s imports %s", from.name, to)
			case strings.HasPrefix(to, from.folder+"/"), strings.HasPrefix(from.folder, "cmd/"):
			default:
				below, above := layerOf(to), layerOf(from.folder)
				if below > above || below == above && above > ownImports && above < features {
					t.Errorf("%s of layer %d imports %s of layer %d", from.name, above, to, below)
				}
			}
		}
	}
	for _, names := range layers[:len(layers)-1] {
		for _, name := range names {
			if !seen["internal/"+name] {
				t.Errorf("internal/%s does not exist", name)
			}
		}
	}
}

func TestOnlyTheClockReadsTheTime(t *testing.T) {
	forbidden := map[string][]string{
		"time": {"Now", "Sleep", "Since", "Until", "After", "Tick", "NewTimer", "NewTicker", "AfterFunc"},
	}
	all := sources(t)
	helpers := testOnly(all)
	for _, from := range all {
		if from.test || from.folder == "internal/clock" || helpers[from.folder] {
			continue
		}
		for _, path := range imports(from.file) {
			if strings.HasPrefix(path, "math/rand") || path == "crypto/rand" {
				t.Errorf("%s imports %s", from.name, path)
			}
		}
		ast.Inspect(from.file, func(node ast.Node) bool {
			selected, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if name, ok := selected.X.(*ast.Ident); ok && slices.Contains(forbidden[name.Name], selected.Sel.Name) {
				t.Errorf("%s calls %s.%s", from.name, name.Name, selected.Sel.Name)
			}
			return true
		})
	}
}
