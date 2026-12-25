package query

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/samippp/grepo/internal/graph"
)

// PackageUse is a repo package with how much the rest of the repo uses it.
type PackageUse struct {
	Package   *graph.Package
	Importers int // repo packages importing it
	CallsIn   int // sites in other repo packages that can reach its functions (OutsideUses)
}

// Packages returns the repo's packages, most imported first, ties by calls
// in, then path.
func (ix *Index) Packages() []PackageUse {
	importers := map[string]int{}
	for _, e := range ix.edges {
		importers[e.To]++
	}
	callsIn := map[string]int{}
	for id, n := range ix.OutsideUses() {
		callsIn[ix.funcs[id].Package] += n
	}
	out := make([]PackageUse, 0, len(ix.packages))
	for _, p := range ix.packages {
		out = append(out, PackageUse{p, importers[p.Path], callsIn[p.Path]})
	}
	slices.SortFunc(out, func(a, b PackageUse) int {
		return cmp.Or(cmp.Compare(b.Importers, a.Importers), cmp.Compare(b.CallsIn, a.CallsIn), cmp.Compare(a.Package.Path, b.Package.Path))
	})
	return out
}

// Edges is the repo's import graph: From imports To, sorted.
func (ix *Index) Edges() []graph.Edge { return ix.edges }

// Package returns the repo package name means: its import path or directory
// (relative to the module root, ./ allowed), else its name or a path suffix
// (caddyhttp, modules/caddyhttp). Of several matches, prefer wins.
func (ix *Index) Package(name, prefer string) (*graph.Package, error) {
	clean := path.Clean(strings.ReplaceAll(name, `\`, "/"))
	for _, p := range ix.packages {
		if p.Path == clean || p.Dir == clean {
			return p, nil
		}
	}
	var matches []*graph.Package
	for _, p := range ix.packages {
		if ix.isPackage(clean, p.Path) {
			matches = append(matches, p)
		}
	}
	switch len(matches) {
	case 0:
		return nil, &NotFoundError{Name: name, Module: ix.module, Package: true}
	case 1:
		return matches[0], nil
	}
	if p, ok := only(matches, func(p *graph.Package) bool { return p.Path == prefer }); ok {
		return p, nil
	}
	return nil, &AmbiguousError{Name: name, Packages: matches} // ix.packages is sorted by path
}

// pkgOf is the repo package a site's From or an accessor is in: a function's,
// or the package itself for package-level code.
func (ix *Index) pkgOf(id string) string {
	if ix.repo[id] {
		return id
	}
	if f := ix.funcs[id]; f != nil {
		return f.Package
	}
	return ""
}

// OutsideUses counts, per repo function, the sites in other repo packages
// that can reach it: what Callers lists, apart from calls through an
// interface its type implements (find counts those apart too). Calls to an
// interface method count for the method.
func (ix *Index) OutsideUses() map[string]int {
	n := map[string]int{}
	use := func(from, fn string) {
		if f := ix.funcs[fn]; f != nil && f.Pos != "" && ix.pkgOf(from) != f.Package {
			n[fn]++
		}
	}
	for _, calls := range ix.byCaller {
		for _, c := range calls {
			if c.Callee != "" {
				use(c.Caller, c.Callee)
			}
			for j, f := range c.Funcs {
				if !slices.Contains(c.Funcs[:j], f) {
					use(c.Caller, f)
				}
			}
			for j, a := range c.Args {
				if a.Func != "" && !slices.ContainsFunc(c.Args[:j], func(b graph.Arg) bool { return b.Func == a.Func }) {
					use(c.Caller, a.Func)
				}
			}
		}
	}
	for fn, as := range ix.byStored {
		for _, a := range as {
			use(a.Accessor, fn)
		}
	}
	return n
}

// PackageInfo is what pkg says about one package.
type PackageInfo struct {
	PackageUse
	Imports    []*graph.Package // the repo packages it imports, by path
	ImportedBy []*graph.Package // the repo packages importing it, by path

	API     []Export  // its exports, most used from other packages first
	State   []Owned   // its fields and vars other packages write, most written first
	Outside []Outside // packages outside the repo it calls, most called first
}

// Export is an exported func, method (of an exported type) or type, with its
// uses from other repo packages: callers (OutsideUses) or type refs.
type Export struct {
	Kind DeclKind
	ID   string
	Pos  string
	Uses int
}

// Owned is a field or var of the package with the writes other repo
// packages make to it, by kind.
type Owned struct {
	Kind   DeclKind // field or var
	ID     string
	Pos    string
	Writes map[graph.AccessKind]int // no zeros
	Total  int
}

// Outside is a package outside the repo and how many calls the package makes to it.
type Outside struct {
	Path  string
	Calls int
}

// PackageInfo returns what pkg says about p.
func (ix *Index) PackageInfo(p *graph.Package) PackageInfo {
	info := PackageInfo{PackageUse: PackageUse{Package: p}}
	for _, imp := range p.Imports.Internal {
		if q := ix.pkgByPath[imp]; q != nil {
			info.Imports = append(info.Imports, q)
		}
	}
	for _, e := range ix.edges { // sorted by From
		if e.To == p.Path {
			info.ImportedBy = append(info.ImportedBy, ix.pkgByPath[e.From])
		}
	}
	info.Importers = len(info.ImportedBy)

	uses := ix.OutsideUses()
	for id, f := range ix.funcs {
		if f.Package != p.Path || f.Pos == "" {
			continue
		}
		info.CallsIn += uses[id]
		if !f.Exported || f.Parent != "" {
			continue
		}
		k := FuncDecl
		if f.Owner != "" {
			if t := ix.types[f.Owner]; t == nil || !t.Exported {
				continue // a method of an unexported or local type
			}
			k = MethodDecl
		}
		info.API = append(info.API, Export{k, id, f.Pos, uses[id]})
	}
	refs := map[string]int{}
	for _, r := range ix.typeRefs {
		if t := ix.types[r.Type]; t != nil && t.Package == p.Path && ix.pkgOf(r.Referrer) != p.Path {
			refs[t.ID]++
		}
	}
	for id, t := range ix.types {
		if t.Package == p.Path && t.Exported && !strings.Contains(id, "#") {
			info.API = append(info.API, Export{typeDecls[t.Kind], id, t.Pos, refs[id]})
		}
	}
	slices.SortFunc(info.API, func(a, b Export) int {
		return cmp.Or(cmp.Compare(b.Uses, a.Uses), comparePos(a.Pos, b.Pos), cmp.Compare(a.ID, b.ID))
	})

	owned := map[string]*Owned{}
	for i := range ix.accesses {
		a := &ix.accesses[i]
		if a.Kind == graph.ReadAccess || a.Kind == graph.EscapeAccess || ix.pkgOf(a.Accessor) == p.Path {
			continue
		}
		o := owned[a.Target]
		if o == nil {
			if v := ix.varByID[a.Target]; v != nil && v.Package == p.Path {
				o = &Owned{Kind: VarDecl, ID: v.ID, Pos: v.Pos}
			} else if r, ok := ix.fields[a.Target]; ok && r.owner.Package == p.Path {
				o = &Owned{Kind: FieldDecl, ID: r.field.ID, Pos: r.field.Pos}
			} else {
				continue
			}
			o.Writes = map[graph.AccessKind]int{}
			owned[a.Target] = o
		}
		o.Writes[a.Kind]++
		o.Total++
	}
	for _, o := range owned {
		info.State = append(info.State, *o)
	}
	slices.SortFunc(info.State, func(a, b Owned) int {
		return cmp.Or(cmp.Compare(b.Total, a.Total), comparePos(a.Pos, b.Pos), cmp.Compare(a.ID, b.ID))
	})

	calls := map[string]int{}
	for caller, cs := range ix.byCaller {
		if ix.pkgOf(caller) != p.Path {
			continue
		}
		for _, c := range cs {
			if f := ix.funcs[c.Callee]; f != nil && f.Pos == "" {
				path := f.Package
				if path == "" {
					path = "builtin" // (error).Error: Go's docs list the universe scope as package builtin
				}
				calls[path]++
			}
		}
	}
	for path, n := range calls {
		info.Outside = append(info.Outside, Outside{path, n})
	}
	slices.SortFunc(info.Outside, func(a, b Outside) int {
		return cmp.Or(cmp.Compare(b.Calls, a.Calls), cmp.Compare(a.Path, b.Path))
	})
	return info
}
