package conntrack

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The conntrack library can change the kernel's table. These tests fix that
// no code in the repository calls any of that (TASK-014 AC6, ADR-011 D4):
//
//  1. only internal/conntrack imports the library, or any other netlink
//     package;
//  2. inside it, no call or reference uses a mutating member of the library;
//  3. no exported name of the package is a mutating verb.
//
// This guards a mistake in our own code. A compromised process with
// NET_ADMIN can call netlink directly and is not stopped by it.

const libPath = "github.com/ti-mo/conntrack"

// netlinkPackages are import paths that must stay inside internal/conntrack.
// The transitive ones are listed so a direct import of them is caught too.
var netlinkPackages = []string{
	libPath,
	"github.com/ti-mo/netfilter",
	"github.com/mdlayher/netlink",
	"github.com/vishvananda/netlink",
}

// mutators are the library members that write to the kernel's table or change
// how a dump behaves: flush, create, update, delete, expectation creation and
// ZeroCounters (a dump option that zeroes the counters it reads).
var mutators = map[string]bool{
	"Flush": true, "FlushFilter": true,
	"Create": true, "CreateExpect": true,
	"Update": true, "Delete": true,
	"ZeroCounters": true, "SetOption": true,
}

// mutatingVerbs are the prefixes an exported name of this package must not
// start with.
var mutatingVerbs = []string{"Flush", "Delete", "Update", "Create", "Listen", "Set", "Add", "Remove"}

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
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

// libAlias returns the local names under which a file imports one of the
// packages, and whether it imports any of them.
func netlinkImports(f *ast.File) (names map[string]bool, paths []string) {
	names = map[string]bool{}
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		for _, n := range netlinkPackages {
			if p != n {
				continue
			}
			paths = append(paths, p)
			name := filepath.Base(p)
			if imp.Name != nil {
				name = imp.Name.Name
			}
			names[name] = true
		}
	}
	return names, paths
}

// mutatingUses reports every use of a mutating member in src: a selector
// whose name is in mutators (a call `c.Flush()` or a method value alike). The
// check is by name, not by type, so it needs no build of the library. It is
// applied only to files that import the library, so a Flush on an
// http.Flusher elsewhere is not a finding.
func mutatingUses(fset *token.FileSet, f *ast.File) []string {
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if mutators[x.Sel.Name] {
				out = append(out, fset.Position(x.Sel.Pos()).String()+": "+x.Sel.Name)
			}
		case *ast.KeyValueExpr:
			// DumpOptions{ZeroCounters: true}
			if id, ok := x.Key.(*ast.Ident); ok && mutators[id.Name] {
				out = append(out, fset.Position(id.Pos()).String()+": "+id.Name)
			}
		}
		return true
	})
	return out
}

func parseSource(t *testing.T, name, src string) (*token.FileSet, *ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ImportsOnly|parser.ParseComments)
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return fset, f
}

func TestOnlyTheWrapperImportsNetlink(t *testing.T) {
	root := moduleRoot(t)
	var offenders []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", ".claude", "docs":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		_, paths := netlinkImports(f)
		if len(paths) == 0 {
			return nil
		}
		if !strings.HasPrefix(filepath.ToSlash(rel), "internal/conntrack/") {
			offenders = append(offenders, rel+" imports "+strings.Join(paths, ", "))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if len(offenders) > 0 {
		t.Errorf("only internal/conntrack may import a netlink package:\n  %s", strings.Join(offenders, "\n  "))
	}
}

func TestWrapperCallsNoMutatingMember(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	checked := 0
	for _, e := range entries {
		// Test files are not production code, and this file names the
		// mutators on purpose.
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(e.Name())
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		// Full parse: ImportsOnly would stop before the function bodies.
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, e.Name(), src, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", e.Name(), err)
		}
		checked++
		if _, paths := netlinkImports(f); len(paths) == 0 {
			continue
		}
		for _, u := range mutatingUses(fset, f) {
			t.Errorf("mutating member of the conntrack library used: %s", u)
		}
	}
	if checked == 0 {
		t.Fatal("no source file was checked")
	}
}

func TestNoExportedMutatingName(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	var exported []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, e.Name(), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", e.Name(), err)
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.IsExported() {
				exported = append(exported, fn.Name.Name)
				for _, v := range mutatingVerbs {
					if strings.HasPrefix(fn.Name.Name, v) {
						t.Errorf("exported %s starts with the mutating verb %s", fn.Name.Name, v)
					}
				}
			}
		}
	}
	sort.Strings(exported)
	// The read entry point must exist; a rename would otherwise pass quietly.
	if i := sort.SearchStrings(exported, "Dump"); i >= len(exported) || exported[i] != "Dump" {
		t.Errorf("Dump is not exported; exported functions: %v", exported)
	}
}

// TestCheckerFindsMutations is the mutation test of the checker itself: a
// source that calls each mutator must be reported, and a clean one must not.
func TestCheckerFindsMutations(t *testing.T) {
	bad := `package x
import ct "github.com/ti-mo/conntrack"
func f(c *ct.Conn, fl ct.Flow) {
	_ = c.Flush()
	_ = c.FlushFilter(nil)
	_ = c.Create(fl)
	_ = c.Update(fl)
	_ = c.Delete(fl)
	_, _ = c.Dump(&ct.DumpOptions{ZeroCounters: true})
}`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "bad.go", bad, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, paths := netlinkImports(f); len(paths) != 1 {
		t.Fatalf("the library import was not recognised: %v", paths)
	}
	got := mutatingUses(fset, f)
	for _, want := range []string{"Flush", "FlushFilter", "Create", "Update", "Delete", "ZeroCounters"} {
		found := false
		for _, g := range got {
			if strings.HasSuffix(g, ": "+want) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s was not reported; findings: %v", want, got)
		}
	}

	good := `package x
import ct "github.com/ti-mo/conntrack"
func f(c *ct.Conn) { _, _ = c.Dump(nil); _ = c.Close() }`
	fset = token.NewFileSet()
	f, err = parser.ParseFile(fset, "good.go", good, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := mutatingUses(fset, f); len(got) != 0 {
		t.Errorf("a read-only use was reported: %v", got)
	}

	// An import of another netlink package is recognised under its alias.
	_, other := parseSource(t, "o.go", `package x
import nl "github.com/vishvananda/netlink"
var _ = nl.LinkList`)
	if names, paths := netlinkImports(other); len(paths) != 1 || !names["nl"] {
		t.Errorf("alias import not recognised: %v %v", names, paths)
	}
}
