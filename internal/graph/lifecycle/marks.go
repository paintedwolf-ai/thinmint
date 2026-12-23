package lifecycle

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// markReads is what the project reads of its own marks.
type markReads struct {
	names []string
	any   bool // a name that is not constant can be any mark
}

func (r *markReads) add(o markReads) {
	r.names, r.any = append(r.names, o.names...), r.any || o.any
}

// ownMark reads an annotation as a mark that only the project gives a meaning,
// if a row says so for the name it is a member of.
func (e *reader) ownMark(value syntax.Node, id resolve.Identity) (role, bool) {
	if id.Outcome != resolve.External || len(id.Members) < 2 {
		return role{}, false
	}
	of, name := id, id.Members[len(id.Members)-1]
	of.Members = id.Members[:len(id.Members)-1]
	m, ok := e.Row(surface(value), of)
	if !ok {
		return role{}, false
	}
	r := e.roleOf(m, value, id)
	if r.row == nil || r.row.Marks == nil {
		return role{}, false
	}
	row := frameworks.LifecycleRow{By: r.row.By, Modifies: []string{"tag"}}
	if reads := e.markReads(value.Tree(), r.origin.Framework, r.row.Marks); reads.any || slices.Contains(reads.names, name) {
		row.Modifies, row.SkipWhen = []string{"skip"}, "unknown"
	}
	marks := r.row.Marks
	r.row = &row
	if slices.Contains(e.declaredMarks(value.Tree(), r.origin.Framework, marks), name) {
		return r, true
	}
	return r.assuming(resolve.Assumption{Reason: NoPluginActs, Name: name, At: value}), true
}

// declaring is a directory whose tests share what the files around them declare.
type declaring struct {
	by  *frameworks.Marks
	dir string
}

// declaredMarks lists the marks that the project declares as its own around a
// file. Plugins declare theirs, so no plugin acts on these.
func (e *reader) declaredMarks(t *syntax.Tree, framework string, by *frameworks.Marks) []string {
	key := declaring{by, path.Dir(t.Path())}
	if out, ok := e.declared[key]; ok || by.Declared == nil {
		return out
	}
	var out []string
	for dir := key.dir; ; dir = path.Dir(dir) {
		if set, sections, ok := e.settingsIn(dir, e.Settings(framework)); ok {
			for _, line := range set.lines(sections, by.Declared.Option) {
				out = append(out, markOfLine(line))
			}
		}
		if dir == "." || dir == "/" {
			break
		}
	}
	for _, name := range by.Declared.In {
		files := e.around(t, name)
		if path.Base(t.Path()) == name {
			files = append(files, t)
		}
		for _, f := range files {
			out = append(out, e.declaredBy(f.Root(), by.Declared)...)
		}
	}
	e.declared[key] = out
	return out
}

// declaredBy lists the marks that calls in a file declare. A line that is not
// constant declares none that is known.
func (e *reader) declaredBy(n syntax.Node, by *frameworks.Declared) []string {
	var out []string
	if callee := n.One(syntax.PartCallee); n.Kind() == syntax.Call && callee.Kind() == syntax.Member && callee.One(syntax.PartName).Name() == by.By {
		if args := n.All(syntax.PartArguments); len(args) == 2 {
			option, isOption := e.constantText(argumentValue(args[0]))
			line, constant := e.constantText(argumentValue(args[1]))
			if isOption && constant && option == by.Option {
				out = append(out, markOfLine(line))
			}
		}
	}
	for _, c := range n.Children() {
		out = append(out, e.declaredBy(c, by)...)
	}
	return out
}

// markOfLine is the mark that a line such as "slow(reason): takes long" declares.
func markOfLine(line string) string {
	name, _, _ := strings.Cut(line, ":")
	name, _, _ = strings.Cut(name, "(")
	return strings.TrimSpace(name)
}

// readMark leaves open whether a test runs if the project reads the mark that the
// row itself describes.
func (e *reader) readMark(r role) role {
	if r.row == nil || r.row.Marks == nil {
		return r
	}
	name := r.id.Members[len(r.id.Members)-1]
	if reads := e.markReads(r.at.Tree(), r.origin.Framework, r.row.Marks); reads.any || slices.Contains(reads.names, name) {
		row := *r.row
		row.Modifies, row.SkipWhen = []string{"skip"}, "unknown"
		r.row = &row
	}
	return r
}

// around returns the files with this name from the directory of t to the root.
func (e *reader) around(t *syntax.Tree, name string) []*syntax.Tree {
	var out []*syntax.Tree
	for dir := path.Dir(t.Path()); ; dir = path.Dir(dir) {
		if other, ok := e.Tree(path.Join(dir, name)); ok && other != t {
			out = append(out, other)
		}
		if dir == "." || dir == "/" {
			return out
		}
	}
}

// markReads looks through every module of the project, since any can be loaded
// as a plugin, and through the configuration from the directory of the file
// outward.
func (e *reader) markReads(t *syntax.Tree, framework string, by *frameworks.Marks) markReads {
	if out, ok := e.marks[by]; ok {
		return out
	}
	out := e.readsIn(t.Root(), by.ReadBy)
	for _, name := range e.Dependencies(t.Path()) {
		if other, ok := e.Tree(name); ok {
			source := other.Source(other.Root().Span())
			if slices.ContainsFunc(by.ReadBy, func(member string) bool { return strings.Contains(source, member) }) {
				out.add(e.readsIn(other.Root(), by.ReadBy))
			}
		}
	}
	for _, option := range by.Configured {
		for dir := path.Dir(t.Path()); ; dir = path.Dir(dir) {
			for _, f := range e.Settings(framework) {
				data, there := e.support[path.Join(dir, f.File)]
				out.any = out.any || there && data == nil
				out.add(selected(string(data), option))
			}
			if dir == "." || dir == "/" {
				break
			}
		}
	}
	e.marks[by] = out
	return out
}

func (e *reader) readsIn(n syntax.Node, by []string) markReads {
	var out markReads
	if n.Kind() == syntax.Member && slices.Contains(by, n.One(syntax.PartName).Name()) {
		if name, ok := e.markRead(n); ok {
			out.names = append(out.names, name)
		} else {
			out.any = true
		}
	}
	for _, c := range n.Children() {
		out.add(e.readsIn(c, by))
	}
	return out
}

// markRead is the mark that one use reads: the first argument of a call, or
// what is looked up as in "slow" in item.keywords.
func (e *reader) markRead(n syntax.Node) (string, bool) {
	up := n.Parent()
	switch up.Kind() {
	case syntax.Call:
		if args := up.All(syntax.PartArguments); len(args) > 0 && up.One(syntax.PartCallee) == n {
			return e.constantText(argumentValue(args[0]))
		}
	case syntax.OperatorNode:
		if ops, operands := up.Ops(), up.All(syntax.PartOperands); len(ops) == 1 && (ops[0] == syntax.OpIn || ops[0] == syntax.OpNotIn) && len(operands) == 2 && operands[1] == n {
			return e.constantText(operands[0])
		}
	}
	return "", false
}

func argumentValue(n syntax.Node) syntax.Node {
	if n.Kind() == syntax.Argument {
		return n.One(syntax.PartValue)
	}
	return n
}

var (
	markName   = regexp.MustCompile(`\w+`)
	unreadable = regexp.MustCompile(`[^\w\s().,=:-]`)
)

// selected finds the marks in the expressions that a configuration gives an
// option, as in -m "not slow" or ["-m", "not slow"].
func selected(config, option string) markReads {
	at := `(?m)(?:^|[\s"'=\[,])` + regexp.QuoteMeta(option)
	form := regexp.MustCompile(at + `(?:"[ \t]*,[ \t]*"([^"\n]*)|'[ \t]*,[ \t]*'([^'\n]*)|[ \t=]*\\?"([^"\\\n]*)|[ \t=]*'([^'\n]*)|[ \t=]+([^\s"']*)|$)`)
	var out markReads
	for _, m := range form.FindAllStringSubmatch(config, -1) {
		text := m[1] + m[2] + m[3] + m[4] + m[5]
		out.any = out.any || text == "" || unreadable.MatchString(text)
		out.names = append(out.names, markName.FindAllString(text, -1)...)
	}
	return out
}
