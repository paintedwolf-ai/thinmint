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

// project answers what the settings of the runners and the code of the project say
// about its tests. It knows nothing of a single test.
type project struct {
	program
	*frameworks.Set
	scan     *Scan
	text     func(syntax.Node) (string, bool) // the constant text of an expression
	reads    map[reading]markReads
	declared map[declaring][]string
	matches  map[fileRule]answer
}

// reading is a directory whose tests share what the runner's settings select.
type reading struct {
	by  *frameworks.MarkReaders
	dir string
}

func newProject(s *Scan, text func(syntax.Node) (string, bool)) *project {
	return &project{program: s.program, Set: s.set, scan: s, text: text, reads: map[reading]markReads{}, declared: map[declaring][]string{}}
}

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
	if reads := e.project.markReads(value.Tree(), r.origin.Framework); reads.any || slices.Contains(reads.names, name) {
		row.Modifies, row.SkipWhen = []string{"skip"}, "unknown"
	}
	marks := r.row.Marks
	r.row = &row
	if slices.Contains(e.project.declaredMarks(value.Tree(), r.origin.Framework, marks), name) {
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
func (p *project) declaredMarks(t *syntax.Tree, framework string, by *frameworks.Marks) []string {
	key := declaring{by, path.Dir(t.Path())}
	if out, ok := p.declared[key]; ok || by.Declared == nil {
		return out
	}
	var out []string
	for dir := key.dir; ; dir = path.Dir(dir) {
		if set, sections, ok := p.settingsIn(dir, p.Settings(framework)); ok {
			for _, line := range set.lines(sections, by.Declared.Option) {
				out = append(out, markOfLine(line))
			}
		}
		if dir == "." || dir == "/" {
			break
		}
	}
	for _, name := range p.Marks(framework).Files {
		files := around(p, t, name)
		if path.Base(t.Path()) == name {
			files = append(files, t)
		}
		for _, f := range files {
			out = append(out, p.declaredBy(f.Root(), by.Declared)...)
		}
	}
	p.declared[key] = out
	return out
}

// declaredBy lists the marks that calls in a file declare. A line that is not
// constant declares none that is known.
func (p *project) declaredBy(n syntax.Node, by *frameworks.Declared) []string {
	var out []string
	if callee := n.One(syntax.PartCallee); n.Kind() == syntax.Call && callee.Kind() == syntax.Member && callee.One(syntax.PartName).Name() == by.By {
		if args := n.All(syntax.PartArguments); len(args) == 2 {
			option, isOption := p.text(argumentValue(args[0]))
			line, constant := p.text(argumentValue(args[1]))
			if isOption && constant && option == by.Option {
				out = append(out, markOfLine(line))
			}
		}
	}
	for _, c := range n.Children() {
		out = append(out, p.declaredBy(c, by)...)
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
	if reads := e.project.markReads(r.at.Tree(), r.origin.Framework); reads.any || slices.Contains(reads.names, name) {
		row := *r.row
		row.Modifies, row.SkipWhen = []string{"skip"}, "unknown"
		r.row = &row
	}
	return r
}

// around returns the files with this name from the directory of t to the root.
func around(p program, t *syntax.Tree, name string) []*syntax.Tree {
	var out []*syntax.Tree
	for dir := path.Dir(t.Path()); ; dir = path.Dir(dir) {
		if other, ok := p.Tree(path.Join(dir, name)); ok && other != t {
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
func (p *project) markReads(t *syntax.Tree, framework string) markReads {
	by := p.Marks(framework)
	key := reading{by, path.Dir(t.Path())}
	if out, ok := p.reads[key]; ok {
		return out
	}
	var out markReads
	out.add(p.scan.sight(t).marksReadBy(by))
	for _, option := range by.Configured {
		for dir := key.dir; ; dir = path.Dir(dir) {
			for _, f := range p.Settings(framework) {
				out.add(p.selectedIn(path.Join(dir, f.File), f.Sections, option))
			}
			if dir == "." || dir == "/" {
				break
			}
		}
	}
	p.reads[key] = out
	return out
}

func (c *carriers) readsIn(n syntax.Node) markReads {
	var out markReads
	if n.Kind() == syntax.Member && slices.Contains(c.by.ReadBy, n.One(syntax.PartName).Name()) && c.carries(n.One(syntax.PartObject)) {
		if name, ok := c.markRead(n); ok {
			out.names = append(out.names, name)
		} else {
			out.any = true
		}
	}
	for _, child := range n.Children() {
		out.add(c.readsIn(child))
	}
	return out
}

// markRead is the mark that one use reads: the first argument of a call, or
// what is looked up as in "slow" in item.keywords.
func (p *project) markRead(n syntax.Node) (string, bool) {
	up := n.Parent()
	switch up.Kind() {
	case syntax.Call:
		if args := up.All(syntax.PartArguments); len(args) > 0 && up.One(syntax.PartCallee) == n {
			return p.text(argumentValue(args[0]))
		}
	case syntax.OperatorNode:
		if ops, operands := up.Ops(), up.All(syntax.PartOperands); len(ops) == 1 && (ops[0] == syntax.OpIn || ops[0] == syntax.OpNotIn) && len(operands) == 2 && operands[1] == n {
			return p.text(operands[0])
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
	markName     = regexp.MustCompile(`\w+`)
	unreadable   = regexp.MustCompile(`[^\w\s().,=:-]`)
	pythonModule = regexp.MustCompile(`(?m)\bpython[\d.]*[ \t]+-m[ \t]+\S+`)
)

// selectedIn reads mark selection options from a parsed settings file when
// available, scoping TOML files to the runner's configured sections while
// preserving non-section INI commands (e.g. tox.ini [testenv]) and treating
// unparseable settings conservatively as any.
func (p *project) selectedIn(name string, sections []string, option string) markReads {
	set, ok := p.scan.settings[name]
	if !ok {
		return selected(string(p.scan.support[name]), option)
	}
	if set.values == nil {
		return markReads{any: true}
	}
	var out markReads
	for key, v := range set.values {
		if !set.keyInSections(key, sections) {
			if !set.toml {
				out.add(selected(v.text, option))
			}
			continue
		}
		if set.toml && !strings.HasSuffix(key, "\x00addopts") && !strings.HasSuffix(key, "\x00opts") {
			continue
		}
		if set.toml && !v.fixed && strings.HasPrefix(strings.TrimSpace(v.text), "[") {
			if args, known := set.arguments(v); known {
				out.add(selectedArgs(args, option))
			} else if strings.Contains(v.text, option) || strings.HasSuffix(key, "\x00addopts") {
				out.any = true
			}
			continue
		}
		if args, known := set.arguments(v); known {
			out.add(selectedArgs(args, option))
		} else {
			out.add(selected(v.text, option))
		}
	}
	return out
}

func keyInSections(key string, sections []string) bool {
	for _, s := range sections {
		if strings.HasPrefix(key, s+".") {
			return true
		}
	}
	return false
}

func selectedArgs(args []string, option string) markReads {
	var out markReads
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		var text string
		switch {
		case arg == option:
			if i+1 >= len(args) {
				out.any = true
				continue
			}
			i++
			text = args[i]
		case strings.HasPrefix(arg, option+"="):
			text = arg[len(option)+1:]
		case len(option) == 2 && option[0] == '-' && option[1] != '-' && strings.HasPrefix(arg, option):
			text = arg[len(option):]
		default:
			continue
		}
		out.any = out.any || text == "" || unreadable.MatchString(text)
		out.names = append(out.names, markName.FindAllString(text, -1)...)
	}
	return out
}

// selected finds the marks in the expressions that a configuration gives an
// option, as in -m "not slow" or ["-m", "not slow"].
func selected(config, option string) markReads {
	if option == "-m" {
		config = pythonModule.ReplaceAllString(config, "")
	}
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
