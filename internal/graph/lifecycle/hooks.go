package lifecycle

import (
	"path"
	"slices"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// The order in which hooks run before a test.
const (
	forScope = iota // once for each class, suite or file
	building        // the constructors
	forTest
	stages
)

// planned is a hook that applies to one test.
type planned struct {
	declared
	hook Hook
}

func (p planned) stage() int {
	if p.hook.Shared {
		return forScope
	}
	return forTest
}

// schedule holds what runs before and after a test.
type schedule struct{ before, after [stages][]Hook }

// around adds a hook inside all that are there. What it does after the test
// comes first then.
func (s *schedule) around(p planned) {
	at := p.stage()
	s.before[at] = append(s.before[at], p.hook)
	if p.hook.Around.Valid() {
		s.after[at] = slices.Insert(s.after[at], 0, p.hook)
	}
}

// unasked schedules the hooks and providers that run without being asked for.
// What a scope runs after the test comes before what the scopes around it run.
func (e *engine) unasked(t *Test, f *found, scopes []*scope, in *inputs) *schedule {
	out := &schedule{}
	in.plan = out
	in.ran = map[syntax.Node]bool{}
	for _, name := range e.searchedFiles(surface(f.at)) {
		for _, s := range slices.Backward(in.outward(f.at.Tree(), name)) {
			for _, p := range e.hooksOf(s, name, f, in, &t.Gaps) {
				t.assume(p.role)
				out.around(p)
			}
		}
	}
	for i, s := range scopes {
		if s.kind == inClass {
			if h, ok := e.constructor(t, f, s, in, i == len(scopes)-1); ok {
				out.before[building] = append(out.before[building], h)
			}
		}
		var earlyBefore, lastBefore, early, last [stages][]Hook
		for _, p := range e.hooksOf(s, "", f, in, &t.Gaps) {
			at := p.stage()
			if p.row.When != "after" {
				if p.first() {
					earlyBefore[at] = append(earlyBefore[at], p.hook)
				} else {
					lastBefore[at] = append(lastBefore[at], p.hook)
				}
			}
			switch {
			case p.row.When == "after" && p.first():
				early[at] = append(early[at], p.hook)
			case p.row.When == "after" && p.row.Order == "written":
				last[at] = append(last[at], p.hook)
			case p.row.When == "after", p.hook.Around.Valid():
				last[at] = slices.Insert(last[at], 0, p.hook)
			}
		}
		for at := range out.before {
			out.before[at] = slices.Concat(out.before[at], earlyBefore[at], lastBefore[at])
		}
		for at := range out.after {
			out.after[at] = slices.Concat(early[at], last[at], out.after[at])
		}
	}
	return out
}

// searchedFiles lists the names of the files outside the test's own in which
// rows look for providers.
func (e *reader) searchedFiles(surface string) []string {
	if out, ok := e.searches[surface]; ok {
		return out
	}
	out := []string{}
	for _, m := range e.Registrations(surface) {
		row, _ := m.Lifecycle(frameworks.Call{})
		if row == nil || row.Registers != "provider" {
			continue
		}
		for _, where := range row.Searched {
			if where != inFile && where != inClass && !slices.Contains(out, where) {
				out = append(out, where)
			}
		}
	}
	e.searches[surface] = out
	return out
}

// reaching leaves out the classes around a class that no row makes a nested
// suite. The runner treats such a class as if it stood alone.
func reaching(scopes []*scope) []*scope {
	var out []*scope
	alone := false
	for _, s := range slices.Backward(scopes) {
		if s.kind == inClass {
			if alone {
				continue
			}
			alone = s.suite.row == nil || s.suite.row.By == "base"
		}
		out = append(out, s)
	}
	slices.Reverse(out)
	return out
}

// hooksOf lists the hooks of one scope and its bases, without those that a
// derived class overrides. Of a file around the test, which has a name here,
// only the providers count whose rows look into files of that name.
func (e *engine) hooksOf(s *scope, file string, f *found, in *inputs, gaps *[]Gap) []planned {
	var out []planned
	family := s.family()
	for i, c := range family {
		for _, d := range c.hooks {
			if file != "" && !(d.registers("provider") && slices.Contains(d.row.Searched, file)) {
				continue
			}
			if d.mark.never || e.overridden(d, family[i+1:]) || foreign(d, f) && twin(c.hooks, d, f) {
				continue
			}
			if reason := doubt(d, f); reason != "" {
				*gaps = append(*gaps, Gap{At: d.decl, Reason: reason})
				continue
			}
			from := s
			if d.registers("provider") && len(d.row.Searched) > 0 && len(d.names) > 0 {
				if e.hidden(d, family[i+1:]) {
					continue
				}
				near, reason := in.provider(d.names[0], d.row.Searched)
				switch {
				case reason != "":
					*gaps = append(*gaps, Gap{At: d.decl, Reason: reason})
					continue
				case !near.decl.Valid() || in.ran[near.decl]:
					continue
				case near.decl != d.decl: // it runs by its name, so the nearest of that name does
					d, from = near, near.scope
				}
				in.ran[d.decl] = true
			}
			out = append(out, planned{d, e.hook(d, from, in, gaps)})
		}
	}
	slices.SortStableFunc(out, func(a, b planned) int {
		switch {
		case a.first() == b.first():
			return 0
		case a.first():
			return -1
		}
		return 1
	})
	return out
}

func (d declared) hook() Hook {
	h := Hook{
		Body:   d.body.body(),
		Result: Result(d.row.Result),
		Shared: d.row.Each == "scope" || d.row.Shared,
		Around: aroundOf(d.body, d.row.RunsAt),
	}
	if d.registers("provider") && d.row.Through == "parameter" {
		h.Provider = d.body.node
	}
	return h
}

// completionParameter returns the parameter at row.Completion among the
// parameters left after supplied, when JavaScript Function.prototype.length
// (stopping before the first default or rest parameter) includes it.
func completionParameter(c callable, row *frameworks.LifecycleRow, supplied []syntax.Node) (syntax.Node, bool) {
	if row == nil || row.Completion == nil || !c.valid() {
		return syntax.Node{}, false
	}
	params := c.parameters()
	length := 0
	for _, p := range params {
		if p.One(syntax.PartDefault).Valid() || variadic(p) {
			break
		}
		length++
	}
	rem := 0
	for i, p := range params {
		if i >= length {
			return syntax.Node{}, false
		}
		if slices.Contains(supplied, p) {
			continue
		}
		if rem == *row.Completion {
			return p, true
		}
		rem++
	}
	return syntax.Node{}, false
}

// completionGap reports when a callback parameter or unread signature may
// control completion of a hook or test.
func completionGap(at syntax.Node, c callable, row *frameworks.LifecycleRow, supplied []syntax.Node, what string) (Gap, bool) {
	if row == nil || row.Completion == nil || !c.valid() {
		return Gap{}, false
	}
	if _, ok := completionParameter(c, row, supplied); ok || c.node.One(syntax.PartUnread).Valid() {
		return Gap{At: at, Reason: "a callback may control " + what + " completion"}, true
	}
	return Gap{}, false
}

func (e *engine) hook(d declared, s *scope, in *inputs, gaps *[]Gap) Hook {
	h := d.hook()
	if g, ok := completionGap(d.decl, d.body, d.row, nil, "hook"); ok {
		h.Result = ResultIgnored
		*gaps = append(*gaps, g)
	}
	from := in.within(s)
	if d.registers("provider") {
		from = in.making(d)
	}
	h.Inputs = from.of(d.body, d.role, nil)
	if at := returnsCode(d.body); at.Valid() {
		*gaps = append(*gaps, Gap{At: at, Reason: "what a hook returns may run after the test"})
	}
	if d.row.When == "around" && !h.Around.Valid() {
		*gaps = append(*gaps, Gap{At: d.decl, Reason: "where a hook runs the test is not known"})
	}
	return h
}

// asked lists the providers that annotations name, without those that run unasked.
func (e *engine) asked(t *Test, f *found, scopes []*scope, in *inputs) []planned {
	roles := slices.Clone(f.others)
	for _, s := range slices.Backward(scopes) {
		for _, c := range s.family() {
			roles = append(roles, c.asks...)
		}
	}
	var out []planned
	for _, r := range roles {
		if r.row == nil {
			continue
		}
		for _, place := range r.row.Asks {
			nodes, open := e.source(r.at, r.row.Takes, place)
			if open {
				t.Gaps = append(t.Gaps, Gap{At: r.at, Reason: "which providers the test asks for is not known"})
			}
			for _, n := range nodes {
				name, ok := e.constantText(n)
				if !ok {
					t.Gaps = append(t.Gaps, Gap{At: n, Reason: "which providers the test asks for is not known"})
					continue
				}
				d, reason := in.provider(name, r.row.Searched)
				switch {
				case reason != "":
					t.Gaps = append(t.Gaps, Gap{At: n, Reason: reason})
				case d.decl.Valid() && !d.runsUnasked() && !in.ran[d.decl]:
					in.ran[d.decl] = true
					out = append(out, planned{d, e.hook(d, d.scope, in, &t.Gaps)})
				}
			}
		}
	}
	return out
}

// first reports whether a hook runs before the others of its scope.
func (d declared) first() bool { return d.row.Order == "first" }

// runsUnasked reports whether a provider runs for every test in its reach.
func (d declared) runsUnasked() bool { return d.row.When != "" }

// foreign reports whether a hook belongs only to other frameworks than the test.
func foreign(d declared, f *found) bool { return len(shared(d.frameworks, f.candidates())) == 0 }

// twin reports whether the framework of the test reads the same declaration as
// a hook of its own.
func twin(hooks []declared, d declared, f *found) bool {
	return slices.ContainsFunc(hooks, func(o declared) bool { return o.decl == d.decl && !foreign(o, f) })
}

// Ignore disputed arguments only when the hook cannot read them and
// nothing else about its execution differs between candidates.
func (d declared) openHook() bool {
	n := d.body.node
	if !d.paramsOnly || !n.Has(syntax.IsParamsOnly) || n.Has(syntax.IsAsync) ||
		n.Tree().HasLoss() || n.One(syntax.PartParameters).Valid() {
		return d.open() != nil
	}
	for _, field := range d.unknown {
		switch field {
		case "through", "matched", "provides", "completion_parameter":
		default:
			return d.open() != nil
		}
	}
	return d.open("through", "matched", "provides", "completion_parameter") != nil
}

// doubt says why it is not known whether or when a hook runs for the test.
func doubt(d declared, f *found) string {
	switch {
	case !d.body.valid():
		return "what a hook runs is not known"
	case d.mark.unsure || len(d.mark.when) > 0:
		return "a hook is registered under a condition"
	case d.unknownField("when") || d.unknownField("each") || d.unknownField("shared"):
		return "when a hook runs is not known"
	case d.unproven || d.unfit || d.openHook():
		return "whether and how the framework runs a hook is not known"
	case foreign(d, f):
		return "a hook belongs to another framework than the test"
	}
	return ""
}

// overridden reports whether a derived class declares the same method.
func (e *engine) overridden(d declared, derived []*scope) bool {
	if d.decl.Kind() != syntax.Function || d.decl.Has(syntax.IsPrivate) {
		return false
	}
	takes := len(d.decl.All(syntax.PartParameters))
	return slices.ContainsFunc(derived, func(s *scope) bool {
		return slices.ContainsFunc(e.members(s), func(m syntax.Node) bool {
			return m.Kind() == syntax.Function && m.Name() == d.decl.Name() && !m.Has(syntax.IsPrivate) && len(m.All(syntax.PartParameters)) == takes
		})
	})
}

// returnsCode finds a function that a hook returns itself.
func returnsCode(c callable) syntax.Node {
	body := c.body()
	items := []syntax.Node{body}
	if body.Kind() == syntax.Block {
		items = body.All(syntax.PartItems)
	}
	if len(items) == 0 {
		return syntax.Node{}
	}
	last := items[len(items)-1]
	if last.Kind() == syntax.Exit && last.Attr(syntax.AttrForm) == "return" {
		last = last.One(syntax.PartValue)
	}
	if last.Valid() && last.Kind() == syntax.Lambda {
		return last
	}
	return syntax.Node{}
}

// aroundOf finds where a hook or provider runs the test: at its yield, or where
// it uses its parameter.
func aroundOf(c callable, at string) syntax.Node {
	body, name := c.body(), ""
	if params := c.parameters(); at == "parameter" && len(params) == 1 {
		name = parameterName(params[0])
	}
	if !body.Valid() || at != "yield" && name == "" {
		return syntax.Node{}
	}
	return findRun(body, name)
}

// findRun finds the first use of a name, or the first yield if there is no name.
func findRun(n syntax.Node, name string) syntax.Node {
	switch n.Kind() {
	case syntax.Yield:
		if name == "" {
			return n
		}
	case syntax.Function, syntax.Class:
		return syntax.Node{}
	case syntax.Call:
		if leadsTo(n.One(syntax.PartCallee), name) {
			return n
		}
	case syntax.Member:
		if leadsTo(n, name) {
			return n
		}
	}
	for _, child := range n.Children() {
		if at := findRun(child, name); at.Valid() {
			return at
		}
	}
	return syntax.Node{}
}

// leadsTo reports whether a callee is a name or a member of it.
func leadsTo(n syntax.Node, name string) bool {
	for n.Valid() && n.Kind() == syntax.Member {
		n = n.One(syntax.PartObject)
	}
	return name != "" && n.Valid() && n.Kind() == syntax.Name && n.Name() == name
}

// constructor is a hook where the framework makes an instance for the test. The
// class can say so, or the row of the test for the class that holds it.
func (e *engine) constructor(t *Test, f *found, s *scope, in *inputs, holds bool) (Hook, bool) {
	r := s.suite
	if (r.row == nil || r.row.Instance == "" && !r.unknownField("instance")) && holds {
		r = f.role
	}
	name := s.node.Tree().Surface().Rules.Construct.Constructor
	if name == "" || r.row == nil || r.row.Instance == "" && !r.unknownField("instance") {
		return Hook{}, false
	}
	for _, c := range slices.Backward(s.family()) {
		for _, m := range e.members(c) {
			if m.Kind() != syntax.Function || m.Name() != name {
				continue
			}
			if r.unknownField("instance") {
				t.Gaps = append(t.Gaps, Gap{At: r.at, Reason: "how many tests share an instance is not known"})
			}
			body := callableOf(m)
			return Hook{
				Body: body.body(), Shared: r.row.Instance == "scope",
				Inputs: in.within(s).of(body, r, nil),
			}, true
		}
	}
	return Hook{}, false
}

// SharedWrites includes the current test because it can run more than
// once. Index the hook once rather than pairing its tests with one another.
func (s *Scan) SharedWrites(h Hook, owner *syntax.Tree) (map[resolve.Binding]bool, bool) {
	t := h.Body.Tree()
	// A shared provider defined outside the discovery scope may serve
	// other test files whose writes the index below does not cover.
	if t != owner && (t.Surface().Rules.ImportPath.By != "directory" || path.Dir(t.Path()) != path.Dir(owner.Path())) {
		return nil, false
	}
	// A provider can stay active between tests that do not request it.
	// Ordinary hooks only serve tests that schedule their body.
	key := h.Body
	if h.Provider.Valid() {
		key = h.Provider
	}
	writes, _ := s.shared.LoadOrStore(key, sync.OnceValues(func() (map[resolve.Binding]bool, bool) {
		files := []*syntax.Tree{t}
		if t.Surface().Rules.ImportPath.By == "directory" {
			files = s.sight(t).beside[path.Dir(t.Path())]
		}
		var bodies []syntax.Node
		seen := map[syntax.Node]bool{h.Body: true}
		include := func(body syntax.Node) {
			if !seen[body] {
				seen[body] = true
				bodies = append(bodies, body)
			}
		}
		for _, f := range files {
			if t.Surface().Rules.ImportPath.TestOnly(t.Path()) && !f.Surface().Rules.ImportPath.TestOnly(f.Path()) {
				continue
			}
			tests, open, err := s.Discover(f)
			if err != nil || f.HasLoss() {
				return nil, false
			}
			for _, u := range open {
				if !u.Settled() {
					include(u.Declaration)
				}
			}
			for _, test := range tests {
				test.afterSetup(h, include)
			}
		}
		return s.program.TestWrites(bodies)
	}))
	return writes.(func() (map[resolve.Binding]bool, bool))()
}

// afterSetup visits the code that a sibling can run after setup. A provider
// may resolve its inputs differently in another test, so visit the input
// graph once per test even when the provider body has already been included.
func (t *Test) afterSetup(setup Hook, include func(syntax.Node)) {
	// A parameter may have supplied an earlier hook as a dependency. A
	// sibling can also run while the provider is active without taking it.
	at := -1
	if !setup.Provider.Valid() {
		at = slices.IndexFunc(t.Before, func(h Hook) bool { return h.Body == setup.Body })
		if at < 0 {
			return
		}
	}
	seen := map[syntax.Node]bool{}
	var inputs func([]Input)
	inputs = func(list []Input) {
		for _, in := range list {
			if !in.Provider.Valid() || seen[in.Provider] {
				continue
			}
			seen[in.Provider] = true
			if body := callableOf(in.Provider).body(); body.Valid() {
				include(body)
			} else {
				include(in.Provider)
			}
			inputs(in.Inputs)
		}
	}
	include(t.Body)
	inputs(t.Inputs)
	for _, hooks := range [][]Hook{t.Before[at+1:], t.After} {
		for _, hook := range hooks {
			if hook.Body != setup.Body {
				include(hook.Body)
				inputs(hook.Inputs)
			}
		}
	}
}
