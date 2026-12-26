package syntax

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// checker compares a mapping with its grammar and with the node set.
type checker struct {
	*mapping
	doc  *docload.Node
	each []*rule // the rules with every around this one, from the outside in
	fold bool    // a fold with a start is around this one
}

var word = regexp.MustCompile(`^[A-Za-z_]+$`)

func (c *checker) check(f *mappingFile) error {
	for _, name := range sortedKeys(f.Groups) {
		kinds, err := c.expand(f.Groups, name, nil)
		if err != nil {
			return err
		}
		c.groups[name] = kinds
	}
	for _, name := range sortedKeys(c.kinds) {
		r := c.kinds[name]
		if !c.grammar.has(name) {
			return r.at.Errorf("the grammar has no kind %s", name)
		}
		if err := c.entry(r, false); err != nil {
			return err
		}
	}
	if err := c.named(namedInCode[f.Grammar]); err != nil {
		return err
	}
	for _, w := range f.Separators {
		if !c.grammar.tokens[w] {
			return c.doc.Object["separators"].Errorf("the grammar has no token %q", w)
		}
		if word.MatchString(w) {
			return c.doc.Object["separators"].Errorf("%s is a word, which its kind reads or ignores", w)
		}
	}
	for _, k := range sortedKeys(c.grammar.kinds) {
		if c.kinds[k] == nil {
			return c.doc.Errorf("the kind %s has no entry", k)
		}
	}
	return nil
}

func (c *checker) expand(groups map[string][]string, name string, path []string) ([]string, error) {
	at := c.doc
	if g := c.doc.Object["groups"]; g != nil {
		at = g
	}
	if slices.Contains(path, name) {
		return nil, at.Errorf("the group %s lists itself", name)
	}
	var out []string
	for i, k := range groups[name] {
		switch {
		case slices.Contains(groups[name][:i], k):
			return nil, at.Errorf("the group %s lists %s twice", name, k)
		case groups[k] != nil:
			sub, err := c.expand(groups, k, append(path, name))
			if err != nil {
				return nil, err
			}
			out = append(out, sub...)
		case !c.grammar.has(k):
			return nil, at.Errorf("the group %s lists %s, which the grammar lacks", name, k)
		default:
			out = append(out, k)
		}
	}
	return out, nil
}

// names checks grammar kinds, groups and tokens.
func (c *checker) names(r *rule, names ...string) error {
	for _, k := range names {
		if k != "" && k != "ERROR" && c.groups[k] == nil && !c.grammar.has(k) {
			return r.at.Errorf("the grammar has no kind %s", k)
		}
	}
	return nil
}

func count(set ...bool) int {
	n := 0
	for _, b := range set {
		if b {
			n++
		}
	}
	return n
}

// only rejects a key of r that has no meaning beside form.
func (r *rule) only(form string, allowed ...string) error {
	for _, key := range keys(r) {
		if key != form && !slices.Contains(allowed, key) {
			return r.at.Errorf("%s has no meaning beside %s", key, form)
		}
	}
	return nil
}

// condition is when for a rule that is a case, which alone has one.
func condition(isCase bool) string {
	if isCase {
		return "when"
	}
	return ""
}

// entry checks a rule that makes nodes from a grammar node.
func (c *checker) entry(r *rule, isCase bool) error {
	if err := c.ignores(r); err != nil {
		return err
	}
	cases := r.Cases != nil && r.Every == nil && r.Start == nil
	selects := r.finds() > 0 || r.makes()
	if count(r.Transparent != "", r.Opaque != "", r.Escape != "", r.Group != nil, cases, selects) != 1 {
		return r.at.Errorf("an entry takes one of is, a selector, transparent, opaque, cases, group and escape")
	}
	when := condition(isCase)
	switch {
	case selects:
		return c.selector(r, use{isCase: isCase})
	case cases:
		if err := r.only("cases", when); err != nil {
			return err
		}
		return c.cases(r, func(x *rule) error { return c.entry(x, true) })
	case r.Opaque != "":
		return r.only("opaque", when, "jumps", "ignores")
	case r.Transparent == "none":
		return r.only("transparent: none", when, "transparent", "ignores")
	case r.Transparent != "":
		return r.only("transparent", when, "ignores")
	case !isCase || r.When == nil:
		return r.at.Errorf("group and escape require a case with a condition and a final ordinary case")
	case r.Group != nil:
		return c.group(r)
	case escapeNamed(r.Escape) == nil:
		return r.at.Errorf("there is no escape %q", r.Escape)
	}
	return r.only("escape", when, "ignores")
}

var groupKey = regexp.MustCompile(`^(kinds|prefix|right|rank_[1-9][0-9]*)$`)

func (c *checker) group(r *rule) error {
	if len(r.Group["kinds"]) == 0 {
		return r.at.Errorf("group needs the kinds of the expression")
	}
	ranks := 0
	for _, name := range sortedKeys(r.Group) {
		if !groupKey.MatchString(name) {
			return r.at.Errorf("group has no use for %s", name)
		}
		if strings.HasPrefix(name, "rank_") {
			ranks++
		}
		if err := c.names(r, r.Group[name]...); err != nil {
			return err
		}
	}
	for i := 1; i <= ranks; i++ {
		if r.Group["rank_"+strconv.Itoa(i)] == nil {
			return r.at.Errorf("group is missing rank_%d", i)
		}
	}
	return r.only("group", "when", "ignores")
}

func (c *checker) ignores(r *rule) error {
	for _, name := range sortedKeys(r.Ignores) {
		if r.Ignores[name] == "" {
			return r.at.Errorf("ignoring %s needs a reason", name)
		}
		if name == "any" && r.Transparent == "none" {
			continue
		}
		if !c.grammar.fields[name] {
			if err := c.names(r, name); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *checker) cases(r *rule, each func(*rule) error) error {
	for i, x := range r.Cases {
		if last := i == len(r.Cases)-1; last != (x.When == nil) {
			return x.at.Errorf("every case but the last needs when")
		}
		if err := c.tests(x, x.When); err != nil {
			return err
		}
		if err := each(x); err != nil {
			return err
		}
	}
	return nil
}

func (r *rule) makes() bool { return r.Is != "" || r.Every != nil || r.Decode != "" || r.Start != nil }

// finds counts the ways r says what to find.
func (r *rule) finds() int {
	return count(r.Field != "", r.Child != nil, r.Leading != nil, r.Following != nil, r.Self, r.Item, r.In != nil, r.Any != nil, r.All != nil, r.Split != "", r.Nested != nil, r.SoFar)
}

// use says where a selector stands.
type use struct {
	found  bool // only the match matters, so the rule cannot make a node
	isCase bool
	asks   bool // for an attribute or a test, which account for no child
}

// narrows is what the keys that choose among matches do beside each way to
// find something.
func (r *rule) narrows() (form string, keys []string) {
	switch {
	case r.Item:
		return "item", []string{"where"}
	case r.SoFar:
		return "so_far", nil
	case r.Self:
		return "self", []string{"after", "before", "where"} // they limit its children
	case r.Leading != nil:
		return "leading", []string{"at", "where"}
	case r.Following != nil:
		return "following", []string{"at", "where"}
	case r.Split != "":
		return "split", []string{"after", "before", "at", "where", "holes"}
	case r.Field != "":
		form = "field"
	case r.Child != nil:
		form = "child"
	case r.In != nil:
		form = "in"
	case r.Any != nil:
		form = "any"
	case r.All != nil:
		form = "all"
	case r.Nested != nil:
		form = "nested"
	}
	return form, []string{"after", "before", "at", "where"}
}

// form returns what r is and the keys that have a meaning beside it.
func (r *rule) form(u use) (string, []string) {
	form, keys := r.narrows()
	switch {
	case r.Every != nil && r.Cases != nil:
		form, keys = "every with cases", []string{"every", "cases", "set", "as"}
	case r.Every != nil:
		form, keys = "every", []string{"is", "parts", "set", "as"}
	case r.Fold != nil:
		form, keys = "fold", []string{"is", "as"}
	case r.Decode != "" && r.finds() == 0:
		form, keys = "decode", []string{"is", "set", "as"}
	case r.Is != "":
		form, keys = "is", []string{"parts", "set", "as"}
	case !u.found && r.Decode == "" && (r.Any != nil || r.All != nil):
		keys = []string{"set", "as"} // each of them makes nodes of its own
	default:
		keys = append(keys, "decode", "set", "as")
	}
	if u.found {
		keys = slices.DeleteFunc(keys, func(k string) bool { return k == "decode" || k == "set" || k == "as" })
	}
	if !u.asks {
		keys = append(keys, "ignores")
	}
	return form, append(keys, form, condition(u.isCase))
}

// still reports whether r can find the node that it looks in.
func (c *checker) still(r *rule) bool {
	switch {
	case r.Self:
		return true
	case r.Item:
		return len(c.each) > 0 && (&checker{each: c.each[:len(c.each)-1]}).still(c.each[len(c.each)-1].Every)
	case r.In != nil:
		return !slices.ContainsFunc(r.In, func(x *rule) bool { return !c.still(x) })
	}
	return slices.ContainsFunc(slices.Concat(r.Any, r.All), c.still)
}

func (c *checker) unknownKind(x codec) string {
	for _, k := range strings.Fields(x.knows) {
		if k != holes && !c.grammar.has(k) {
			return k
		}
	}
	return ""
}

// selector checks a rule that finds or makes something.
func (c *checker) selector(r *rule, u use) error {
	if r.Start != nil {
		return c.folding(r, u)
	}
	node := r.Is != "" || r.Every != nil
	n := r.finds() + count(node)
	switch {
	case n > 1 || n == 0 && r.Decode == "":
		return r.at.Errorf("a selector takes one of field, child, leading, following, self, item, in, any, all, split, is and every")
	case u.found && (r.makes() || r.Set != nil || r.As != ""):
		return r.at.Errorf("a node made here would be lost")
	case r.SoFar && !c.fold:
		return r.at.Errorf("so_far needs a fold with a start around it")
	case r.Item && len(c.each) == 0:
		return r.at.Errorf("item needs an every around it")
	case !u.found && r.finds() > 0 && r.Decode == "" && c.still(r):
		return r.at.Errorf("this would convert the node inside itself")
	case r.Decode != "" && r.Is != "" && r.Is != Literal:
		return r.at.Errorf("decode makes a literal")
	case !u.found && r.Split != "":
		return r.at.Errorf("split finds groups, which only every can read")
	case r.Field != "" && !c.grammar.fields[r.Field]:
		return r.at.Errorf("the grammar has no field %q", r.Field)
	case r.Decode != "" && codecs[r.Decode].read == nil:
		return r.at.Errorf("there is no codec %q", r.Decode)
	case c.unknownKind(codecs[r.Decode]) != "":
		return r.at.Errorf("the codec %s knows the kind %s, which the grammar lacks", r.Decode, c.unknownKind(codecs[r.Decode]))
	case r.As != "" && wrappers[r.As] == "":
		return r.at.Errorf("nothing can be wrapped as %s", r.As)
	}
	form, allowed := r.form(u)
	if err := r.only(form, allowed...); err != nil {
		return err
	}
	if err := c.ignores(r); err != nil {
		return err
	}
	names := slices.Concat(r.Child, r.Leading, []string{r.Split, r.After, r.Before})
	if !slices.Equal(r.Following, []string{"any"}) {
		names = append(names, r.Following...)
	}
	if err := c.names(r, names...); err != nil {
		return err
	}
	if err := c.tests(r, r.Where); err != nil {
		return err
	}
	if r.Nested != nil {
		if err := c.selector(r.Nested, use{found: true, asks: u.asks}); err != nil {
			return err
		}
	}
	for _, x := range r.In {
		if err := c.selector(x, use{found: true, asks: u.asks}); err != nil {
			return err
		}
	}
	for _, x := range slices.Concat(r.Any, r.All) {
		if err := c.selector(x, use{found: u.found || r.Decode != "", asks: u.asks}); err != nil {
			return err
		}
	}
	if r.Every == nil {
		if !node {
			return c.attributes(r, nil)
		}
		return c.node(r)
	}
	if err := c.selector(r.Every, use{found: true}); err != nil {
		return err
	}
	c.each = append(c.each, r)
	defer func() { c.each = c.each[:len(c.each)-1] }()
	if r.Cases == nil {
		return c.node(r)
	}
	if err := c.cases(r, func(x *rule) error { return c.selector(x, use{isCase: true}) }); err != nil {
		return err
	}
	return c.attributes(r, nil)
}

// folding checks a fold that begins with something. Its cases see the node they
// are for as item and what was made before it as so_far.
func (c *checker) folding(r *rule, u use) error {
	if r.Fold == nil || r.Cases == nil || u.found {
		return r.at.Errorf("start needs fold and cases, and makes nodes")
	}
	if err := r.only("start", "fold", "cases", "ignores", condition(u.isCase)); err != nil {
		return err
	}
	if err := c.ignores(r); err != nil {
		return err
	}
	if err := c.selector(r.Fold, use{found: true}); err != nil {
		return err
	}
	if err := c.selector(r.Start, use{}); err != nil {
		return err
	}
	outer := c.fold
	c.each, c.fold = append(c.each, &rule{Every: r.Fold}), true
	defer func() { c.each, c.fold = c.each[:len(c.each)-1], outer }()
	return c.cases(r, func(x *rule) error { return c.selector(x, use{isCase: true}) })
}

// node checks a rule that makes a common node against the node set.
func (c *checker) node(r *rule) error {
	s, ok := shapes[r.Is]
	if !ok {
		return r.at.Errorf("there is no kind %q", r.Is)
	}
	if r.Fold != nil {
		if r.Is != Member {
			return r.at.Errorf("fold makes members")
		}
		return c.selector(r.Fold, use{found: true})
	}
	for _, name := range sortedKeys(r.Parts) {
		if _, ok := s.part(name); !ok || name == PartUnread {
			return r.Parts[name].at.Errorf("%s has no part %q", r.Is, name)
		}
		if err := c.selector(r.Parts[name], use{}); err != nil {
			return err
		}
	}
	if w := r.Set[string(AttrReason)]; r.Is == Opaque && (w == nil || w.constant == "") {
		return r.at.Errorf("an opaque node needs a reason")
	}
	for _, p := range s.parts {
		if p.required && r.Parts[p.name] == nil {
			return r.at.Errorf("%s needs %s", r.Is, p.name)
		}
	}
	return c.attributes(r, &s)
}

// fixed reports whether r, which finds only tokens, can find this one. For a
// field it is enough that the grammar has the token.
func (c *checker) fixed(r *rule, text string) bool {
	switch {
	case r.In != nil:
		return c.fixed(r.In[len(r.In)-1], text)
	case r.Child != nil:
		return slices.ContainsFunc(r.Child, func(k string) bool { return k == "'"+text+"'" || slices.Contains(c.groups[k], "'"+text+"'") })
	case r.Any != nil || r.All != nil:
		return slices.ContainsFunc(slices.Concat(r.Any, r.All), func(x *rule) bool { return c.fixed(x, text) })
	}
	return c.grammar.tokens[text]
}

// attributes checks what r sets. Without a shape the kind is only known when a
// file is converted, so the name must belong to some kind.
func (c *checker) attributes(r *rule, s *shape) error {
	for _, name := range sortedKeys(r.Set) {
		w := r.Set[name]
		flag := slices.Contains(attrNames, name) && slices.ContainsFunc(sortedKeys(shapes), func(k Kind) bool { return slices.Contains(shapes[k].flags, Flag(name)) })
		var values []string
		if s != nil {
			flag = slices.Contains(s.flags, Flag(name))
			known := false
			if values, known = s.attrs[Attr(name)]; !known && !flag {
				return r.at.Errorf("%s has no attribute %q", r.Is, name)
			}
		} else if !slices.Contains(attrNames, name) {
			return r.at.Errorf("no kind has the attribute %q", name)
		}
		given := []string{w.constant}
		for _, t := range sortedKeys(w.Values) {
			if from := w.From; from != nil && !from.named(c.groups) && !c.fixed(from, t) && !slices.Contains(c.reserved, t) {
				return r.at.Errorf("%s has a value for %q, which its selector does not find", name, t)
			}
			given = append(given, w.Values[t])
		}
		for _, v := range given {
			if v != "" && (flag && v != "true" && v != "false" || s != nil && !flag && !s.accepts(Attr(name), v)) {
				return r.at.Errorf("%s does not take %s %q", r.Is, name, v)
			}
		}
		from := w.From
		switch {
		case from == nil && w.constant == "" && !flag:
			return r.at.Errorf("%s is not true or false, so it cannot come from has or lacks", name)
		case w.Has != nil:
			from = w.Has
		case w.Lacks != nil:
			from = w.Lacks
		case from == nil:
			continue
		case w.Values == nil && (flag || values != nil):
			return r.at.Errorf("%s has a closed set of values, so it needs a table", name)
		case w.Decode != "" && codecs[w.Decode].read == nil:
			return r.at.Errorf("there is no codec %q", w.Decode)
		}
		if err := c.selector(from, use{found: true, asks: true}); err != nil {
			return err
		}
	}
	return nil
}

func (c *checker) tests(r *rule, tests []*test) error {
	for _, t := range tests {
		if t.Count != nil && t.Of == nil {
			return r.at.Errorf("count needs of, since the node itself is always one")
		}
		for _, w := range t.Word {
			if !slices.Contains(c.reserved, w) {
				return r.at.Errorf("%q is not in reserved", w)
			}
		}
		names := slices.Concat(t.Kind, t.Parent, t.Touches)
		if t.Nearest != nil {
			names = slices.Concat(names, t.Nearest.Of, t.Nearest.Is)
		}
		if err := c.names(r, names...); err != nil {
			return err
		}
		for _, x := range []*rule{t.Of, t.Has, t.Lacks} {
			if x != nil {
				if err := c.selector(x, use{found: true, asks: true}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// tokenText returns the text of an unnamed token, whose name is written 'x'.
func tokenText(name string) (string, bool) {
	t, ok := strings.CutPrefix(name, "'")
	return strings.TrimSuffix(t, "'"), ok
}
