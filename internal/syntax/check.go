package syntax

import (
	"regexp"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// checker compares a mapping with its grammar and with the node set.
type checker struct {
	*mapping
	doc  *docload.Node
	used map[string]bool // the unnamed tokens that some rule names
	each int             // how many rules with every are around this one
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
		c.use(name)
		if err := c.entry(r); err != nil {
			return err
		}
	}
	for _, w := range f.Keywords {
		if !c.grammar.tokens[w] {
			return c.doc.Object["keywords"].Errorf("the grammar has no token %q", w)
		}
		c.used[w] = true
	}
	for _, k := range sortedKeys(c.grammar.kinds) {
		if c.kinds[k] == nil {
			return c.doc.Errorf("the kind %s has no entry", k)
		}
	}
	for _, t := range sortedKeys(c.grammar.tokens) {
		if word.MatchString(t) && !c.used[t] {
			return c.doc.Errorf("the token '%s' has no entry, no rule names it and it is not in keywords", t)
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
			c.use(k)
			out = append(out, k)
		}
	}
	return out, nil
}

func (c *checker) use(name string) {
	if t, ok := tokenText(name); ok {
		c.used[t] = true
	}
}

// names checks grammar kinds, groups and tokens.
func (c *checker) names(r *rule, names ...string) error {
	for _, k := range names {
		if k != "" && c.groups[k] == nil && !c.grammar.has(k) {
			return r.at.Errorf("the grammar has no kind %s", k)
		}
		c.use(k)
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

// entry checks a rule that makes nodes from a grammar node.
func (c *checker) entry(r *rule) error {
	if err := c.ignores(r); err != nil {
		return err
	}
	cases := r.Cases != nil && r.Every == nil
	selects := r.finds() > 0 || r.makes()
	if count(r.Transparent != "", r.Opaque != "", r.Escape != "", cases, selects) != 1 {
		return r.at.Errorf("an entry takes one of is, a selector, transparent, opaque, cases and escape")
	}
	for _, name := range sortedKeys(r.Given) {
		if err := c.names(r, r.Given[name]...); err != nil {
			return err
		}
	}
	switch {
	case r.Escape != "" && escapeNamed(r.Escape) == nil:
		return r.at.Errorf("there is no escape %q", r.Escape)
	case r.Given != nil && r.Escape == "":
		return r.at.Errorf("only an escape is given kinds")
	case r.Escape != "" && r.When == nil:
		return r.at.Errorf("an escape is a case, and the last case says how the node reads without it")
	case r.Jumps && r.Opaque == "":
		return r.at.Errorf("only an opaque entry jumps")
	case cases:
		return c.cases(r, c.entry)
	case selects:
		return c.selector(r, false)
	}
	return nil
}

func (c *checker) ignores(r *rule) error {
	for _, name := range sortedKeys(r.Ignores) {
		if r.Ignores[name] == "" {
			return r.at.Errorf("ignoring %s needs a reason", name)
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

func (r *rule) makes() bool { return r.Is != "" || r.Every != nil || r.Decode != "" }

// finds counts the ways r says what to find.
func (r *rule) finds() int {
	return count(r.Field != "", r.Child != nil, r.Leading != nil, r.Following != nil, r.Self, r.Item, r.In != nil, r.Any != nil, r.All != nil, r.Split != "")
}

// selector checks a rule that finds or makes something. With found, only the
// match matters, so the rule cannot make a node.
func (c *checker) selector(r *rule, found bool) error {
	node := r.Is != "" || r.Every != nil
	n := r.finds() + count(node)
	switch {
	case n > 1 || n == 0 && r.Decode == "":
		return r.at.Errorf("a selector takes one of field, child, leading, following, self, item, in, any, all, split, is and every")
	case found && (r.makes() || r.Set != nil || r.As != ""):
		return r.at.Errorf("a node made here would be lost")
	case !found && r.Self && r.Decode == "":
		return r.at.Errorf("self would convert the node inside itself")
	case r.Item && c.each == 0:
		return r.at.Errorf("item needs an every around it")
	case r.Holes && r.Split == "":
		return r.at.Errorf("only split has holes")
	case r.Decode != "" && r.Is != "" && r.Is != Literal:
		return r.at.Errorf("decode makes a literal")
	case !found && r.Split != "":
		return r.at.Errorf("split finds groups, which only every can read")
	case r.Field != "" && !c.grammar.fields[r.Field]:
		return r.at.Errorf("the grammar has no field %q", r.Field)
	case r.Decode != "" && codecs[r.Decode].read == nil:
		return r.at.Errorf("there is no codec %q", r.Decode)
	case r.As != "" && wrappers[r.As] == "":
		return r.at.Errorf("nothing can be wrapped as %s", r.As)
	case !node && r.Parts != nil:
		return r.at.Errorf("parts belong to is")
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
	for _, x := range r.In {
		if err := c.selector(x, true); err != nil {
			return err
		}
	}
	for _, x := range slices.Concat(r.Any, r.All) {
		if err := c.selector(x, found); err != nil {
			return err
		}
	}
	if !node {
		return c.attributes(r, nil)
	}
	if r.Every != nil {
		if err := c.selector(r.Every, true); err != nil {
			return err
		}
		c.each++
		defer func() { c.each-- }()
		if r.Cases != nil {
			return c.cases(r, func(x *rule) error { return c.selector(x, false) })
		}
	}
	return c.node(r)
}

// node checks a rule that makes a common node against the node set.
func (c *checker) node(r *rule) error {
	s, ok := shapes[r.Is]
	if !ok {
		return r.at.Errorf("there is no kind %q", r.Is)
	}
	if r.Fold != nil {
		if r.Is != Member || r.Parts != nil {
			return r.at.Errorf("fold makes members and takes no parts")
		}
		return c.selector(r.Fold, true)
	}
	for _, name := range sortedKeys(r.Parts) {
		if _, ok := s.part(name); !ok || name == PartUnread {
			return r.Parts[name].at.Errorf("%s has no part %q", r.Is, name)
		}
		if err := c.selector(r.Parts[name], false); err != nil {
			return err
		}
	}
	for _, p := range s.parts {
		if p.required && r.Parts[p.name] == nil {
			return r.at.Errorf("%s needs %s", r.Is, p.name)
		}
	}
	return c.attributes(r, &s)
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
			c.used[t] = true
			given = append(given, w.Values[t])
		}
		for _, v := range given {
			if v != "" && (flag && v != "true" && v != "false" || s != nil && !flag && !s.accepts(Attr(name), v)) {
				return r.at.Errorf("%s does not take %s %q", r.Is, name, v)
			}
		}
		from := w.From
		switch {
		case w.Has != nil && !flag:
			return r.at.Errorf("%s is not true or false, so it cannot come from has", name)
		case w.Has != nil:
			from = w.Has
		case from == nil:
			continue
		case w.Values == nil && (flag || values != nil):
			return r.at.Errorf("%s has a closed set of values, so it needs a table", name)
		case w.Decode != "" && codecs[w.Decode].read == nil:
			return r.at.Errorf("there is no codec %q", w.Decode)
		}
		if err := c.selector(from, true); err != nil {
			return err
		}
	}
	return nil
}

func (c *checker) tests(r *rule, tests []*test) error {
	for _, t := range tests {
		for _, w := range t.Word {
			if !slices.Contains(c.reserved, w) {
				return r.at.Errorf("%q is not in reserved", w)
			}
		}
		names := slices.Concat(t.Kind, t.Parent)
		if t.Nearest != nil {
			names = slices.Concat(names, t.Nearest.Of, t.Nearest.Is)
		}
		if err := c.names(r, names...); err != nil {
			return err
		}
		for _, x := range []*rule{t.Of, t.Has, t.Lacks} {
			if x != nil {
				if err := c.selector(x, true); err != nil {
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
