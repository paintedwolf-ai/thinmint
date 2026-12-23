package syntax

import (
	"slices"
	"testing"
)

// teller finds which tokens of each kind the rules of a mapping account for.
// A rule can look into a node from the entry of another kind.
type teller struct {
	m     *mapping
	types map[string]nodeType
	known map[string]accounted
	whole map[string]bool // kinds whose text is read, or that a rule ignores whole
	item  []string        // the kinds that every is looking at
	went  map[string]bool // the kinds that the entry being read looks into

	looked  map[string]map[string]bool // the children that a rule names, by kind
	decoded map[string]map[string]bool // the kinds that a codec reads, by codec
}

func newTeller(m *mapping, types map[string]nodeType) *teller {
	return &teller{m: m, types: types, known: map[string]accounted{}, whole: map[string]bool{}, went: map[string]bool{}, looked: map[string]map[string]bool{}, decoded: map[string]map[string]bool{}}
}

func note(in map[string]map[string]bool, key string, names ...string) {
	if in[key] == nil {
		in[key] = map[string]bool{}
	}
	for _, n := range names {
		in[key][n] = true
	}
}

func (a *teller) of(kind string) accounted {
	if _, ok := a.known[kind]; !ok {
		a.known[kind] = accounted{map[string]bool{}, map[string]bool{}, map[string]bool{}}
	}
	return a.known[kind]
}

func (a *teller) expand(names []string) []string {
	var out []string
	for _, k := range names {
		if g := a.m.groups[k]; g != nil {
			out = append(out, g...)
		} else {
			out = append(out, k)
		}
	}
	return out
}

// find accounts for what r names among the children of the kinds at, and
// returns the kinds that it finds.
func (a *teller) find(r *rule, at []string) []string {
	var out []string
	switch {
	case r.In != nil:
		out = at
		for i, step := range r.In {
			if i > 0 {
				for _, k := range out {
					a.went[k] = true
				}
			}
			out = a.find(step, out)
		}
	case r.Self:
		out = at
	case r.Item:
		out = a.item
	case r.Field != "":
		for _, k := range at {
			a.of(k).fields[r.Field] = true
			out = append(out, kindsOf(a.types, a.types[k].Fields[r.Field].Types)...)
			note(a.looked, k, r.Field)
		}
	case r.Nested != nil:
		out = a.find(r.Nested, at)
		a.find(r.Nested, out)
	default:
		out = a.expand(slices.Concat(r.Child, r.Leading, r.Following))
		for _, k := range at {
			note(a.looked, k, out...)
		}
		for _, x := range slices.Concat(r.Any, r.All) {
			out = append(out, a.find(x, at)...)
		}
	}
	tokens := out
	for _, name := range []string{r.After, r.Before, r.Split} {
		tokens = append(slices.Clip(tokens), a.expand([]string{name})...)
	}
	if r.Split != "" {
		out = slices.Concat(out, at) // a group is read like the node it is in
	}
	for _, name := range tokens {
		if text, ok := tokenText(name); ok {
			for _, k := range at {
				a.of(k).read[text] = true
			}
		}
	}
	a.tests(r.Where, out)
	return out
}

func (a *teller) tests(tests []*test, at []string) {
	for _, t := range tests {
		found := at
		if t.Of != nil {
			found = a.find(t.Of, at)
		}
		for _, x := range []*rule{t.Has, t.Lacks} {
			if x != nil {
				a.find(x, found)
			}
		}
		if t.Word != nil {
			a.text(found)
		}
	}
}

func (a *teller) text(kinds []string) {
	for _, k := range kinds {
		a.whole[k] = true
	}
}

// splits reports whether r finds groups.
func splits(r *rule) bool { return r.Split != "" || len(r.In) > 0 && splits(r.In[len(r.In)-1]) }

// read accounts for what a rule reads that makes nodes of the kinds at.
func (a *teller) read(r *rule, at []string) {
	a.tests(r.When, at)
	outer := a.item
	defer func() { a.item = outer }()
	switch {
	case r.Every != nil:
		a.item = a.find(r.Every, at)
	case r.Fold != nil:
		a.item = a.find(r.Fold, at)
	case r.finds() > 0 && r.Any == nil && r.All == nil:
		if found := a.find(r, at); r.Decode != "" {
			a.text(found)
			note(a.decoded, r.Decode, found...)
		}
	case r.Decode != "":
		a.text(at)
		note(a.decoded, r.Decode, at...)
	}
	from := at
	if r.Every != nil && splits(r.Every) {
		from = a.item
	}
	if r.Start != nil {
		a.read(r.Start, at)
	}
	for _, x := range slices.Concat(r.Cases, r.Any, r.All) {
		a.read(x, from)
	}
	for _, x := range r.Parts {
		a.read(x, from)
	}
	for _, w := range r.Set {
		if w.From != nil {
			a.text(a.find(w.From, from))
		}
		for _, x := range []*rule{w.Has, w.Lacks} {
			if x != nil {
				a.find(x, from)
			}
		}
	}
}

// ignores accounts for what the entry of kind ignores, which holds for the
// nodes that it looks into as well.
func (a *teller) ignores(r *rule, kind string) {
	a.went[kind] = true
	for _, name := range a.expand(sortedKeys(a.m.ignoredBy(r))) {
		if text, ok := tokenText(name); ok {
			for k := range a.went {
				a.of(k).ignored[text] = true
			}
		} else if e := a.m.kinds[name]; e != nil && e.Transparent == "none" {
			a.whole[name] = true
		}
	}
}

func (m *mapping) ignoredBy(r *rule) map[string]bool {
	return (&converter{mapping: m}).ignored(r)
}

// unaccounted lists the tokens that tell two nodes of a kind apart and that no
// rule reads or ignores, as "kind token".
func unaccounted(m *mapping, types map[string]nodeType, g *gFile) []string {
	a := newTeller(m, types)
	for _, kind := range sortedKeys(m.kinds) {
		r := m.kinds[kind]
		a.went = map[string]bool{}
		if n := len(r.Cases); r.Opaque != "" || n > 0 && r.Cases[n-1].Opaque != "" {
			a.whole[kind] = true
		}
		if _, all := r.Ignores["any"]; all {
			a.whole[kind] = true
		}
		a.read(r, []string{kind})
		a.ignores(r, kind)
	}
	bodies := g.bodies()
	var out []string
	for _, kind := range sortedKeys(m.kinds) {
		if a.whole[kind] {
			continue
		}
		known := a.of(kind)
		for name := range m.kinds {
			if text, ok := tokenText(name); ok {
				known.read[text] = true // it has an entry of its own
			}
		}
		for _, text := range m.separators {
			known.ignored[text] = true
		}
		left, ok := g.untold(kind, bodies[kind], known)
		if !ok {
			out = append(out, kind+" cannot be decided")
		}
		for _, t := range left {
			out = append(out, kind+" '"+t+"'")
		}
	}
	return out
}

func TestMappingsReadWhatTellsNodesApart(t *testing.T) {
	t.Parallel()
	for name, load := range mappings {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, err := load()
			if err != nil {
				t.Fatal(err)
			}
			f, _, err := openMapping(name, readMapping)
			if err != nil {
				t.Fatal(err)
			}
			g := &gFile{}
			publishedFile(t, f.Grammar, "grammar.json", g)
			for _, x := range unaccounted(m, nodeTypes(t, f.Grammar), g) {
				t.Errorf("nothing reads %s", x)
			}
		})
	}
}
