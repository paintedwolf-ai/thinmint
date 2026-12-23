package query

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

const SchemaVersion = "thinmint.rules/v1"

// VocabularyVersion names the facts, types, scopes, operators and shared
// predicates a rule may use. It changes when an existing rule could stop
// compiling or change meaning.
const VocabularyVersion = "thinmint.vocab/v1"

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
func (s *syntax) flag() bool {
	v, ok := s.scalar.(bool)
	if !ok {
		s.fail("expected boolean")
	}
	return v
}

func validateAdviceTemplate(s *syntax, tmpl, witness string) {
	for i := 0; i < len(tmpl); i++ {
		switch tmpl[i] {
		case '{':
			end := strings.IndexByte(tmpl[i+1:], '}')
			if end < 0 {
				s.fail("unclosed advice placeholder")
			}
			field := tmpl[i+1 : i+1+end]
			if field == "" {
				s.fail("empty advice placeholder")
			}
			switch field {
			case "evidence", "span", "call", "cause":
				// Available on all witness kinds.
			case "second_site":
				if witness != "source_span" {
					s.fail("placeholder {%s} is not available for witness %s", field, witness)
				}
			case "witness", "check_kind":
				if witness == "source_span" {
					s.fail("placeholder {%s} is not available for witness %s", field, witness)
				}
			default:
				s.fail("unknown advice placeholder {%s}", field)
			}
			i += end + 1
		case '}':
			s.fail("unexpected '}' in advice template")
		}
	}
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
	hidden     map[universalKey][]universal
	variables  int // variables numbered so far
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
	lim := docload.DefaultLimits()
	if len(src) == 0 || len(src) > lim.MaxModules {
		return nil, fmt.Errorf("expected 1 to %d modules", lim.MaxModules)
	}
	p := &Plan{SourceDigests: map[string]string{}, rules: map[string]*expression{}, predicates: map[string]*expression{}, raw: map[string]any{}}
	c := compiler{reg: reg, plan: p, signatures: map[string][]string{}, defs: map[string]*syntax{}, hidden: map[universalKey][]universal{}}
	total := 0
	src = slices.Clone(src)
	sort.Slice(src, func(i, j int) bool {
		if src[i].Bundled != src[j].Bundled {
			return src[i].Bundled
		}
		return src[i].Name < src[j].Name
	})
	for _, f := range src {
		total += len(f.Data)
		if total > lim.MaxBundle {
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
	raw := []any{SchemaVersion, VocabularyVersion}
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
			c.requireCompleteness(b.root, r, sel)
			if about := s.object["about"]; about != nil {
				sel.args[1] = &expression{op: "all", span: sel.args[1].span, args: []*expression{sel.args[1], b.aboutGuard(about, r.About, sel, typ)}}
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
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(raw); err != nil {
		return nil, err
	}
	p.Digest = fmt.Sprintf("%x", sha256.Sum256(bytes.TrimSuffix(data.Bytes(), []byte("\n"))))
	return p, nil
}

func (c *compiler) unique(at *syntax, kind, name string) {
	if prior := c.defs[name]; prior != nil {
		at.fail("%s %s is already defined at %s:%d:%d", kind, name, prior.File, prior.Line, prior.Column)
	}
}

func (c *compiler) define(s *syntax, kind string) {
	p := c.plan
	var name string
	if kind == "rules" {
		s.keys("id title scope about severity claim gate risk advice advice_variants select witness unsupported examples")
		name = s.get("id").str()
		if !ruleID.MatchString(name) {
			s.get("id").fail("invalid rule ID %s", name)
		}
		c.unique(s.get("id"), "rule", name)
		if len(p.Rules) >= 512 {
			s.fail("too many rules")
		}
		claim := s.get("claim").str()
		if claim != "cannot_fail" && claim != "admits" {
			s.get("claim").fail("claim must be cannot_fail or admits in %s", name)
		}
		gate := false
		if gs := s.object["gate"]; gs != nil {
			gate = gs.flag()
			if gate && claim != "cannot_fail" {
				gs.fail("gate: true is only allowed on cannot_fail rules (%s has claim %s)", name, claim)
			}
		}
		witness := s.get("witness").str()
		if claim == "admits" && witness == "source_span" {
			s.get("witness").fail("admits rule %s requires a replayed or structured witness, not source_span", name)
		}
		adviceNode := s.get("advice")
		advice := adviceNode.str()
		validateAdviceTemplate(adviceNode, advice, witness)
		var variants map[string]string
		if vs := s.object["advice_variants"]; vs != nil {
			if vs.object == nil || len(vs.object) == 0 {
				vs.fail("advice_variants must be a nonempty mapping")
			}
			variants = make(map[string]string, len(vs.object))
			for _, k := range slices.Sorted(maps.Keys(vs.object)) {
				if strings.TrimSpace(k) == "" {
					vs.object[k].fail("advice_variants key must be nonempty")
				}
				v := vs.object[k].str()
				validateAdviceTemplate(vs.object[k], v, witness)
				variants[k] = v
			}
		}
		r := Rule{ID: name, Span: s.Span, Title: s.get("title").str(), Severity: s.get("severity").str(), Claim: claim, Gate: gate, Scope: s.get("scope").str(), Risk: s.get("risk").str(), Advice: advice, AdviceVariants: variants, Witness: witness}
		if ab := s.object["about"]; ab != nil {
			r.About = ab.str()
			if !slices.Contains(aboutScopes, r.About) {
				ab.fail("invalid about scope %q (want %s)", r.About, strings.Join(aboutScopes, ", "))
			}
		}
		if un := s.object["unsupported"]; un != nil {
			if len(un.object) == 0 {
				un.fail("unsupported must map a surface to a reason")
			}
			r.Unsupported = make(map[string]string, len(un.object))
			for surface, reason := range un.object {
				if strings.TrimSpace(reason.str()) == "" {
					reason.fail("unsupported needs a reason for %s", surface)
				}
				r.Unsupported[surface] = reason.str()
			}
		}
		if exNode := s.object["examples"]; exNode != nil {
			if len(exNode.list) == 0 {
				exNode.fail("examples must be a non-empty list")
			}
			seenEx := map[string]bool{}
			for _, item := range exNode.list {
				item.keys("name surface expect before files target span witness_type witness_value waits")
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
				if beforeNode := item.object["before"]; beforeNode != nil {
					ex.Before = compileExampleFiles(beforeNode, "before")
				}
				ex.Files = compileExampleFiles(item.get("files"), "files")
				if tgt := item.object["target"]; tgt != nil {
					ex.Target = tgt.str()
				}
				if sp := item.object["span"]; sp != nil {
					ex.Span = sp.str()
				}
				if wt := item.object["witness_type"]; wt != nil {
					ex.WitnessType = wt.str()
				}
				if wv := item.object["witness_value"]; wv != nil {
					v, ok := wv.scalar.(string)
					if !ok {
						wv.fail("example witness_value must be a string")
					}
					ex.WitnessValue = &v
				}
				if w := item.object["waits"]; w != nil {
					ex.Waits = w.str()
					if strings.TrimSpace(ex.Waits) == "" {
						w.fail("waits needs a reason")
					}
					if ex.Expect == "unknown" {
						w.fail("an example that expects unknown has nothing to wait for")
					}
				}
				r.Examples = append(r.Examples, ex)
			}
		}
		if !slices.Contains([]string{"low", "medium", "high"}, r.Severity) || c.reg.Scopes[r.Scope] == nil {
			s.fail("invalid severity or scope in %s", name)
		}
		p.Rules = append(p.Rules, r)
		raw := s.plain().(map[string]any)
		p.raw[name] = raw
	} else {
		s.keys("name params where")
		name = s.get("name").str()
		if !qualified.MatchString(name) {
			s.get("name").fail("invalid predicate name %s, want domain.question", name)
		}
		c.unique(s.get("name"), "predicate", name)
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
	case "complete":
		target, typ := b.ref(v)
		switch {
		case typ == "Test":
			return b.completeness(s, "checks", target)
		case typ != "Value":
			v.fail("complete requires Test or Value, got %s", typ)
		case b.root["test"] != "Test":
			v.fail("complete with a Value requires a rule with test: Test")
		}
		return b.completeness(s, "result", target)
	case "fact", "call":
		a := v.items()
		e.name = a[0].str()
		sig, ok := b.c.reg.Facts[e.name]
		if op == "call" {
			sig, ok = b.c.signatures[e.name]
		}
		if !ok {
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

// NormalizeExamplePath canonicalizes an inline example file path identically
// across YAML and JSON rule bundles.
func NormalizeExamplePath(raw string) string {
	return path.Clean(strings.ReplaceAll(raw, "\\", "/"))
}

func compileExampleFiles(node *syntax, fieldName string) map[string]string {
	if len(node.object) == 0 {
		node.fail("example %s must be a non-empty map", fieldName)
	}
	out := make(map[string]string, len(node.object))
	orig := make(map[string]string, len(node.object))
	for _, rawPath := range slices.Sorted(maps.Keys(node.object)) {
		bodyNode := node.object[rawPath]
		norm := NormalizeExamplePath(rawPath)
		if prev, dup := orig[norm]; dup {
			bodyNode.fail("example %s has colliding normalized path %q (from %q and %q)", fieldName, norm, prev, rawPath)
		}
		orig[norm] = rawPath
		out[norm] = bodyNode.str()
	}
	return out
}
