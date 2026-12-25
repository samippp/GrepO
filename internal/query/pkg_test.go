package query

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/samippp/grepo/internal/graph"
)

// pkgIndex is app importing store: main calls store's API, writes its state
// and calls outside packages.
func pkgIndex() *Index {
	const (
		tS    = store + ".Store"
		tc    = store + ".cache"
		util1 = app + "/a/util"
		util2 = app + "/b/util"
	)
	pg := &graph.PackageGraph{
		Packages: []graph.Package{
			{Path: app, Name: "main", Dir: ".", Imports: graph.Imports{Internal: []string{store}}},
			{Path: util1, Name: "util", Dir: "a/util"},
			{Path: util2, Name: "util", Dir: "b/util"},
			{Path: store, Name: "store", Dir: "store"},
		},
		Edges: []graph.Edge{{From: app, To: store}},
	}
	cg := &graph.CallGraph{
		Types: []graph.Type{
			{ID: tS, Name: "Store", Package: store, Kind: graph.StructType, Exported: true, Pos: "store/s.go:3:6", Fields: []graph.Field{
				{ID: tS + ".Users", Name: "Users", Pos: "store/s.go:4:2"},
			}},
			{ID: tc, Name: "cache", Package: store, Kind: graph.StructType, Pos: "store/c.go:3:6"},
		},
		Variables: []graph.Variable{{ID: store + ".Default", Name: "Default", Package: store, Exported: true, Pos: "store/s.go:9:5"}},
		Functions: []graph.Function{
			{ID: store + ".New", Name: "New", Package: store, Exported: true, Pos: "store/s.go:6:6"},
			{ID: "(*" + tS + ").Get", Name: "Get", Package: store, Owner: tS, Exported: true, Pos: "store/s.go:7:17"},
			{ID: "(*" + tc + ").Get", Name: "Get", Package: store, Owner: tc, Exported: true, Pos: "store/c.go:5:17"}, // unexported type
			{ID: store + ".Unused", Name: "Unused", Package: store, Exported: true, Pos: "store/s.go:8:6"},
			{ID: store + ".helper", Name: "helper", Package: store, Pos: "store/s.go:10:6"},
			{ID: store + ".New$1", Name: "New$1", Package: store, Parent: store + ".New", Exported: true, Pos: "store/s.go:6:50"}, // a closure
			{ID: idMain, Name: "main", Package: app, Pos: "main.go:3:6"},
		},
		External: []graph.Function{
			{ID: "os.Exit", Name: "Exit", Package: "os"},
			{ID: "fmt.Println", Name: "Println", Package: "fmt"},
			{ID: "fmt.Sprint", Name: "Sprint", Package: "fmt"},
		},
		Calls: []graph.FunctionCall{
			{Caller: idMain, Callee: store + ".New", Pos: "main.go:4:2"},
			{Caller: idMain, Callee: "(*" + tS + ").Get", Pos: "main.go:5:2"},
			{Caller: idMain, Callee: "(*" + tS + ").Get", Pos: "main.go:6:2"},
			{Caller: idMain, Callee: "fmt.Println", Pos: "main.go:7:2"},
			{Caller: idMain, Callee: "fmt.Println", Pos: "main.go:8:2"},
			{Caller: idMain, Callee: "os.Exit", Pos: "main.go:9:2"},
			{Caller: store + ".New", Callee: store + ".helper", Pos: "store/s.go:6:20"}, // inside: not counted
			{Caller: store + ".New", Callee: "fmt.Sprint", Pos: "store/s.go:6:30"},
		},
		Accesses: []graph.Access{
			{Accessor: store + ".New", Target: tS + ".Users", Kind: graph.ConstructAccess, Pos: "store/s.go:6:40"}, // inside
			{Accessor: idMain, Target: tS + ".Users", Kind: graph.AssignAccess, Pos: "main.go:10:2"},
			{Accessor: idMain, Target: tS + ".Users", Kind: graph.ContentAccess, Pos: "main.go:11:2"},
			{Accessor: idMain, Target: tS + ".Users", Kind: graph.ReadAccess, Pos: "main.go:12:2"},    // a read
			{Accessor: app, Target: store + ".Default", Kind: graph.AssignAccess, Pos: "main.go:2:5"}, // package level
			{Accessor: idMain, Target: app + ".hook", Kind: graph.AssignAccess, Func: store + ".New", Pos: "main.go:13:2"}, // New stored as a value
		},
		TypeRefs: []graph.TypeRef{
			{Referrer: idMain, Type: tS, Pos: "main.go:4:9"},
			{Referrer: store + ".New", Type: tS, Pos: "store/s.go:6:15"}, // inside
		},
	}
	return New(pg, cg)
}

func TestPackages(t *testing.T) {
	var got []string
	for _, p := range pkgIndex().Packages() {
		got = append(got, fmt.Sprintf("%s %d %d", p.Package.Path, p.Importers, p.CallsIn))
	}
	// Importers, then calls in from other packages (New 2, one a stored
	// value; Get 2), then path.
	want := []string{store + " 1 4", app + " 0 0", app + "/a/util 0 0", app + "/b/util 0 0"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("Packages():\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestPackage(t *testing.T) {
	ix := pkgIndex()
	for _, tc := range []struct{ name, prefer, want string }{
		{name: store, want: store}, // an import path
		{name: "store", want: store},
		{name: "./store/", want: store}, // a directory
		{name: ".", want: app},          // the module root's
		{name: "main", want: app},       // a package name
		{name: "a/util", want: app + "/a/util"},
		{name: "util", prefer: app + "/b/util", want: app + "/b/util"},
	} {
		if p, err := ix.Package(tc.name, tc.prefer); err != nil || p.Path != tc.want {
			t.Errorf("Package(%q, %q) = %v, %v; want %s", tc.name, tc.prefer, p, err, tc.want)
		}
	}
	_, err := ix.Package("util", "")
	if amb, ok := errors.AsType[*AmbiguousError](err); !ok || len(amb.Packages) != 2 || amb.Packages[0].Path != app+"/a/util" {
		t.Errorf("Package(util) error = %v, want 2 packages, a/util first", err)
	}
	if _, err := ix.Package("nope", ""); !errors.As(err, new(*NotFoundError)) || !strings.Contains(err.Error(), "no package named nope") {
		t.Errorf("Package(nope) error = %v", err)
	}
}

func TestPackageInfo(t *testing.T) {
	ix := pkgIndex()
	p, _ := ix.Package("store", "")
	info := ix.PackageInfo(p)
	var got []string
	got = append(got, fmt.Sprintf("importers %d, calls in %d", info.Importers, info.CallsIn))
	for _, q := range info.ImportedBy {
		got = append(got, "imported by "+q.Path)
	}
	for _, q := range info.Imports {
		got = append(got, "imports "+q.Path)
	}
	for _, e := range info.API {
		got = append(got, fmt.Sprintf("api %s %s %d", e.Kind, ix.Short(e.ID), e.Uses))
	}
	for _, o := range info.State {
		got = append(got, fmt.Sprintf("state %s %s %v %d", o.Kind, ix.Short(o.ID), o.Writes, o.Total))
	}
	for _, o := range info.Outside {
		got = append(got, fmt.Sprintf("outside %s %d", o.Path, o.Calls))
	}
	// Uses from other packages only; methods of unexported types, closures
	// and unexported funcs aren't API; reads aren't state.
	want := []string{
		"importers 1, calls in 4",
		"imported by " + app,
		"api func store.New 2", // ties by position
		"api method (*store.Store).Get 2",
		"api struct store.Store 1",
		"api func store.Unused 0",
		"state field store.Store.Users map[assign:1 content:1] 2",
		"state var store.Default map[assign:1] 1",
		"outside fmt 1",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("PackageInfo(store):\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	p, _ = ix.Package(".", "")
	info = ix.PackageInfo(p)
	got = nil
	for _, o := range info.Outside {
		got = append(got, fmt.Sprintf("%s %d", o.Path, o.Calls))
	}
	if want := "fmt 2, os 1"; strings.Join(got, ", ") != want || len(info.Imports) != 1 || len(info.API) != 0 {
		t.Errorf("PackageInfo(main): outside %v, imports %v, api %v; want %s, store, none", got, info.Imports, info.API, want)
	}
}

// OutsideUses is what Callers lists from other packages, interface calls aside.
func TestOutsideUsesMatchCallers(t *testing.T) {
	for _, ix := range []*Index{findIndex(), pkgIndex()} {
		uses := ix.OutsideUses()
		for id, f := range ix.funcs {
			if f.Pos == "" {
				continue
			}
			n := 0
			for _, s := range ix.Callers(f) {
				if s.Kind != Interface && ix.pkgOf(s.From) != f.Package {
					n++
				}
			}
			if uses[id] != n {
				t.Errorf("%s: OutsideUses %d, Callers %d", id, uses[id], n)
			}
		}
	}
}
