// pkg.go implements `grepo pkg`: loadModule → Index.Packages, a line per
// repo package, or Index.Package → Index.PackageInfo, a line per fact about
// one; or --json, or the import graph as --format mermaid|dot.

package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/samippp/grepo/internal/graph"
	"github.com/samippp/grepo/internal/query"
	"github.com/samippp/grepo/internal/source"
)

// pkgLimit is how many state and outside lines text prints before "N more".
const pkgLimit = 10

func newPkgCmd(a *app) *cobra.Command {
	var (
		all     bool
		formats *formatFlag
	)

	cmd := &cobra.Command{
		Use:   "pkg [package] [path | github-link]",
		Short: "A repo's packages by how central they are, or what one package is to the rest",
		Long: `Pkg with no package prints the repo's packages, at their directories,
most imported first (ties by calls in from other packages):

  dir/: import path  [imported by N, M calls in]

With a package, it prints what that package is to the rest of the repo,
a fact per line, tagged with what it is:

  dir/: import path  [package: imported by N, M calls in]
  dir/: import path  [imports]          repo packages it imports
  dir/: import path  [imported by]      repo packages importing it
  path:line:col: name: source line  [API: method, N callers]
  path:line:col: name: source line  [state: N assigns from other packages]
  net/http  [outside: N calls]

API is its exported funcs, methods and types that other repo packages
use, most used first: callers as callers counts them, without calls
through an interface, or type refs. The rest are summed up in one line,
"no outside callers or refs found": many are reached only through
interfaces or from outside the repo. State is its fields and package
vars other packages write, and outside the packages outside the repo it
calls; the first 10 of each, then a count of the rest. --all lists
everything; --json always does.

A package is named by its import path, its directory (./store, relative
to the module root, or one on disk), its name or a path suffix
(caddyhttp, modules/caddyhttp). A single argument that's a directory on
disk is its package, but the module root (or a GitHub link, https://
and all) is the repo: its packages are listed. Name the root package to
see it.

--format mermaid or dot draws the import graph: the package with its
imports and importers, or with no package, the whole repo.

Calls in and API callers count calls, a function passed as a value, and
calls through a local; the module is loaded from source each time.

Exit codes, as grep's: 0 something found, 1 nothing, 2 error.`,
		Example: `  grepo pkg
  grepo pkg ./modules/caddyhttp
  grepo pkg caddyhttp ~/src/caddy
  grepo pkg --format mermaid caddyhttp`,
		Args:        cobra.RangeArgs(0, 2),
		Annotations: map[string]string{quiet: "true"},
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := formats.get(cmd)
			if err != nil {
				return err
			}
			name, where, byDir := "", ".", false
			switch len(args) {
			case 1:
				if fi, err := os.Stat(args[0]); err == nil && fi.IsDir() {
					where, byDir = args[0], true
				} else if _, _, err := source.ParseGitHubURL(args[0]); err == nil && strings.Contains(args[0], "://") {
					where = args[0] // without the scheme, it's an import path: github.com/x/y/pkg
				} else {
					name = args[0]
				}
			case 2:
				name, where = args[0], args[1]
			}
			m, err := loadModule(cmd.Context(), a.log, where, loadOptions{})
			if err != nil {
				return err
			}
			rg := newRepoGraph(m)
			p := newPrinter(rg)
			out := cmd.OutOrStdout()

			var pkg *graph.Package
			switch {
			case byDir && filepath.Clean(m.dir) != filepath.Clean(m.res.Dir):
				if rg.prefer == "" {
					return fmt.Errorf("no Go package in %s", args[0])
				}
				pkg, _ = rg.ix.Package(rg.prefer, "")
			case name != "":
				pkg, err = rg.ix.Package(name, rg.prefer)
				if amb, ok := errors.AsType[*query.AmbiguousError](err); ok {
					return p.ambiguous(cmd.ErrOrStderr(), amb)
				} else if err != nil {
					return err
				}
			}

			if pkg == nil {
				pkgs := rg.ix.Packages()
				switch format {
				case "json":
					err = writeJSON(out, p.packagesJSON(pkgs))
				case "mermaid", "dot":
					err = repoDiagram(p, pkgs).write(out, cmd.ErrOrStderr(), format, "packages")
				default:
					err = printPackages(out, p, pkgs)
				}
				if err == nil && len(pkgs) == 0 {
					return errNoResults
				}
				return err
			}

			info := rg.ix.PackageInfo(pkg)
			switch format {
			case "json":
				return writeJSON(out, p.packageJSON(info))
			case "mermaid", "dot":
				return packageDiagram(p, info).write(out, cmd.ErrOrStderr(), format, "pkg")
			}
			return printPackage(out, p, info, all)
		},
	}

	formats = addFormatFlags(cmd, "text", "json", "mermaid", "dot")
	cmd.Flags().BoolVar(&all, "all", false, "every export, written field or var, and outside package, not just the first")
	return cmd
}

// useTag is "imported by 3, 12 calls in".
func useTag(u query.PackageUse) string {
	imp := "not imported"
	if u.Importers > 0 {
		imp = fmt.Sprintf("imported by %d", u.Importers)
	}
	return imp + ", " + count(u.CallsIn, "call in", "calls in")
}

// printPackages prints a line per package: dir/: import path  [imported by N, M calls in].
func printPackages(w io.Writer, p *printer, pkgs []query.PackageUse) error {
	for _, u := range pkgs {
		if _, err := fmt.Fprintf(w, "%s: %s  [%s]\n", p.dir(u.Package.Dir), u.Package.Path, useTag(u)); err != nil {
			return err
		}
	}
	return nil
}

// printPackage prints info a fact per line: the package, its imports and
// importers, API, state written from other packages, then outside calls.
func printPackage(w io.Writer, p *printer, info query.PackageInfo, all bool) error {
	ix := p.rg.ix
	here := p.dir(info.Package.Dir)
	var lines []string
	add := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	decl := func(id, pos, tag string) {
		text := p.path(pos) + ": " + ix.Short(id)
		if line := p.line(pos); line != "" {
			text += ": " + line
		}
		add("%s  [%s]", text, tag)
	}

	add("%s: %s  [package: %s]", here, info.Package.Path, useTag(info.PackageUse))
	for _, q := range info.Imports {
		add("%s: %s  [imports]", p.dir(q.Dir), q.Path)
	}
	for _, q := range info.ImportedBy {
		add("%s: %s  [imported by]", p.dir(q.Dir), q.Path)
	}

	unused := 0
	for _, e := range info.API {
		if e.Uses == 0 && !all {
			unused++
			continue
		}
		decl(e.ID, e.Pos, "API: "+string(e.Kind)+", "+exportUses(e))
	}
	if unused > 0 {
		add("%s: %s, no outside callers or refs found  [API]", here, count(unused, "more export", "more exports"))
	}

	for i, o := range info.State {
		if i == pkgLimit && !all {
			add("%s: %d more written from other packages  [state]", here, len(info.State)-i)
			break
		}
		var counts []string
		for _, k := range writeOrder {
			if n := o.Writes[k.kind]; n > 0 {
				counts = append(counts, count(n, k.one, k.many))
			}
		}
		decl(o.ID, o.Pos, "state: "+strings.Join(counts, ", ")+" from other packages")
	}

	for i, o := range info.Outside {
		if i == pkgLimit && !all {
			add("%s: %d more outside packages  [outside]", here, len(info.Outside)-i)
			break
		}
		add("%s  [outside: %s]", o.Path, count(o.Calls, "call", "calls"))
	}

	for _, l := range lines {
		if _, err := fmt.Fprintln(w, l); err != nil {
			return err
		}
	}
	return nil
}

// exportUses is "2 callers" or "5 refs".
func exportUses(e query.Export) string {
	if e.Kind == query.FuncDecl || e.Kind == query.MethodDecl {
		return count(e.Uses, "caller", "callers")
	}
	return count(e.Uses, "ref", "refs")
}

// pkgJSON is a repo package in --json: its directory as printed.
type pkgJSON struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Dir       string `json:"dir"`
	Importers *int   `json:"importers,omitempty"`
	CallsIn   *int   `json:"callsIn,omitempty"`
}

func (p *printer) pkgJSON(pkg *graph.Package) pkgJSON {
	return pkgJSON{Path: pkg.Path, Name: pkg.Name, Dir: p.dir(pkg.Dir)}
}

func (p *printer) useJSON(u query.PackageUse) pkgJSON {
	js := p.pkgJSON(u.Package)
	js.Importers, js.CallsIn = &u.Importers, &u.CallsIn
	return js
}

// packagesJSON is --json with no package: the packages, ranked.
type packagesJSON struct {
	Base     string    `json:"base"`
	Packages []pkgJSON `json:"packages"`
}

func (p *printer) packagesJSON(pkgs []query.PackageUse) packagesJSON {
	out := packagesJSON{Base: filepath.ToSlash(p.rg.base), Packages: []pkgJSON{}}
	for _, u := range pkgs {
		out.Packages = append(out.Packages, p.useJSON(u))
	}
	return out
}

// packageJSON is --json for a package: everything text prints, nothing cut.
type packageJSON struct {
	Base       string        `json:"base"`
	Package    pkgJSON       `json:"package"`
	Imports    []pkgJSON     `json:"imports"`    // repo packages
	Stdlib     []string      `json:"stdlib"`     // standard library imports
	External   []string      `json:"external"`   // other imports outside the repo
	ImportedBy []pkgJSON     `json:"importedBy"` // repo packages
	API        []exportJSON  `json:"api"`
	State      []ownedJSON   `json:"state"`
	Outside    []outsideJSON `json:"outside"`
}

// exportJSON is an export with its uses from other repo packages.
type exportJSON struct {
	Kind    query.DeclKind `json:"kind"`
	ID      string         `json:"id"`
	Pos     string         `json:"pos"`
	Line    string         `json:"line,omitempty"`
	Callers *int           `json:"callers,omitempty"` // func, method
	Refs    *int           `json:"refs,omitempty"`    // types
}

// ownedJSON is a field or var with the writes other repo packages make to it.
type ownedJSON struct {
	Kind   query.DeclKind           `json:"kind"`
	ID     string                   `json:"id"`
	Pos    string                   `json:"pos"`
	Line   string                   `json:"line,omitempty"`
	Writes map[graph.AccessKind]int `json:"writes"` // by kind, no zeros
}

type outsideJSON struct {
	Package string `json:"package"`
	Calls   int    `json:"calls"`
}

func (p *printer) packageJSON(info query.PackageInfo) packageJSON {
	out := packageJSON{
		Base:       filepath.ToSlash(p.rg.base),
		Package:    p.useJSON(info.PackageUse),
		Imports:    []pkgJSON{},
		Stdlib:     info.Package.Imports.Stdlib,
		External:   info.Package.Imports.External,
		ImportedBy: []pkgJSON{},
		API:        []exportJSON{},
		State:      []ownedJSON{},
		Outside:    []outsideJSON{},
	}
	if out.Stdlib == nil {
		out.Stdlib = []string{}
	}
	if out.External == nil {
		out.External = []string{}
	}
	for _, q := range info.Imports {
		out.Imports = append(out.Imports, p.pkgJSON(q))
	}
	for _, q := range info.ImportedBy {
		out.ImportedBy = append(out.ImportedBy, p.pkgJSON(q))
	}
	for _, e := range info.API {
		js := exportJSON{Kind: e.Kind, ID: e.ID, Pos: p.path(e.Pos), Line: p.line(e.Pos)}
		if e.Kind == query.FuncDecl || e.Kind == query.MethodDecl {
			js.Callers = &e.Uses
		} else {
			js.Refs = &e.Uses
		}
		out.API = append(out.API, js)
	}
	for _, o := range info.State {
		out.State = append(out.State, ownedJSON{Kind: o.Kind, ID: o.ID, Pos: p.path(o.Pos), Line: p.line(o.Pos), Writes: o.Writes})
	}
	for _, o := range info.Outside {
		out.Outside = append(out.Outside, outsideJSON{o.Path, o.Calls})
	}
	return out
}

// pkgLabel is a package's node label: its directory, or its name at the root.
func pkgLabel(pkg *graph.Package) string {
	if pkg.Dir == "." {
		return pkg.Name
	}
	return pkg.Dir
}

// repoDiagram draws the repo's import graph, packages in rank order.
func repoDiagram(p *printer, pkgs []query.PackageUse) *diagram {
	b := newDiagramBuilder(p)
	b.noRoot, b.tooBig = true, "one package's: grepo pkg --format mermaid <package>"
	for _, u := range pkgs {
		b.node(u.Package.Path, pkgLabel(u.Package), funcNode, false)
	}
	for _, e := range p.rg.ix.Edges() {
		b.edge(dedge{from: b.index[e.From], to: b.index[e.To]})
	}
	return b.diagram
}

// packageDiagram draws info's package, its importers and its imports.
func packageDiagram(p *printer, info query.PackageInfo) *diagram {
	b := newDiagramBuilder(p)
	self := b.node(info.Package.Path, pkgLabel(info.Package), funcNode, false)
	for _, q := range info.ImportedBy {
		b.edge(dedge{from: b.node(q.Path, pkgLabel(q), funcNode, false), to: self})
	}
	for _, q := range info.Imports {
		b.edge(dedge{from: self, to: b.node(q.Path, pkgLabel(q), funcNode, false)})
	}
	return b.diagram
}
