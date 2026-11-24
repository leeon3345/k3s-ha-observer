// Package archtest holds no production code. It enforces the ADR-001 D1·D2
// Agent-side / Hub-side package boundary as a test, because Go's own
// `internal/` rule only keeps the module's packages away from other modules
// and does not constrain imports inside this module (TASK-003 Scope 2).
//
// Only the standard library is used: go/parser with ImportsOnly reads the
// import blocks without type-checking, so this test does not need the
// toolchain to build the packages it inspects.
package archtest

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// modulePath is the module path from go.mod. Only imports carrying this
// prefix are checked; standard library and third-party imports are not the
// subject of this test.
const modulePath = "github.com/leeon3345/k3s-ha-observer"

// allowed lists, per package, every module-internal import that package may
// use. It is an allow list: a package missing from this map, or an import
// missing from its list, fails the test rather than passing silently.
//
// Packages that the 묶음 2 Tasks will create are listed here already. A row
// whose directory does not exist yet is simply not reached, so those Tasks do
// not have to touch this file and their branches do not collide here
// (TASK-003 Scope 2, INDEX "병렬 진행 규칙" 4).
//
// TASK-012 adds internal/hub (and lets cmd/hub import it); TASK-014
// (conntrack) and TASK-015 (database) add their own rows in their own Task.
var allowed = map[string][]string{
	// The transport contract and the two leaf packages depend on nothing
	// inside the module.
	"internal/wire":      {},
	"internal/buildinfo": {},
	"internal/auth":      {},

	"internal/config": {"internal/wire"},
	"internal/diag":   {"internal/buildinfo"},

	// Agent side. These must not reach into any Hub-side package: that is the
	// boundary ADR-001 D1 draws, and it keeps the Agent binary from linking
	// the Hub receive path (TASK-003 AC3).
	"internal/agent":   {"internal/wire"},
	"internal/metrics": {"internal/wire"},
	"internal/probe":   {"internal/wire"},

	// Hub side.
	"internal/k8s":       {"internal/wire"},
	"internal/store":     {"internal/wire"},
	"internal/engine":    {"internal/wire"},
	"internal/api":       {"internal/wire"},
	"internal/targets":   {"internal/k8s", "internal/wire"},
	"internal/collector": {"internal/wire", "internal/store", "internal/auth"},

	// TASK-014: the conntrack reader is Agent side and sees only the wire
	// types; the Edge aggregation is Hub side.
	"internal/conntrack": {"internal/wire"},
	"internal/topology":  {"internal/api", "internal/k8s", "internal/wire"},

	// TASK-015: the database. It reads the engine's types and the API's
	// incident shape and nothing else; the Hub wires it in.
	"internal/persist": {"internal/api", "internal/engine"},

	// TASK-012: the Hub wiring. It sees every Hub-side package and nothing on
	// the Agent side, so the Agent binary still cannot link the receive path.
	"internal/hub": {
		"internal/collector",
		"internal/store",
		"internal/auth",
		"internal/k8s",
		"internal/targets",
		"internal/engine",
		"internal/api",
		"internal/config",
		"internal/diag",
		"internal/wire",
		"internal/buildinfo",
		"internal/persist",  // TASK-015: the database behind the history
		"internal/topology", // TASK-014: the Edge aggregation
	},

	// The two binaries. Each one may see only its own side.
	"cmd/agent": {
		"internal/agent",
		"internal/metrics",
		"internal/probe",
		"internal/conntrack", // TASK-014: --mode=conntrack
		"internal/buildinfo",
		"internal/config",
		"internal/diag",
		"internal/wire",
	},
	"cmd/hub": {
		"internal/hub",
		"internal/collector",
		"internal/store",
		"internal/auth",
		"internal/k8s",
		"internal/targets",
		"internal/engine",
		"internal/api",
		"internal/buildinfo",
		"internal/config",
		"internal/diag",
		"internal/wire",
	},
}

// roots are the directory trees that hold the module's packages.
var roots = []string{"cmd", "internal"}

func TestPackageBoundaries(t *testing.T) {
	root := moduleRoot(t)
	pkgs := packagesWithCode(t, root)
	if len(pkgs) == 0 {
		t.Fatalf("no packages with non-test Go files found under %v in %s", roots, root)
	}

	for _, pkg := range pkgs {
		list, ok := allowed[pkg]
		if !ok {
			t.Errorf("package %s is not in the allow list.\n"+
				"  add a row for it to allowed in internal/archtest/boundary_test.go,\n"+
				"  naming the module-internal imports it may use (TASK-003 Scope 2).", pkg)
			continue
		}
		permitted := make(map[string]bool, len(list))
		for _, p := range list {
			permitted[p] = true
		}
		for _, imp := range pkgImports(t, root, pkg) {
			if permitted[imp.path] {
				continue
			}
			t.Errorf("forbidden import: %s imports %s\n"+
				"  file: %s:%d\n"+
				"  allowed module-internal imports for %s: %s",
				pkg, imp.path, imp.file, imp.line, pkg, formatList(list))
		}
	}
}

// TestAllowListNamesRealPackages guards the allow list itself: a row that
// names an import path no row defines would let a typo pass as a rule.
// Rows for packages that do not exist yet are fine; rows pointing at import
// paths that no row defines are not.
func TestAllowListNamesRealPackages(t *testing.T) {
	for pkg, list := range allowed {
		for _, imp := range list {
			if _, ok := allowed[imp]; !ok {
				t.Errorf("allow list for %s names %s, which has no row of its own", pkg, imp)
			}
		}
	}
}

// importRef is one module-internal import found in one file. path is
// module-relative (for example "internal/wire") and so is file.
type importRef struct {
	path string
	file string
	line int
}

// pkgImports returns the module-internal imports of the non-test Go files of
// one package. _test.go files are left out: test code may reach across the
// boundary to stand up the other side (TASK-003 Scope 2).
func pkgImports(t *testing.T, root, pkg string) []importRef {
	t.Helper()
	dir := filepath.Join(root, filepath.FromSlash(pkg))
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read package dir %s: %v", pkg, err)
	}
	var refs []importRef
	fset := token.NewFileSet()
	for _, e := range entries {
		if e.IsDir() || !isSourceFile(e.Name()) {
			continue
		}
		full := filepath.Join(dir, e.Name())
		// ImportsOnly stops after the import block and ignores build
		// constraints, so Linux-only files (ADR-010 Consequences) are checked
		// on every platform.
		f, err := parser.ParseFile(fset, full, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", full, err)
		}
		for _, spec := range f.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatalf("%s: unquote import %s: %v", full, spec.Path.Value, err)
			}
			rel, ok := moduleRelative(path)
			if !ok {
				continue
			}
			refs = append(refs, importRef{
				path: rel,
				file: filepath.ToSlash(filepath.Join(pkg, e.Name())),
				line: fset.Position(spec.Pos()).Line,
			})
		}
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].file != refs[j].file {
			return refs[i].file < refs[j].file
		}
		return refs[i].line < refs[j].line
	})
	return refs
}

// moduleRelative reports whether an import path is inside this module and
// returns it relative to the module path.
func moduleRelative(path string) (string, bool) {
	if path == modulePath {
		return ".", true
	}
	rel, ok := strings.CutPrefix(path, modulePath+"/")
	return rel, ok
}

// packagesWithCode lists, module-relative and slash-separated, every directory
// under roots that holds at least one non-test Go file. A directory with only
// _test.go files (this package) produces no binary code and is not checked.
func packagesWithCode(t *testing.T, root string) []string {
	t.Helper()
	var pkgs []string
	for _, r := range roots {
		base := filepath.Join(root, r)
		if _, err := os.Stat(base); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				return nil
			}
			name := d.Name()
			if path != base && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata") {
				return filepath.SkipDir
			}
			has, err := hasSourceFile(path)
			if err != nil {
				return err
			}
			if !has {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			pkgs = append(pkgs, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", base, err)
		}
	}
	sort.Strings(pkgs)
	return pkgs
}

func hasSourceFile(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if !e.IsDir() && isSourceFile(e.Name()) {
			return true, nil
		}
	}
	return false, nil
}

// isSourceFile reports whether name is a Go file that ends up in the package's
// compiled code. Test files are excluded.
func isSourceFile(name string) bool {
	return strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")
}

// moduleRoot walks up from the test's working directory to the directory
// holding go.mod. go test runs with the package directory as the working
// directory, so this is the module root of the checkout under test.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("no go.mod found above the working directory")
		}
		dir = parent
	}
}

func formatList(list []string) string {
	if len(list) == 0 {
		return "(none)"
	}
	sorted := append([]string(nil), list...)
	sort.Strings(sorted)
	return strings.Join(sorted, ", ")
}
