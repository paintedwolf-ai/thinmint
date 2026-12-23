package resolve

import (
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// route is one full name: a module, and the names that lead on from it.
type route struct {
	module  string
	members []string
}

// placed gives a Definite identity the full name of its declaration. A local
// has none, and neither has a file whose module nothing states.
func (p *Program) placed(id Identity) Identity {
	if id.Outcome != Definite || id.Module != "" || len(id.Members) > 0 {
		return id
	}
	f := p.fileOf(id.Decl)
	names, ok := p.leading(f, id.Decl)
	if !ok {
		return id
	}
	id.style = f.style()
	switch f.rules.ImportPath.By {
	case language.Declared:
		if names = append(f.packageName(), names...); id.space != nil {
			names = id.space.full()
		}
		full := f.outside(names)
		id.Module, id.Members = full.Module, full.Members
	case language.Directory:
		s := p.packageIn(path.Dir(f.path)).space
		if s != nil && s.name == f.root.Attr(syntax.AttrName) { // or no import reaches it
			id.Module = p.paths.moduleOf(f.rules.ImportPath, path.Dir(f.path))
		}
		if id.Module != "" {
			id.Members = names
		}
	case language.Include:
		if fn := id.Decl; fn.Kind() == syntax.Function && fn.One(syntax.PartReceiver).Valid() {
			of := p.query().spaceName(&decl{node: fn, from: fn})
			names = append(f.splitName(of), fn.Name())
		}
		id.Members = names
		if last := len(names) - 1; last > 0 && p.names != nil {
			full := id.style.write(route{"", names[:last]})
			if found, _ := p.names.Supplies(f.tree.Surface().Name, full, names[last]); found {
				id.Placed = []Assumption{{Reason: byCopy, Name: full, At: id.Decl}}
			}
		}
	case language.Package:
		module, assumed := p.paths.dottedOf(f.rules.ImportPath, f.path)
		id.Module, id.Members = module, names
		if assumed != "" {
			id.Placed = []Assumption{{Reason: "imports are searched in the directory", Name: assumed, At: f.root}}
		}
	}
	return id
}

// leading lists the names from a file to a declaration in it. It is false for
// one that code outside a function cannot name.
func (p *Program) leading(f *file, n syntax.Node) ([]string, bool) {
	var out []string
	for n.Kind() != syntax.Module {
		home := syntax.Node{}
		if d := f.said[n]; d != nil {
			out, home = append(out, d.name), d.home
		} else if n.Kind() == syntax.Function || n.Kind() == syntax.Class || n.Kind() == syntax.Field {
			out, home = append(out, n.Name()), f.homeOf(n)
		}
		if !home.Valid() || home.Kind() != syntax.Module && home.Kind() != syntax.Class {
			return nil, false
		}
		if t := n.One(syntax.PartReceiver); n.Kind() == syntax.Function && t.Valid() && home.Kind() == syntax.Module &&
			f.rules.ImportPath.By != language.Declared {
			out = append(out, lastName(t.One(syntax.PartType)))
		}
		if slices.Contains(out, "") {
			return nil, false
		}
		n = home
	}
	slices.Reverse(out)
	return out, true
}

// through adds the names by which a member was reached: a package can offer what
// one of its modules declares.
func (id Identity) through(of Identity, name string) Identity {
	if id.Outcome != Definite || of.Outcome != Definite {
		return id
	}
	known := id.routes()
	for _, r := range of.routes() {
		one := route{r.module, append(slices.Clone(r.members), name)}
		if !slices.ContainsFunc(known, func(other route) bool { return of.style.write(other) == of.style.write(one) }) {
			known = append(known, one)
			id.also = append(slices.Clone(id.also), one)
			id.style = of.style
		}
	}
	for _, a := range of.Placed {
		if !slices.Contains(id.Placed, a) {
			id.Placed = append(slices.Clone(id.Placed), a)
		}
	}
	return id
}

func (id Identity) routes() []route {
	if id.Module == "" && len(id.Members) == 0 {
		return slices.Clone(id.also)
	}
	return append([]route{{id.Module, id.Members}}, id.also...)
}

// moduleOf is the path by which an import names a directory, or empty.
func (ps *paths) moduleOf(rule language.ImportPath, dir string) string {
	parts := strings.Split(dir, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if slices.Contains(rule.Bundled, parts[i]) {
			return strings.Join(parts[i+1:], "/")
		}
	}
	var best root
	for _, r := range ps.roots {
		if !r.replaces && (r.dir == "." || dir == r.dir || strings.HasPrefix(dir, r.dir+"/")) && (best.dir == "" || best.dir == "." || len(r.dir) > len(best.dir)) {
			best = r
		}
	}
	switch best.dir {
	case "":
		return ""
	case ".":
		return path.Join(best.prefix, dir)
	}
	return path.Join(best.prefix, strings.TrimPrefix(dir, best.dir))
}

// dottedOf is the path by which an import names a file. assumed is the directory
// that has to be searched for that, unless it is a package at the top of the tree.
func (ps *paths) dottedOf(rule language.ImportPath, file string) (module, assumed string) {
	dir := ps.sourceRoot(rule, file)
	stem := strings.TrimPrefix(file, dir+"/")
	for _, suffix := range slices.Backward(rule.Suffixes) {
		if short, ok := strings.CutSuffix(stem, suffix); ok {
			stem = short
			break
		}
	}
	top, _, _ := strings.Cut(stem, "/")
	if dir != "." || !ps.isPackage(rule, top) {
		assumed = dir
	}
	return strings.ReplaceAll(stem, "/", "."), assumed
}
