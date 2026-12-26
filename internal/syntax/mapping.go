package syntax

import (
	"embed"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// mapping says how one grammar writes the common tree.
type mapping struct {
	grammar    *grammar
	reserved   []string
	separators []string
	groups     map[string][]string // expanded to kinds
	kinds      map[string]*rule    // an unnamed token is written 'x'
	claims     map[string]bool     // kinds whose entry takes siblings
}

type mappingFile struct {
	Grammar    string              `doc:"grammar,required"`
	Like       string              `doc:"like"`
	Reserved   []string            `doc:"reserved"`
	Separators []string            `doc:"separators"` // tokens that only stand between things
	Groups     map[string][]string `doc:"groups"`
	Shared     map[string]*rule    `doc:"shared"`
	Kinds      map[string]*rule    `doc:"kinds,required"`
}

type table = map[string]string

type groups = map[string][]string

// rule is an entry of a mapping or a selector inside one. An entry makes nodes
// from a grammar node, and a selector finds or makes them for a part.
type rule struct {
	at docload.Node // where it is written

	Use         string  `doc:"use"` // a shared selector stands here
	Transparent trivia  `doc:"transparent"`
	Opaque      string  `doc:"opaque"`
	Jumps       bool    `doc:"jumps"`
	Escape      string  `doc:"escape"`
	Given       groups  `doc:"given"` // the kinds that an escape works on, by its own names
	Cases       []*rule `doc:"cases"`
	When        []*test `doc:"when"`
	Ignores     table   `doc:"ignores"` // a field, kind or token with the reason

	Is     Kind             `doc:"is"`
	Parts  map[Part]*rule   `doc:"parts"`
	Set    map[string]*with `doc:"set"`
	Every  *rule            `doc:"every"`
	Fold   *rule            `doc:"fold"`
	Start  *rule            `doc:"start"` // what fold begins with
	Decode string           `doc:"decode"`

	Field     string   `doc:"field"`
	Child     []string `doc:"child"`
	Leading   []string `doc:"leading"`
	Following []string `doc:"following"` // any takes every later sibling
	Self      bool     `doc:"self"`
	Item      bool     `doc:"item"`
	SoFar     bool     `doc:"so_far"` // what fold has made
	Nested    *rule    `doc:"nested"` // what it finds, what it finds in that, and so on
	In        []*rule  `doc:"in"`
	Any       []*rule  `doc:"any"`
	All       []*rule  `doc:"all"`
	Split     string   `doc:"split"`
	Holes     bool     `doc:"holes"` // an empty group is a pattern that takes anything

	After  string  `doc:"after"`
	Before string  `doc:"before"`
	At     place   `doc:"at"`
	Where  []*test `doc:"where"`
	As     Kind    `doc:"as"`
}

// DecodeDoc reads a rule and keeps where it is written.
func (r *rule) DecodeDoc(n *docload.Node) error {
	type fields rule
	r.at.Span = n.Span
	if err := docload.Into(n, (*fields)(r)); err != nil {
		return err
	}
	for _, name := range sortedKeys(r.Given) {
		if len(r.Given[name]) == 0 {
			return n.Errorf("given has nothing for %s", name)
		}
	}
	return says(n, r)
}

// says rejects a key of n whose value in the struct v is empty, since it would
// read as if it were not there.
func says(n *docload.Node, v any) error {
	stated := map[string]bool{}
	for _, key := range keys(v) {
		stated[key] = true
	}
	for _, key := range n.Keys() {
		if !stated[key] {
			return n.Object[key].Errorf("%s is empty", key)
		}
	}
	return nil
}

// keys returns the keys whose fields in the struct v hold something.
func keys(v any) []string {
	var out []string
	s := reflect.Indirect(reflect.ValueOf(v))
	for i := range s.NumField() {
		key, _, _ := strings.Cut(s.Type().Field(i).Tag.Get("doc"), ",")
		f := s.Field(i)
		if list := f.Kind() == reflect.Slice || f.Kind() == reflect.Map; key != "" && !f.IsZero() && (!list || f.Len() > 0) {
			out = append(out, key)
		}
	}
	return out
}

// each replaces every rule written inside r, those of its tests and attributes
// included, by what edit returns for it.
func (r *rule) each(edit func(*rule) *rule) {
	one := func(p **rule) {
		if *p != nil {
			*p = edit(*p)
		}
	}
	for _, list := range [][]*rule{r.Cases, r.In, r.Any, r.All} {
		for i := range list {
			one(&list[i])
		}
	}
	one(&r.Every)
	one(&r.Fold)
	one(&r.Start)
	one(&r.Nested)
	for name := range r.Parts {
		r.Parts[name] = edit(r.Parts[name])
	}
	for _, w := range r.Set {
		one(&w.From)
		one(&w.Has)
		one(&w.Lacks)
	}
	for _, t := range slices.Concat(r.When, r.Where) {
		one(&t.Of)
		one(&t.Has)
		one(&t.Lacks)
	}
}

// inner returns the rules written inside r, apart from those of its tests.
func (r *rule) inner() []*rule {
	out := slices.Concat(r.Cases, r.In, r.Any, r.All)
	for _, x := range []*rule{r.Every, r.Fold, r.Start, r.Nested} {
		if x != nil {
			out = append(out, x)
		}
	}
	for _, p := range sortedKeys(r.Parts) {
		out = append(out, r.Parts[p])
	}
	return out
}

// named reports whether r can find a node whose text the grammar does not fix.
// The nodes of a field are taken to be tokens.
func (r *rule) named(groups map[string][]string) bool {
	var kind func(string) bool
	kind = func(name string) bool {
		if groups[name] != nil {
			return slices.ContainsFunc(groups[name], kind)
		}
		_, token := tokenText(name)
		return !token
	}
	if r.In != nil {
		return r.In[len(r.In)-1].named(groups)
	}
	return r.Self || r.Item || slices.ContainsFunc(r.Child, kind) ||
		slices.ContainsFunc(slices.Concat(r.Any, r.All), func(x *rule) bool { return x.named(groups) })
}

// siblings reports whether r takes siblings of the node it is for.
func (r *rule) siblings() bool {
	return r.Leading != nil || r.Following != nil || slices.ContainsFunc(r.inner(), (*rule).siblings)
}

// test is one condition of a when or where. All that it states must hold.
type test struct {
	Of      *rule    `doc:"of"` // what the test looks at, instead of the node
	Has     *rule    `doc:"has"`
	Lacks   *rule    `doc:"lacks"`
	Kind    []string `doc:"kind"`
	Word    []string `doc:"word"`
	AnyCase bool     `doc:"any_case"` // of word
	Count   *int     `doc:"count"`
	Parent  []string `doc:"parent"`
	Nearest *nearest `doc:"nearest"`
	Touches []string `doc:"touches"` // a token right before the node, with nothing between
}

// DecodeDoc reads a test, which must state something.
func (t *test) DecodeDoc(n *docload.Node) error {
	type fields test
	if err := docload.Into(n, (*fields)(t)); err != nil {
		return err
	}
	if len(n.Keys()) == 0 {
		return n.Errorf("a test that states nothing")
	}
	if t.Nearest != nil && (len(t.Nearest.Of) == 0 || len(t.Nearest.Is) == 0) {
		return n.Errorf("nearest needs kinds in of and is")
	}
	if err := anyCase(n, t.AnyCase, t.Word); err != nil {
		return err
	}
	return says(n, t)
}

// nearest holds if the closest ancestor among Of is one of Is.
type nearest struct {
	Of []string `doc:"of,required"`
	Is []string `doc:"is,required"`
}

// with is the value of an attribute: a constant, the text of what a selector
// finds, or whether it finds something.
type with struct {
	constant string
	From     *rule  `doc:"from"`
	Values   table  `doc:"values"`   // an empty value leaves the attribute out
	AnyCase  bool   `doc:"any_case"` // of values
	Decode   string `doc:"decode"`
	Has      *rule  `doc:"has"`
	Lacks    *rule  `doc:"lacks"`
}

// DecodeDoc reads a constant or a selector with its table.
func (w *with) DecodeDoc(n *docload.Node) error {
	if b, ok := n.Bool(); ok {
		w.constant = fmt.Sprint(b)
		return nil
	}
	if s, ok := n.Text(); ok {
		if w.constant = s; s == "" {
			return n.Errorf("an attribute without a value")
		}
		return nil
	}
	type fields with
	if err := docload.Into(n, (*fields)(w)); err != nil {
		return err
	}
	if count(w.From != nil, w.Has != nil, w.Lacks != nil) != 1 || w.From == nil && (w.Values != nil || w.Decode != "") {
		return n.Errorf("an attribute takes a constant, from, has or lacks")
	}
	if err := anyCase(n, w.AnyCase, sortedKeys(w.Values)); err != nil {
		return err
	}
	return says(n, w)
}

// anyCase checks the words that a rule reads without regard to case.
func anyCase(n *docload.Node, stated bool, words []string) error {
	if !stated {
		return nil
	}
	if !slices.ContainsFunc(words, func(w string) bool { return lower(w) != w || strings.ToUpper(w) != w }) {
		return n.Errorf("any_case without a word that has a letter")
	}
	for i, w := range words {
		if slices.ContainsFunc(words[:i], func(before string) bool { return lower(before) == lower(w) }) {
			return n.Errorf("%q is listed twice, since case does not matter", w)
		}
	}
	return nil
}

// lower changes only ASCII letters, as the languages do in their own words.
func lower(s string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// trivia is how a transparent node passes on: true gives its children, and
// none gives nothing.
type trivia string

// DecodeDoc reads true or none.
func (t *trivia) DecodeDoc(n *docload.Node) error {
	b, _ := n.Bool()
	text, _ := n.Text()
	switch {
	case b:
		*t = "children"
	case text == "none":
		*t = "none"
	default:
		return n.Errorf("expected true or none")
	}
	return nil
}

// place picks one match: 1 is the first and -1 the last. 0 keeps them all.
type place int

// DecodeDoc reads first, last or a number.
func (p *place) DecodeDoc(n *docload.Node) error {
	text, _ := n.Text()
	count, _ := n.Count()
	switch {
	case text == "first":
		*p = 1
	case text == "last":
		*p = -1
	case count > 0:
		*p = place(count)
	default:
		return n.Errorf("expected first, last or a number from 1")
	}
	return nil
}

//go:embed mappings
var mappingFiles embed.FS

// mappings loads each surface's mapping once, when it is first needed.
var mappings = func() map[string]func() (*mapping, error) {
	entries, err := mappingFiles.ReadDir("mappings")
	if err != nil {
		panic(err)
	}
	out := map[string]func() (*mapping, error){}
	for _, e := range entries {
		out[e.Name()] = sync.OnceValues(func() (*mapping, error) { return loadMapping(e.Name(), readMapping) })
	}
	return out
}()

type reader func(name string) (docload.Source, error)

func readMapping(name string) (docload.Source, error) {
	data, err := mappingFiles.ReadFile("mappings/" + name)
	return docload.Source{Name: "mappings/" + name, Data: data}, err
}

func openMapping(name string, read reader) (*mappingFile, *docload.Node, error) {
	src, err := read(name)
	if err != nil {
		return nil, nil, err
	}
	lim := docload.DefaultLimits()
	lim.MaxDepth = 64 // selectors nest
	doc, err := docload.DecodeWithLimits(src, lim)
	if err != nil {
		return nil, nil, err
	}
	f := &mappingFile{}
	if err := docload.Into(doc, f); err != nil {
		return nil, nil, err
	}
	for _, name := range sortedKeys(f.Groups) {
		if len(f.Groups[name]) == 0 {
			return nil, nil, doc.Object["groups"].Errorf("the group %s is empty", name)
		}
	}
	return f, doc, nil
}

func loadMapping(name string, read reader) (*mapping, error) {
	f, doc, err := openMapping(name, read)
	if err != nil {
		return nil, err
	}
	parser, ok := grammars[f.Grammar]
	if !ok {
		return nil, doc.Object["grammar"].Errorf("there is no grammar %q", f.Grammar)
	}
	m := &mapping{grammar: parser.open(), groups: map[string][]string{}, kinds: f.Kinds, claims: map[string]bool{}}
	own := sortedKeys(f.Shared)
	if f.Like != "" {
		base, _, err := openMapping(f.Like+".yaml", read)
		if err != nil {
			return nil, err
		}
		if base.Like != "" {
			return nil, doc.Object["like"].Errorf("%s is itself like another mapping", f.Like)
		}
		f.inherit(base, m.grammar)
	}
	if err := f.link(own); err != nil {
		return nil, err
	}
	for name, r := range f.Kinds {
		m.claims[name] = r.siblings()
	}
	m.reserved, m.separators = f.Reserved, f.Separators
	c := &checker{mapping: m, doc: doc}
	return m, c.check(f)
}

// link puts the shared selectors where rules use them. Those named in own come
// from the file itself, which must use them.
func (f *mappingFile) link(own []string) error {
	var err error
	used := map[string]bool{}
	var link func(*rule) *rule
	link = func(r *rule) *rule {
		if r.Use == "" {
			r.each(link)
			return r
		}
		alone := &rule{at: r.at, When: r.When, Use: r.Use}
		shared := f.Shared[r.Use]
		switch {
		case err != nil:
		case !reflect.DeepEqual(r, alone):
			err = r.at.Errorf("only when can stand beside use")
		case shared == nil:
			err = r.at.Errorf("there is no shared selector %q", r.Use)
		}
		used[r.Use] = true
		if err != nil || r.When == nil {
			return shared
		}
		chosen := *shared
		chosen.When = r.When
		chosen.each(link)
		return &chosen
	}
	for _, name := range sortedKeys(f.Shared) {
		f.Shared[name].each(func(r *rule) *rule {
			if r.Use != "" && err == nil {
				err = r.at.Errorf("a shared selector uses no other")
			}
			return r
		})
	}
	for _, name := range sortedKeys(f.Kinds) {
		r := link(f.Kinds[name])
		r.spread()
		f.Kinds[name] = r
	}
	for _, name := range own {
		if err == nil && !used[name] {
			err = f.Shared[name].at.Errorf("nothing uses %s", name)
		}
	}
	return err
}

// spread gives what an entry with cases ignores to each of them. A case can be
// a shared rule, so it is copied.
func (r *rule) spread() {
	if len(r.Cases) == 0 || len(r.Ignores) == 0 || r.Every != nil || r.Start != nil {
		return
	}
	for i, x := range r.Cases {
		one := *x
		one.Ignores = maps.Clone(r.Ignores)
		maps.Copy(one.Ignores, x.Ignores)
		one.spread()
		r.Cases[i] = &one
	}
	r.Ignores = nil
}

// without drops the kinds, tokens and fields that g lacks from an inherited
// rule. A selector that is left with nothing to look for finds nothing.
func (r *rule) without(g *grammar, groups map[string][]string) *rule {
	lacks := func(name string) bool { return name != "any" && groups[name] == nil && !g.has(name) }
	for _, list := range []*[]string{&r.Child, &r.Leading, &r.Following} {
		*list = slices.DeleteFunc(*list, lacks)
	}
	for _, w := range r.Set {
		if w.From != nil && !w.From.named(groups) {
			maps.DeleteFunc(w.Values, func(text, _ string) bool { return !g.tokens[text] })
		}
	}
	for _, t := range slices.Concat(r.When, r.Where) {
		t.Kind, t.Parent, t.Touches = slices.DeleteFunc(t.Kind, lacks), slices.DeleteFunc(t.Parent, lacks), slices.DeleteFunc(t.Touches, lacks)
		if t.Nearest != nil {
			t.Nearest.Of, t.Nearest.Is = slices.DeleteFunc(t.Nearest.Of, lacks), slices.DeleteFunc(t.Nearest.Is, lacks)
		}
	}
	for name, list := range r.Given {
		r.Given[name] = slices.DeleteFunc(list, lacks)
	}
	maps.DeleteFunc(r.Ignores, func(name, _ string) bool { return lacks(name) && !g.fields[name] })
	if r.Before != "" && lacks(r.Before) {
		r.Before = ""
	}
	if r.Field != "" && !g.fields[r.Field] || r.Split != "" && lacks(r.Split) || r.After != "" && lacks(r.After) {
		r.Field, r.Split, r.After, r.Holes = "", "", "", false
		r.Child = []string{}
	}
	r.each(func(x *rule) *rule { return x.without(g, groups) })
	return r
}

// inherit adds what base states and f does not. What g lacks is left out.
func (f *mappingFile) inherit(base *mappingFile, g *grammar) {
	if f.Groups == nil {
		f.Groups = map[string][]string{}
	}
	for name, kinds := range base.Groups {
		if f.Groups[name] == nil {
			f.Groups[name] = slices.DeleteFunc(slices.Clone(kinds), func(k string) bool { return base.Groups[k] == nil && !g.has(k) })
		}
	}
	for name, r := range base.Kinds {
		if f.Kinds[name] == nil && g.has(name) {
			f.Kinds[name] = r.without(g, f.Groups)
		}
	}
	if f.Shared == nil {
		f.Shared = map[string]*rule{}
	}
	for name, r := range base.Shared {
		if f.Shared[name] == nil {
			f.Shared[name] = r.without(g, f.Groups)
		}
	}
	for _, w := range base.Separators {
		if g.tokens[w] && !slices.Contains(f.Separators, w) {
			f.Separators = append(f.Separators, w)
		}
	}
	f.Reserved = append(f.Reserved, base.Reserved...)
}

func sortedKeys[K ~string, V any](m map[K]V) []K { return slices.Sorted(maps.Keys(m)) }

// HasKind reports whether the syntax mapping for surface can emit nodes of kind k.
func HasKind(surface string, k Kind) bool {
	return matchMappingRule(surface, func(r *rule) bool {
		return r.Is == k || r.As == k
	})
}

// HasAttrValue reports whether the syntax mapping for surface can set attr to val.
func HasAttrValue(surface, attr, val string) bool {
	return matchMappingRule(surface, func(r *rule) bool {
		w := r.Set[attr]
		if w == nil {
			return false
		}
		if w.constant == val {
			return true
		}
		for _, v := range w.Values {
			if v == val {
				return true
			}
		}
		return false
	})
}

func matchMappingRule(surface string, pred func(*rule) bool) bool {
	load, ok := mappings[surface+".yaml"]
	if !ok {
		return false
	}
	m, err := load()
	if err != nil || m == nil {
		return false
	}
	seen := map[*rule]bool{}
	var walk func(*rule) bool
	walk = func(r *rule) bool {
		if r == nil || seen[r] {
			return false
		}
		seen[r] = true
		if pred(r) {
			return true
		}
		for _, c := range r.Cases {
			if walk(c) {
				return true
			}
		}
		for _, p := range r.Parts {
			if walk(p) {
				return true
			}
		}
		for _, sub := range []*rule{r.Every, r.Fold, r.Start, r.Nested} {
			if walk(sub) {
				return true
			}
		}
		for _, list := range [][]*rule{r.In, r.Any, r.All} {
			for _, sub := range list {
				if walk(sub) {
					return true
				}
			}
		}
		return false
	}
	for _, r := range m.kinds {
		if walk(r) {
			return true
		}
	}
	return false
}
