package query

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
)

const SchemaVersion = "thinmint.rules/v1"
const OperatorVersion = "thinmint.ops/v1"
const VocabularyVersion = "thinmint.vocab/v1"
const PackSchemaVersion = "thinmint.pack/v1"

var validAboutScopes = []string{"check", "result", "effect", "expected_failure", "declaration", "family", "change"}

var (
	ruleID    = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_-]*$")
	variable  = regexp.MustCompile("^[a-z][a-z0-9_]*$")
	qualified = regexp.MustCompile("^[a-z][a-z0-9_]*[.][a-z][a-z0-9_]*$")
)

func (s *syntax) keys(allowed string) {
	if s.object == nil {
		s.fail("expected mapping")
	}
	for _, k := range slices.Sorted(maps.Keys(s.object)) {
		if !slices.Contains(strings.Fields(allowed), k) {
			s.object[k].fail("unknown field %q", k)
		}
	}
}
func (s *syntax) get(key string) *syntax {
	v := s.object[key]
	if v == nil {
		s.fail("missing %s", key)
	}
	return v
}
func (s *syntax) str() string {
	v, ok := s.scalar.(string)
	if !ok || strings.TrimSpace(v) == "" {
		s.fail("expected nonempty string")
	}
	return v
}
func (s *syntax) single() (string, *syntax) {
	if len(s.object) != 1 {
		s.fail("expected single field")
	}
	for k, v := range s.object {
		return k, v
	}
	panic("unreachable")
}
func (s *syntax) items() []*syntax {
	if len(s.list) == 0 {
		s.fail("expected nonempty sequence")
	}
	return s.list
}

type compiler struct {
	reg        Registry
	plan       *Plan
	faults     []issue
	signatures map[string][]string
	defs       map[string]*syntax
}

func (c *compiler) attempt(path string, fn func()) {
	if len(c.faults) >= 50 {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			i, ok := r.(issue)
			if !ok {
				panic(r)
			}
			i.msg = path + ": " + i.msg
			c.faults = append(c.faults, i)
		}
	}()
	fn()
}

func Compile(src []Source, reg Registry) (*Plan, error) {
	if len(src) == 0 || len(src) > maxModules {
		return nil, errors.New("expected 1 to 128 modules")
	}
	p := &Plan{SourceDigests: map[string]string{}, rules: map[string]*expression{}, predicates: map[string]*expression{}, raw: map[string]any{}}
	c := compiler{reg: reg, plan: p, signatures: map[string][]string{}, defs: map[string]*syntax{}}
	total := 0
	src = slices.Clone(src)
	sort.Slice(src, func(i, j int) bool { return src[i].Name < src[j].Name })
	for _, f := range src {
		total += len(f.Data)
		if total > maxBundle {
			return nil, errors.New("bundle exceeds 8 MiB")
		}
		if _, exists := p.SourceDigests[f.Name]; exists {
			return nil, fmt.Errorf("duplicate module name %q", f.Name)
		}
		p.SourceDigests[f.Name] = fmt.Sprintf("%x", sha256.Sum256(f.Data))
		c.attempt("module", func() {
			root := (&reader{Source: f}).parse()
			root.keys("schema rules predicates")
			if root.get("schema").str() != SchemaVersion {
				root.fail("expected schema %s", SchemaVersion)
			}
			if len(root.object) == 1 {
				root.fail("empty module")
			}
			for _, kind := range []string{"predicates", "rules"} {
				if d := root.object[kind]; d != nil {
					for i, s := range d.items() {
						c.attempt(fmt.Sprintf("%s[%d]", kind, i), func() { c.define(s, kind) })
					}
				}
			}
		})
	}
	sort.Slice(p.Predicates, func(i, j int) bool { return p.Predicates[i].Name < p.Predicates[j].Name })
	sort.Slice(p.Rules, func(i, j int) bool { return p.Rules[i].ID < p.Rules[j].ID })
	raw := []any{SchemaVersion, OperatorVersion}
	for _, pred := range p.Predicates {
		s := c.defs[pred.Name]
		c.attempt(pred.Name+".where", func() {
			b := binder{c: &c}
			for i, param := range pred.Params {
				k, _, _ := strings.Cut(param, ":")
				b.bind(s, k, c.signatures[pred.Name][i])
			}
			p.predicates[pred.Name] = b.expr(s.get("where"), 1)
		})
		raw = append(raw, p.raw[pred.Name])
	}
	for _, r := range p.Rules {
		s := c.defs[r.ID]
		c.attempt(r.ID+".select", func() {
			b := binder{c: &c, root: reg.Scopes[r.Scope]}
			sel, typ := b.selectExpr(s.get("select"), "select", 1)
			if !slices.Contains(reg.Witnesses[r.Witness], typ) {
				s.fail("invalid witness %s for %s", r.Witness, typ)
			}
			p.rules[r.ID] = sel
		})
		raw = append(raw, p.raw[r.ID])
	}
	if len(c.faults) == 0 {
		c.checkDAG()
	}
	if len(c.faults) > 0 {
		sort.SliceStable(c.faults, func(i, j int) bool {
			a, b := c.faults[i], c.faults[j]
			if a.File != b.File {
				return a.File < b.File
			}
			if a.Line != b.Line {
				return a.Line < b.Line
			}
			return a.Column < b.Column
		})
		var errs []error
		for _, e := range c.faults {
			errs = append(errs, fmt.Errorf("%s:%d:%d: %s", e.File, e.Line, e.Column, e.msg))
		}
		return nil, errors.Join(errs...)
	}
	p.orderClauses()
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(raw); err != nil {
		return nil, err
	}
	p.Digest = fmt.Sprintf("%x", sha256.Sum256(bytes.TrimSuffix(data.Bytes(), []byte("\n"))))
	return p, nil
}

func (c *compiler) define(s *syntax, kind string) {
	p := c.plan
	var name string
	if kind == "rules" {
		s.keys("id title scope about assume severity risk advice select witness observation examples")
		name = s.get("id").str()
		if !ruleID.MatchString(name) || c.defs[name] != nil {
			s.fail("invalid or duplicate rule %s", name)
		}
		if len(p.Rules) >= 512 {
			s.fail("too many rules")
		}
		r := Rule{ID: name, Span: s.Span, Title: s.get("title").str(), Severity: s.get("severity").str(), Scope: s.get("scope").str(), Risk: s.get("risk").str(), Advice: s.get("advice").str(), Witness: s.get("witness").str()}
		if ab := s.object["about"]; ab != nil {
			r.About = ab.str()
			if !slices.Contains(validAboutScopes, r.About) {
				ab.fail("invalid about scope %q", r.About)
			}
		}
		if as := s.object["assume"]; as != nil {
			for _, item := range as.items() {
				r.Assume = append(r.Assume, item.str())
			}
		}
		if o := s.object["observation"]; o != nil {
			var ok bool
			r.Observation, ok = o.scalar.(bool)
			if !ok {
				o.fail("observation must be boolean")
			}
		}
		if exNode := s.object["examples"]; exNode != nil {
			if len(exNode.list) == 0 {
				exNode.fail("examples must be a non-empty list")
			}
			seenEx := map[string]bool{}
			for _, item := range exNode.list {
				item.keys("name surface expect files witness")
				ex := Example{
					Name:    item.get("name").str(),
					Surface: item.get("surface").str(),
					Expect:  item.get("expect").str(),
					Files:   map[string]string{},
				}
				if seenEx[ex.Name] {
					item.fail("duplicate example %q in rule %s", ex.Name, name)
				}
				seenEx[ex.Name] = true
				if !slices.Contains([]string{"match", "clear", "unknown"}, ex.Expect) {
					item.get("expect").fail("example expect must be match, clear, or unknown")
				}
				filesNode := item.get("files")
				if len(filesNode.object) == 0 {
					filesNode.fail("example files must be a non-empty map")
				}
				for fpath, bodyNode := range filesNode.object {
					ex.Files[fpath] = bodyNode.str()
				}
				if w := item.object["witness"]; w != nil {
					ex.Witness = w.str()
				}
				r.Examples = append(r.Examples, ex)
			}
		}
		if !slices.Contains([]string{"low", "medium", "high"}, r.Severity) || c.reg.Scopes[r.Scope] == nil {
			s.fail("invalid severity or scope in %s", name)
		}
		p.Rules = append(p.Rules, r)
		raw := s.plain().(map[string]any)
		raw["observation"] = r.Observation
		p.raw[name] = raw
	} else {
		s.keys("name params where")
		name = s.get("name").str()
		if !qualified.MatchString(name) || c.defs[name] != nil {
			s.fail("invalid or duplicate predicate %s", name)
		}
		if len(p.Predicates) >= 512 {
			s.fail("too many predicates")
		}
		pred := Predicate{Name: name, Span: s.Span}
		var sig []string
		for _, param := range s.get("params").items() {
			k, v := param.single()
			if !variable.MatchString(k) {
				param.fail("invalid parameter name %q", k)
			}
			typ := v.str()
			if _, ok := c.reg.Fields[typ]; !ok && typ != "Count" {
				param.fail("unknown parameter type %s", typ)
			}
			pred.Params = append(pred.Params, k+":"+typ)
			sig = append(sig, typ)
		}
		c.signatures[name] = sig
		p.Predicates = append(p.Predicates, pred)
		p.raw[name] = s.plain()
	}
	c.defs[name] = s
}

type local struct {
	slot int
	typ  string
}
type binder struct {
	c     *compiler
	root  map[string]string
	vars  map[string]local
	slots int
}

func (b *binder) bind(s *syntax, k, typ string) int {
	if b.vars == nil {
		b.vars = map[string]local{}
	}
	if !variable.MatchString(k) || b.root[k] != "" || b.vars[k].typ != "" {
		s.fail("invalid or shadowed variable %s", k)
	}
	if b.slots >= 8 {
		s.fail("variable limit exceeded")
	}
	slot := b.slots
	b.slots++
	b.vars[k] = local{slot, typ}
	return slot
}
func (b *binder) ref(s *syntax) (*expression, string) {
	path := strings.Split(s.str(), ".")
	if len(path) > 32 {
		s.fail("field traversal exceeds depth limit")
	}
	e := &expression{op: "ref", span: s.Span, name: path[0], fields: path[1:], slot: -1}
	typ := b.root[e.name]
	if v, ok := b.vars[e.name]; ok {
		typ = v.typ
		e.slot = v.slot
	}
	if typ == "" {
		s.fail("unbound variable %s", e.name)
	}
	for _, field := range e.fields {
		t := b.c.reg.Fields[typ][field]
		if t == "" {
			s.fail("unknown field %s.%s", typ, field)
		}
		typ = t
	}
	return e, typ
}

func (b *binder) selectExpr(s *syntax, op string, depth int) (*expression, string) {
	s.keys("from as where")
	from, typ := b.ref(s.get("from"))
	item, ok := strings.CutPrefix(typ, "[]")
	if !ok {
		s.fail("from must reference a collection")
	}
	name := s.get("as").str()
	slot := b.bind(s, name, item)
	where := b.expr(s.get("where"), depth+1)
	delete(b.vars, name)
	return &expression{op: op, name: name, span: s.Span, slot: slot, args: []*expression{from, where}}, item
}
func (b *binder) expr(s *syntax, depth int) *expression {
	if depth > 12 {
		s.fail("expression exceeds maximum depth")
	}
	op, v := s.single()
	e := &expression{op: op, span: s.Span}
	switch op {
	case "not":
		e.args = []*expression{b.expr(v, depth+1)}
	case "all", "any":
		for _, x := range v.items() {
			e.args = append(e.args, b.expr(x, depth+1))
		}
	case "exists", "none", "every":
		e, _ = b.selectExpr(v, op, depth)
	case "at_least", "at_most", "exactly":
		v.keys("count from as where")
		n, ok := v.get("count").scalar.(int)
		if !ok || n < 0 {
			v.get("count").fail("%s count must be a non-negative integer", op)
		}
		from, typ := b.ref(v.get("from"))
		item, ok := strings.CutPrefix(typ, "[]")
		if !ok {
			v.fail("from must reference a collection")
		}
		name := v.get("as").str()
		slot := b.bind(v, name, item)
		where := b.expr(v.get("where"), depth+1)
		delete(b.vars, name)
		cnt := &expression{op: "count", name: name, span: v.Span, slot: slot, args: []*expression{from, where}}
		cmp := "ge"
		if op == "at_most" {
			cmp = "le"
		} else if op == "exactly" {
			cmp = "eq"
		}
		e = &expression{op: "compare", name: cmp, span: s.Span, args: []*expression{cnt, {op: "literal", number: n, span: v.get("count").Span}}}
	case "let":
		v.keys("as value in")
		val, typ := b.ref(v.get("value"))
		name := v.get("as").str()
		slot := b.bind(v, name, typ)
		body := b.expr(v.get("in"), depth+1)
		delete(b.vars, name)
		e = &expression{op: "let", name: name, span: s.Span, slot: slot, args: []*expression{val, body}}
	case "compare":
		if len(v.list) != 3 {
			v.fail("compare requires op and two counts")
		}
		e.name = v.list[0].str()
		if !slices.Contains([]string{"eq", "ne", "lt", "le", "gt", "ge"}, e.name) {
			v.fail("invalid comparison operator")
		}
		for _, x := range v.list[1:] {
			var a *expression
			if n, ok := x.scalar.(int); ok {
				a = &expression{op: "literal", number: n, span: x.Span}
			} else if x.object != nil {
				x.keys("count")
				a, _ = b.selectExpr(x.get("count"), "count", depth+1)
			} else {
				var typ string
				a, typ = b.ref(x)
				if typ != "Count" {
					x.fail("compare requires Count, got %s", typ)
				}
			}
			e.args = append(e.args, a)
		}
	case "fact", "call":
		a := v.items()
		e.name = a[0].str()
		sig, ok := b.c.reg.Facts[e.name]
		if op == "call" {
			sig, ok = b.c.signatures[e.name]
		}
		if !ok {
			if op == "fact" {
				if hint := suggestName(e.name, b.c.reg.Facts); hint != "" {
					v.fail("unknown %s %s; did you mean %s?", op, e.name, hint)
				}
			} else if hint := suggestName(e.name, b.c.signatures); hint != "" {
				v.fail("unknown %s %s; did you mean %s?", op, e.name, hint)
			}
			v.fail("unknown %s %s", op, e.name)
		}
		if len(sig) > 8 {
			v.fail("a fact or predicate supports at most eight operands")
		}
		if len(sig) != len(a)-1 {
			v.fail("%s needs %d operands", e.name, len(sig))
		}
		generic := ""
		for i, want := range sig {
			x := a[i+1]
			if choices, ok := b.c.reg.Choices[want]; ok {
				sub := x.str()
				if !slices.Contains(choices, sub) {
					x.fail("invalid substitute %s", sub)
				}
				e.args = append(e.args, &expression{op: "substitute", name: sub, span: x.Span})
				continue
			}
			ref, typ := b.ref(x)
			if want == "T" || want == "[]T" {
				if typ == "Count" {
					x.fail("%s requires node operands", e.name)
				}
				if generic == "" {
					generic = strings.TrimPrefix(typ, "[]")
				}
				want = strings.TrimSuffix(want, "T") + generic
			}
			if want != typ {
				x.fail("%s operand %d needs %s, got %s", e.name, i+1, want, typ)
			}
			e.args = append(e.args, ref)
		}
	default:
		s.fail("unknown expression operator %q", op)
	}
	return e
}

// Check expanded cost without expanding shared predicate bodies.
func (c *compiler) checkDAG() {
	type size struct{ depth, nodes int }
	done := map[string]size{}
	active := map[string]bool{}
	var measure func(*expression) size
	measure = func(e *expression) size {
		v := size{0, 1}
		for _, arg := range e.args {
			w := measure(arg)
			v.nodes = min(4097, v.nodes+w.nodes)
			v.depth = max(v.depth, w.depth)
		}
		if e.op == "call" {
			if active[e.name] {
				panic(issue{e.span, "predicate dependency cycle through " + e.name})
			}
			w, ok := done[e.name]
			if !ok {
				active[e.name] = true
				defer delete(active, e.name)
				w = measure(c.plan.predicates[e.name])
				done[e.name] = w
			}
			v.nodes = min(4097, v.nodes+w.nodes)
			v.depth = max(v.depth, w.depth+1)
		}
		if v.nodes > 4096 || v.depth > 16 {
			panic(issue{e.span, "expanded cost exceeds 4096 nodes or 16 calls"})
		}
		return v
	}
	for _, p := range c.plan.Predicates {
		c.attempt(p.Name, func() { done[p.Name] = measure(c.plan.predicates[p.Name]) })
	}
	for _, r := range c.plan.Rules {
		c.attempt(r.ID, func() { measure(c.plan.rules[r.ID]) })
	}
}

// orderClauses sorts commutative logical conjunctions and disjunctions in
// ascending estimated evaluation cost so cheap local facts short-circuit
// before expensive quantifiers and predicate joins.
func (p *Plan) orderClauses() {
	predCost := make(map[string]int, len(p.predicates))
	var cost func(*expression) int
	cost = func(e *expression) int {
		if e == nil {
			return 0
		}
		switch e.op {
		case "fact":
			if strings.HasPrefix(e.name, "accepts_") || strings.HasPrefix(e.name, "tolerates_") {
				return 4
			}
			return 1
		case "compare":
			total := 1
			for _, a := range e.args {
				total += cost(a)
			}
			return total
		case "not":
			return 1 + cost(e.args[0])
		case "call":
			if c, ok := predCost[e.name]; ok {
				return c + 1
			}
			c := cost(p.predicates[e.name])
			predCost[e.name] = c
			return c + 1
		case "all", "any":
			costs := make([]int, len(e.args))
			total := 0
			for i, a := range e.args {
				costs[i] = cost(a)
				total += costs[i]
			}
			type indexed struct {
				expr *expression
				cost int
			}
			items := make([]indexed, len(e.args))
			for i := range e.args {
				items[i] = indexed{e.args[i], costs[i]}
			}
			sort.SliceStable(items, func(i, j int) bool {
				return items[i].cost < items[j].cost
			})
			for i := range items {
				e.args[i] = items[i].expr
			}
			return total
		case "exists", "none", "every", "count":
			if len(e.args) < 2 {
				return 10
			}
			return 10 * (1 + cost(e.args[1]))
		case "select":
			if len(e.args) >= 2 {
				cost(e.args[1])
			}
			return 10
		default:
			return 1
		}
	}
	for _, pred := range p.Predicates {
		if _, ok := predCost[pred.Name]; !ok {
			predCost[pred.Name] = cost(p.predicates[pred.Name])
		}
	}
	for _, r := range p.Rules {
		cost(p.rules[r.ID])
	}
}
