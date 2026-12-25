package cli

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samippp/grepo/internal/graph"
	"github.com/samippp/grepo/internal/query"
)

func TestPkg(t *testing.T) {
	t.Parallel()
	at := func(file string) string { return filepath.Join(fixture, filepath.FromSlash(file)) }
	model := []string{
		at("model") + "/: example.com/simple/model  [package: imported by 1, no calls in]",
		at("store") + "/: example.com/simple/store  [imported by]",
		at("model/model.go:4:6") + ": model.User: type User struct {  [API: struct, 13 refs]",
		at("model/impls.go:10:6") + ": model.Token: type Token struct{}  [API: struct, 1 ref]",
		at("model/kinds.go:18:6") + ": model.Tagged: type Tagged struct {  [API: struct, 1 ref]",
		at("model") + "/: 16 more exports, no outside callers or refs found  [API]",
		at("model/model.go:6:2") + ": model.User.Name: Name string  [state: 1 assign, 1 construct from other packages]",
		at("model/kinds.go:19:2") + ": model.Tagged.User: User  [state: 1 content write from other packages]",
		at("model/model.go:5:2") + ": model.User.ID: ID   int  [state: 1 construct from other packages]",
	}
	for _, tc := range []struct {
		args []string
		want []string // stdout lines
		code int
	}{
		// The module root: the packages, most imported first, then calls in.
		{[]string{fixture}, []string{
			at("store") + "/: example.com/simple/store  [imported by 1, 3 calls in]",
			at("model") + "/: example.com/simple/model  [imported by 1, no calls in]",
			fixture + "/: example.com/simple  [not imported, no calls in]",
		}, 0},
		// A package by name, path or directory.
		{[]string{"model", fixture}, model, 0},
		{[]string{"example.com/simple/model", fixture}, model, 0},
		{[]string{"./model", fixture}, model, 0},
		{[]string{at("model")}, model, 0},
		// The root package, by name: nothing outside it uses its exports;
		// (error).Error is in builtin.
		{[]string{"main", fixture}, []string{
			fixture + "/: example.com/simple  [package: not imported, no calls in]",
			at("store") + "/: example.com/simple/store  [imports]",
			fixture + "/: 5 more exports, no outside callers or refs found  [API]",
			"fmt  [outside: 2 calls]",
			"builtin  [outside: 1 call]",
		}, 0},
		{[]string{"nope", fixture}, nil, 2},
		{[]string{"--format", "svg", fixture}, nil, 2},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			t.Parallel()
			stdout, stderr, code := run(t, append([]string{"pkg"}, tc.args...)...)
			got := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
			if stdout == "" {
				got = nil
			}
			if code != tc.code || strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("pkg %v: exit %d, stdout:\n%s\nwant exit %d:\n%s\nstderr: %s",
					tc.args, code, stdout, tc.code, strings.Join(tc.want, "\n"), stderr)
			}
		})
	}
}

// --all lists the exports nothing outside uses; past 10, state and outside
// lines end with a count of the rest.
func TestPkgAll(t *testing.T) {
	t.Parallel()
	stdout, _, _ := run(t, "pkg", "store", fixture)
	if !strings.Contains(stdout, "/: 38 more exports, no outside callers or refs found  [API]\n") || strings.Contains(stdout, "no callers]") {
		t.Errorf("pkg store: want the unused exports summed up:\n%s", stdout)
	}
	stdout, _, _ = run(t, "pkg", "--all", "store", fixture)
	if strings.Contains(stdout, "more exports") || !strings.Contains(stdout, ": (*store.Box).Writes: func (b *Box) Writes(o *Box, src []byte) {  [API: method, no callers]\n") {
		t.Errorf("pkg --all store: want every export:\n%s", stdout)
	}

	if got := strings.Count(stdout, "[outside: "); got != 4 { // the fixture has 4: no "more"
		t.Errorf("pkg --all store: %d outside lines, want 4", got)
	}
}

func TestPkgJSON(t *testing.T) {
	t.Parallel()
	stdout, stderr, code := run(t, "pkg", "--json", fixture)
	var ps packagesJSON
	if err := json.Unmarshal([]byte(stdout), &ps); err != nil || code != 0 || len(ps.Packages) != 3 {
		t.Fatalf("pkg --json: exit %d, %v, %d packages\nstderr: %s", code, err, len(ps.Packages), stderr)
	}
	if s := ps.Packages[0]; s.Path != "example.com/simple/store" || *s.Importers != 1 || *s.CallsIn != 3 || s.Dir != filepath.Join(fixture, "store")+"/" {
		t.Errorf("packages[0] = %+v", s)
	}

	stdout, stderr, code = run(t, "pkg", "--json", "store", fixture)
	var pj packageJSON
	if err := json.Unmarshal([]byte(stdout), &pj); err != nil || code != 0 {
		t.Fatalf("pkg --json store: exit %d, %v\nstderr: %s", code, err, stderr)
	}
	// JSON cuts nothing: every export, the unused ones too.
	if pj.Package.Path != "example.com/simple/store" || len(pj.API) != 43 || len(pj.Imports) != 1 || len(pj.ImportedBy) != 1 || len(pj.Outside) != 4 {
		t.Fatalf("package %s: %d api, %d imports, %d importers, %d outside", pj.Package.Path, len(pj.API), len(pj.Imports), len(pj.ImportedBy), len(pj.Outside))
	}
	if e := pj.API[0]; e.ID != "example.com/simple/store.Getter" || e.Kind != "interface" || e.Refs == nil || *e.Refs != 1 || e.Callers != nil {
		t.Errorf("api[0] = %+v", e)
	}
	if e := pj.API[1]; e.Kind != "method" || e.Callers == nil || *e.Callers != 1 || e.Refs != nil {
		t.Errorf("api[1] = %+v", e)
	}
	if pj.State == nil || len(pj.State) != 0 || pj.Stdlib[0] != "io" || pj.External == nil {
		t.Errorf("state %v, stdlib %v, external %v; want [], io first, []", pj.State, pj.Stdlib, pj.External)
	}
}

func TestPkgDiagram(t *testing.T) {
	t.Parallel()
	stdout, _, code := run(t, "pkg", "--format", "mermaid", fixture)
	want := "flowchart LR\n  n0[\"store\"]\n  n1[\"model\"]\n  n2[\"main\"]\n  n2 --> n0\n  n0 --> n1\n"
	if code != 0 || stdout != want {
		t.Errorf("pkg --format mermaid: exit %d:\n%s\nwant:\n%s", code, stdout, want)
	}
	stdout, _, code = run(t, "pkg", "--format", "dot", "model", fixture)
	want = "digraph pkg {\n  rankdir=LR;\n  node [shape=box];\n" +
		"  \"example.com/simple/model\" [label=\"model\", penwidth=2];\n" +
		"  \"example.com/simple/store\" [label=\"store\"];\n" +
		"  \"example.com/simple/store\" -> \"example.com/simple/model\";\n}\n"
	if code != 0 || stdout != want {
		t.Errorf("pkg --format dot model: exit %d:\n%s\nwant:\n%s", code, stdout, want)
	}
}

// Past pkgLimit, state and outside lines end with a count of the rest;
// --all prints them all.
func TestPkgLimit(t *testing.T) {
	t.Parallel()
	const app = "example.com/app"
	pg := &graph.PackageGraph{Module: app, Packages: []graph.Package{{Path: app, Name: "main", Dir: "."}}}
	cg := &graph.CallGraph{Functions: []graph.Function{{ID: app + ".main", Name: "main", Package: app, Pos: "main.go:3:6"}}}
	for i := range pkgLimit + 2 {
		out := fmt.Sprintf("example.com/dep%02d", i)
		cg.External = append(cg.External, graph.Function{ID: out + ".F", Name: "F", Package: out})
		for range pkgLimit + 2 - i { // dep00 most called
			cg.Calls = append(cg.Calls, graph.FunctionCall{Caller: app + ".main", Callee: out + ".F", Pos: "main.go:4:2"})
		}
	}
	root := t.TempDir()
	p := newPrinter(&repoGraph{ix: query.New(pg, cg), root: root, base: root})
	pkg, err := p.rg.ix.Package(".", "")
	if err != nil {
		t.Fatal(err)
	}
	info := p.rg.ix.PackageInfo(pkg)
	for _, tc := range []struct {
		all         bool
		lines       int
		last, notIn string
	}{
		{false, 1 + pkgLimit + 1, "./: 2 more outside packages  [outside]", "dep10"},
		{true, 1 + pkgLimit + 2, "example.com/dep11  [outside: 1 call]", "more outside"},
	} {
		var b strings.Builder
		if err := printPackage(&b, p, info, tc.all); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
		if len(lines) != tc.lines || lines[len(lines)-1] != tc.last || strings.Contains(b.String(), tc.notIn) || lines[1] != "example.com/dep00  [outside: 12 calls]" {
			t.Errorf("all=%v:\n%s\nwant %d lines, ending %q, without %q", tc.all, b.String(), tc.lines, tc.last, tc.notIn)
		}
	}
}
