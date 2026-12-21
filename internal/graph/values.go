package graph

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

type analysis struct {
	p          *program
	test       *Test
	active     map[*unit]bool
	budget     int
	targets    int
	state      int
	writeState int
}

type frame struct {
	*analysis
	u                 *unit
	vars              map[string]*Value
	mocks             map[*Value]*Value
	invalid           map[string]bool
	reassigned        map[string]bool
	configuredDoubles map[string]bool
	configuredMockOps map[string]*Operation
	controls          []*Value
	caller            *Operation
	ret               []*Value
	steps             []instruction
}

func (p *program) lower(u *unit, row []term, name string) *Test {
	t := &Test{DeclarationHash: u.fingerprint, ContextHash: p.files[u.Path].contextHash, Span: u.Span, Framework: p.files[u.Path].framework, Name: name, Lang: u.lang, Skipped: u.skipped, LenientMark: u.lenientMark, HasSubtests: u.hasSubtests}
	if u.loss != nil {
		t.lost = true
		t.declarationUnknown("parse loss", *u.loss)
		return t
	}
	if u.unknown {
		t.declarationUnknown("unsupported declaration", t.Span)
	}
	a := &analysis{p: p, test: t, active: map[*unit]bool{u: true}, budget: 20000}
	f := frame{analysis: a, u: u, vars: map[string]*Value{}, mocks: map[*Value]*Value{}, invalid: map[string]bool{}, reassigned: map[string]bool{}, configuredDoubles: map[string]bool{}, configuredMockOps: map[string]*Operation{}}
	for i, arg := range row {
		v := f.resolve(arg)
		t.Parameters = append(t.Parameters, v)
		if i < len(u.params) && i < len(u.paramUses) {
			f.vars[u.params[i]] = v
			switch u.paramUses[i] {
			case paramReferenced:
				v.Used = true
			case paramOpaque:
				v.Unknown = true
				t.declarationUnknown("ambiguous row binding", t.Span)
			}
		}
	}
	if row != nil && len(row) != len(u.params) {
		t.declarationUnknown("parameter arity", t.Span)
	}
	f.run(u.instructions())
	t.markTruncatingLoops()
	t.resolveCompetingFailures(p, u)
	for _, c := range t.Checks {
		if c.Variant == "assertion_count" {
			for _, other := range t.Checks {
				other.Unsettled = false
			}
			break
		}
	}
	t.clearCheckedCaughtFailures()
	t.routes(f.steps)
	slices.Sort(t.Dependencies)
	return t
}
func (a *analysis) add(v *Value) *Value {
	a.test.Values = append(a.test.Values, v)
	return v
}

func (f *frame) resolve(x term) *Value {
	f.budget--
	if f.budget < 0 {
		f.test.declarationUnknown("instruction budget", f.test.Span)
		return &Value{Unknown: true}
	}
	if x.kind == "id" || x.kind == "member" {
		if v := f.vars[x.raw]; v != nil {
			v.Used = true
			if x.typ != "" {
				v.Type = x.typ
			}
			return v
		}
	}
	if x.kind == "map-read" {
		return f.mapRead(x)
	}
	v := &Value{ShapeKind: x.shape, MemberCall: x.memberCall, Span: x.at, Kind: x.kind, Raw: x.raw, Name: x.name, Type: x.typ, Constructed: x.ctorType, Awaited: x.awaited, Unknown: x.kind == ""}
	if v.Type == "" && slices.Contains([]string{"text", "collection", "number", "bool"}, x.kind) {
		v.Type = x.kind
	} else if v.Type == "" && x.kind == "float" {
		v.Type = "number"
	}
	for _, arg := range x.args {
		if f.budget < 0 {
			break
		}
		v.Args = append(v.Args, f.resolve(arg))
	}
	if v.Type == "" && x.kind == "expression" && len(v.Args) == 2 &&
		(x.name == "+" || x.name == "-" || x.name == "*" || x.name == "/" || x.name == "%") &&
		v.Args[0] != nil && v.Args[1] != nil &&
		v.Args[0].Type == "number" && v.Args[1].Type == "number" {
		v.Type = "number"
	}
	if f.budget < 0 {
		v.Unknown = true
		return f.add(v)
	}
	v.Deps = slices.Clone(v.Args)
	ad := adapterFor(f.u.lang)
	if ad.hasAddressOf && x.kind == "expression" && x.name == "&" && len(x.args) == 1 && x.args[0].kind == "id" {
		// An address may escape in a field or a call. Invalidate only
		// subsequent loads of that storage, preserving earlier copies.
		name := x.args[0].raw
		f.invalid[name] = true
		f.vars[name] = f.add(&Value{Span: x.at, Kind: "id", Raw: name, Unknown: true, Deps: v.Deps})
		v.addressed = f.vars[name]
	}
	if x.receiver != "" && x.kind == "call" {
		if receiver := f.vars[x.receiver]; receiver != nil {
			v.Deps = append(v.Deps, receiver)
		}
	}
	if x.kind == "member" && len(v.Args) > 0 {
		for _, p := range v.Args[0].Args {
			if p.Kind == "pair" && p.Name == x.name && len(p.Args) == 2 {
				v.Deps = append(v.Deps, p.Args[1])
				if p.Args[1].Double {
					v.Double = true
					v.DoubleAutoMembers = p.Args[1].DoubleAutoMembers
				}
			}
		}
		if v.Args[0].Double && v.Args[0].DoubleAutoMembers {
			v.Double = true
			if f.u.lang == "py" && (isPythonMockIntrospection(x.name) || hasDoubleAttrKeyword(v.Args[0].Args, x.name) || f.configuredDoubles[x.raw]) {
				v.DoubleConfigured = true
			} else {
				v.DoubleAutoMembers = true
			}
		}
		if target := f.projectMethodTarget(&Value{Name: x.raw}); target != nil && !target.unknown {
			v.AlwaysTruthy = true
		}
		f.resolveWildcardValue(v)
	}
	if x.kind == "id" {
		if f.caller == nil && f.u.testingParam != "" && x.raw == f.u.testingParam {
			v.testingHandle = true
		}
		f.capturedReads(v)
		key := f.u.scope + "\x00" + x.raw
		if ad.globalKey != nil {
			key = ad.globalKey(f.p, f.u, x.raw)
		}
		if f.p.globals[key] && !slices.Contains(f.u.params, x.raw) {
			v.Name = "captured"
		}
		if !slices.Contains(f.u.params, x.raw) && f.p.resolve(f.u, x.raw) != nil {
			v.AlwaysTruthy = true
		}
		f.resolveWildcardValue(v)
		f.vars[x.raw] = v
	}
	if x.kind == "call" {
		if len(v.Args) == 1 && len(v.Args[0].Args) == 1 && v.Args[0].Args[0].Type == "text" && ad.isReversible != nil {
			v.Reversible = ad.isReversible(v)
		}
		f.call(v)
		if v.Origin != nil && v.Origin.Target == "" {
			if x.iterBound != dynamic {
				v.iterationBound = x.iterBound
			} else if x.iterSource != "" {
				if input := f.vars[x.iterSource]; input != nil {
					v.iterationBound = iterations(input)
				} else if ad.globalKey != nil && f.p.globals[ad.globalKey(f.p, f.u, x.iterSource)] {
					v.iterationBound = opaque
				}
			}
		}
		if ad.onCallValue != nil {
			ad.onCallValue(f, v, x)
		}
		if source, site := f.directRead(v); source != "" {
			v.Reads = []Read{{site, source}}
			if !slices.Contains(f.test.Dependencies, source) {
				f.test.Dependencies = append(f.test.Dependencies, source)
			}
		}
	}
	if x.kind == "quantifier" {
		// Unknown callback effects can invalidate a prior observation.
		f.state++
		if f.shadowedQuantifier(x.name) {
			v.Unknown = true
			f.test.declarationUnknown("shadowed quantifier", f.test.Span)
		}
	}
	if isAmbientRead(v.Name, v.Raw) {
		v.Ambient = true
	} else if v.Origin == nil || !v.Origin.Production {
		for _, d := range v.Deps {
			if d != nil && d.Ambient {
				v.Ambient = true
				break
			}
		}
	}
	propagateReads(v)
	return f.add(v)
}

func (f *frame) call(v *Value) {
	o := &Operation{Span: v.Span, Name: v.Name, Arguments: v.Args, Results: []*Value{v}, WriteState: f.writeState}
	v.Origin = o
	ad := adapterFor(f.u.lang)
	if ad.onCallOp != nil {
		ad.onCallOp(f, v, o)
	}
	for _, arg := range v.Args {
		if arg.addressed != nil {
			arg.addressed.PossibleWriter = o
		}
	}
	defer func() {
		if len(o.Effects) > 0 {
			f.writeState++
		}
		if !o.Pure {
			if o.Configuration == nil && !o.MockSetup {
				clear(f.mocks)
			}
			f.state++
		}
	}()
	f.test.Operations = append(f.test.Operations, o)
	f.steps = append(f.steps, instruction{at: v.Span, operation: o})
	if mock := f.mocks[f.vars[v.Name]]; mock != nil {
		v.Deps = append(v.Deps, mock)
		o.Target = "mock:" + v.Name
		o.Configuration = mock.Origin
		o.AsyncResponse = mock.Origin.AsyncResponse
		return
	}
	if f.resolveDoubleCall(v, o) {
		return
	}
	if isAmbientRead(v.Name, v.Raw) {
		v.Ambient = true
		o.Pure = true
		o.Target = "ambient:" + v.Name
		return
	}
	if slices.Contains([]string{"string", "String", "str", "len", "bytes", "[]byte", "await"}, v.Name) && len(v.Args) == 1 {
		if ad.isTextView != nil && ad.isTextView(f, v) {
			v.textView = true
			v.epoch = f.state
			o.Pure = true
		}
		if v.Name == "len" {
			v.Type = "number"
		}
		if v.Name == "string" || v.Name == "str" || v.Name == "String" {
			v.Type = "text"
		}
		if v.Name == "await" {
			if source := v.Args[0].Origin; source != nil && source.Configuration != nil {
				o.Configuration = source.Configuration
			} else {
				o.Unknown = true
			}
		}
		return
	}
	if f.u.lang == "go" && !f.u.rebound && f.u.handle() != "" {
		if base, method, ok := strings.Cut(v.Name, "."); ok && base == f.u.handle() {
			if recv := f.vars[base]; recv == nil || (recv.testingHandle && !recv.Unknown) {
				if tbl, _, bound := f.p.fw.Bound("go", fw.Handle, "testing"); bound {
					if entry, listed := tbl.Names[method]; listed && (entry.Arity < 0 || entry.Arity == len(v.Args)) {
						switch entry.Effect {
						case fw.ScopedState:
							o.Effects = append(o.Effects, &Effect{Span: v.Span, Kind: "framework", Escapes: true})
							if method == "TempDir" {
								v.Type = "text"
							}
							return
						case fw.None:
							o.Pure = true
							if method == "Name" {
								v.Type = "text"
							}
							return
						}
					}
				}
			}
		}
	}
	target := f.callTarget(v)
	if target == nil {
		if f.u.lang == "py" && v.Kind == "call" && v.Name == "list" && !f.shadowedQuantifier("list") && len(v.Args) <= 1 {
			v.Type = "collection"
		}
		if f.u.lang == "py" && v.Kind == "call" && v.Name != "" {
			if typeFile, _, owner := f.p.resolveTrackedType(f.u, v.Name); owner != "" && !f.p.classHasTruthHook(typeFile, owner) {
				v.AlwaysTruthy = true
			}
		}
		o.Unknown = true
		return
	}
	if target.async && !v.Awaited {
		v.AlwaysTruthy = true
	}
	if target.testingParamIndex >= 0 {
		if target.testingParamIndex >= len(v.Args) || v.Args[target.testingParamIndex].Unknown || !v.Args[target.testingParamIndex].testingHandle {
			o.Unknown = true
			f.test.callUnknown("unresolved helper handle", v.Span, o, v.Deps)
			return
		}
	}
	if !slices.Contains(f.test.Dependencies, target.Path) {
		f.test.Dependencies = append(f.test.Dependencies, target.Path)
	}
	f.project(target, v)
	f.rememberReads(v)
	o.Target = target.Path + ":" + strconv.Itoa(target.Start)
	o.StableTarget = f.stableTargetID(target)
	o.Production = !target.test && !target.helper && !target.testOnly
	if target.returnsArray && v.Type == "" {
		v.Type = "array"
	}
	o.Membership = f.lookup(target, o)
	o.goResults = target.goResults
	arityBad := len(target.params) != len(v.Args)
	if target.trailingMessages {
		arityBad = len(v.Args) < len(target.params)
	} else if target.variadic {
		arityBad = len(v.Args) < len(target.params)-1
	}
	if target.unknown || target.loss != nil || arityBad || len(f.active) >= 8 || f.active[target] || f.targets >= 64 {
		o.Unknown = true
		if !o.Production {
			f.test.callUnknown("incomplete call summary", v.Span, o, v.Deps)
		}
		return
	}
	f.targets++
	o.Summary = &Summary{Span: target.Span}
	f.active[target] = true
	defer delete(f.active, target)
	child := &frame{analysis: f.analysis, u: target, vars: map[string]*Value{}, mocks: map[*Value]*Value{}, invalid: map[string]bool{}, reassigned: map[string]bool{}, configuredDoubles: map[string]bool{}, configuredMockOps: map[string]*Operation{}, caller: o, controls: f.controls}
	if target.variadic {
		fixed := len(target.params) - 1
		for i := 0; i < fixed; i++ {
			child.vars[target.params[i]] = v.Args[i]
		}
		rest := slices.Clone(v.Args[fixed:])
		child.vars[target.params[fixed]] = f.add(&Value{Span: v.Span, Kind: "collection", Args: rest, Deps: rest})
	} else {
		for i, name := range target.params {
			child.vars[name] = v.Args[i]
		}
	}
	first := len(f.test.Operations)
	checks := len(f.test.Checks)
	unknowns := len(f.test.Unknowns)
	var body []event
	var plan *transfer
	if !target.variadic && target.transfer != nil {
		plan = target.transfer()
	}
	if plan != nil && f.budget <= len(plan.values)+len(plan.checks) {
		o.Unknown = true
		f.test.declarationUnknown("instruction budget", v.Span)
		return
	}
	if plan != nil {
		f.budget -= len(plan.values) + len(plan.checks)
		plan.apply(child, o)
		v.iterationBound = opaque
		if len(child.ret) == 1 && plan.guard < 0 {
			v.iterationBound = iterations(child.ret[0])
		}
	} else {
		body = target.instructions()
		child.run(body)
		captureLoopBound(v, child.ret, body)
	}
	o.Summary.Checks = f.test.Checks[checks:len(f.test.Checks):len(f.test.Checks)]
	if len(f.test.Checks) > checks || target.helper || (target.lang == "go" && !o.Production && len(f.test.Unknowns) > unknowns) {
		// Helper returns resume the caller rather than terminating the test.
		f.steps = append(f.steps, instruction{at: v.Span, op: "helper", body: child.steps})
	}
	if o.Production && !target.helper && len(f.test.Checks) == checks && len(f.test.Unknowns) > unknowns {
		// Unknowns inside a production callee make the call's summary opaque
		// rather than tainting the caller declaration directly.
		o.Unknown = true
		f.test.truncateUnknowns(unknowns)
	}
	seenEffects := map[*Effect]bool{}
	for _, sub := range f.test.Operations[first:] {
		if sub.Unknown {
			o.Unknown = true
		}
		if !sub.Pure {
			for _, e := range sub.Effects {
				if !seenEffects[e] {
					o.Effects = append(o.Effects, e)
					seenEffects[e] = true
				}
			}
		}
	}
	if len(child.ret) > 0 {
		v.Deps = append(v.Deps, child.ret[0])
		if v.Type == "" {
			v.Type = child.ret[0].Type
		}
		if child.ret[0].Kind == "expression" || child.ret[0].Kind == "call" {
			o.Transforms = true
		}
		for _, r := range child.ret[1:] {
			o.Results = append(o.Results, f.add(&Value{Span: v.Span, Origin: o, Kind: "slot", Deps: []*Value{r}, Type: r.Type}))
		}
	}
	if len(child.ret) == 1 && len(child.ret[0].Reads) > 0 && len(v.Reads) == 0 {
		// Preserve text through simple helpers even when a read itself is
		// effectful. A branch must go through the all-return projection.
		linear := plan != nil && plan.guard < 0 || len(body) > 0 && body[len(body)-1].op == "return" && !slices.ContainsFunc(body[:len(body)-1], func(e event) bool { return e.op != "bind" })
		if linear {
			v.Reads = child.ret[0].Reads
		}
	}
	o.Summary.Effects = o.Effects
	for i, out := range o.Summary.Outputs {
		out.Result = o.Results[i]
	}
	straight := (len(body) > 0 || o.Summary.Complete && plan.guard < 0 && len(plan.checks) == 0) && len(child.ret) > 0
	for _, e := range body {
		if e.op != "return" && (e.op != "bind" || !e.declare && !adapterFor(target.lang).functionScopedBind) {
			straight = false
		}
		for _, arg := range e.args {
			if !totalExpr(arg) {
				straight = false
			}
		}
	}
	for _, r := range child.ret {
		if r != nil {
			raw := strings.TrimSpace(r.Raw)
			if r.Kind == "set" || r.Name == "set" || r.Name == "frozenset" || r.Name == "new Set" || strings.HasPrefix(raw, "{") || strings.HasPrefix(raw, "set(") {
				o.ReturnsSet = true
			}
		}
	}
	if straight && !o.Unknown && len(child.ret) == 1 {
		o.Returned = child.ret[0]
	}
	o.Pure = !o.Unknown && len(o.Effects) == 0 && checks == len(f.test.Checks) && straight
	o.Total = o.Pure
}

func totalExpr(t term) bool {
	switch t.kind {
	case "number", "id", "text", "bool", "null":
		return true
	case "collection":
		for _, a := range t.args {
			if !totalExpr(a) {
				return false
			}
		}
		return true
	case "expression":
		switch t.name {
		case "+", "-", "*", "==", "!=":
		default:
			return false
		}
		for _, a := range t.args {
			if !totalExpr(a) {
				return false
			}
		}
		return true
	}
	return false
}

func (f *frame) bind(e event) {
	var values []*Value
	for _, x := range e.args {
		values = append(values, f.resolve(x))
	}
	if len(values) == 1 && len(e.names) > 1 && values[0].Origin != nil {
		o := values[0].Origin
		for len(o.Results) < len(e.names) {
			o.Results = append(o.Results, f.add(&Value{Span: e.at, Origin: o, Kind: "slot", Unknown: true}))
		}
		values = o.Results
	}
	for i, name := range e.names {
		if name == "_" {
			continue
		}
		v := &Value{Span: e.at, Raw: name, Kind: "id", Unknown: true}
		if i < len(values) {
			v = values[i]
		} else {
			f.add(v)
		}
		if old := f.vars[name]; old != nil && !e.declare && old != v {
			f.reassigned[name] = true
			aliased := false
			for n, ref := range f.vars {
				if n != name && ref == old {
					aliased = true
					break
				}
			}
			if !aliased && !old.Used && len(f.controls) == 0 {
				old.Killed = true
			}
		}
		if f.invalid[name] {
			v = f.add(&Value{Span: e.at, Raw: name, Kind: "id", Unknown: true, Deps: []*Value{v}})
		}
		f.vars[name] = v
	}
}

func (f *frame) write(e event) {
	if f.caller == nil {
		f.test.HasWrites = true
	}
	clear(f.mocks)
	f.state++
	f.writeState++
	x := e.args[0]
	if x.kind == "expression_list" && len(x.args) > 0 {
		x = x.args[0]
	}
	if x.kind == "member" && (x.name == "return_value" || x.name == "side_effect") {
		if recv, ok := strings.CutSuffix(x.raw, "."+x.name); ok {
			f.configuredDoubles[recv] = true
			if len(e.args) >= 2 {
				rhs := f.resolve(e.args[1])
				sv := &Value{Span: e.at, Kind: "call", Name: recv, Raw: recv, Args: []*Value{rhs}, Deps: []*Value{rhs}}
				so := &Operation{Span: e.at, Name: recv, MockSetup: true, Arguments: []*Value{rhs}, Results: []*Value{sv}}
				sv.Origin = so
				f.add(sv)
				f.test.Operations = append(f.test.Operations, so)
				f.configuredMockOps[recv] = so
			}
		}
	}
	v := f.resolve(x)
	if f.caller != nil {
		target := v
		if x.receiver != "" && f.vars[x.receiver] != nil {
			target = f.vars[x.receiver]
		}
		local := slices.Contains(f.caller.Arguments, target)
		f.caller.Effects = append(f.caller.Effects, &Effect{Span: e.at, Kind: "write", Subject: target, Escapes: !local})
	}
	if e.op == "invalidate" {
		f.invalid[x.raw] = true
	}
	if x.kind == "id" {
		f.vars[x.raw] = f.add(&Value{Span: e.at, Kind: "id", Raw: x.raw, Deps: []*Value{v}, Unknown: true})
		if e.op == "invalidate" {
			// Later reads see whatever the closure stored.
			f.test.variableUnknown("captured assignment", e.at, f.vars[x.raw])
		}
	} else {
		if e.op == "invalidate" {
			f.test.variableUnknown("captured assignment", e.at, v)
		}
		for _, arg := range e.args[1:] {
			f.resolve(arg)
		}
		if x.receiver != "" && f.vars[x.receiver] != nil && f.caller == nil {
			f.vars[x.receiver].Unknown = true
		}
	}
}

func (f *frame) check(e event) {
	if e.name == "chain" {
		f.chainedChecks(e)
		return
	}
	var ops []*Value
	for _, arg := range e.args {
		ops = append(ops, f.resolve(arg))
	}
	f.recordCheck(e, ops)
}
func (f *frame) recordCheck(e event, ops []*Value) {
	if ad := adapterFor(f.u.lang); ad.validateCheck != nil {
		if reason, invalid := ad.validateCheck(f, e); invalid {
			f.test.declarationUnknown(reason, e.at)
			return
		}
	}
	c := &Check{Span: e.at, Controls: slices.Clone(f.controls), Kind: e.name, Expr: e.expr, Bare: e.bare, Variant: e.variant, Inert: e.name == "inert", Idle: e.idle, BroadFailure: e.broadFailure, AmbiguousFailure: e.ambiguousFailure, Unsettled: e.unsettled, Operands: ops}
	if e.competingFailure.Path != "" {
		sp := e.competingFailure
		c.CompetingFailure = &sp
		c.CompetingFailureLabel = e.competingFailureLabel
	}
	if len(e.names) == 1 && e.names[0] != "" {
		c.Caught = f.vars[e.names[0]]
	}
	if len(ops) >= 2 && ops[0] != nil && ops[1] != nil {
		if isValueCheckKind(c.Kind) && ops[1].Wildcard {
			c.Kind = "present"
			c.Variant = "wildcard"
		} else if c.Kind == "equal" && ops[0].Wildcard && !ops[1].Wildcard {
			c.Kind = "present"
			c.Variant = "wildcard"
			c.Operands = []*Value{ops[1], ops[0]}
		} else if c.Kind == "subset" && c.Variant == "object" && ops[1].Kind == "collection" && len(ops[1].Args) == 0 {
			c.Kind = "present"
			c.Variant = "empty_pattern"
		}
	}
	if e.hasMsg {
		c.Message = f.resolve(e.msg)
	}
	if f.caller != nil {
		c.CallSite = f.caller.Span
	}
	if e.fatal {
		c.Fatal = true
	}
	for _, arg := range e.args {
		c.Original = append(c.Original, arg.raw)
	}
	if e.name == "condition" {
		f.test.callUnknown("unmodeled assertion", e.at, nil, ops)
	}
	c.State = f.state
	f.test.Checks = append(f.test.Checks, c)
	if !e.idle {
		f.steps = append(f.steps, instruction{at: e.at, op: "check", check: c})
	}
}

func (f *frame) branch(body []event, guard *Value, binding string, element *Value) *frame {
	b := *f
	b.steps = nil
	b.vars = maps.Clone(f.vars)
	b.mocks = maps.Clone(f.mocks)
	b.reassigned = maps.Clone(f.reassigned)
	b.configuredDoubles = maps.Clone(f.configuredDoubles)
	b.configuredMockOps = maps.Clone(f.configuredMockOps)
	if guard != nil {
		b.controls = append(slices.Clone(f.controls), guard)
	}
	if binding != "" {
		b.vars[binding] = element
	}
	b.run(body)
	// A block-local declaration shadows the outer binding only inside the
	// branch. Function-scoped languages (such as Python) keep bindings across branches.
	if !adapterFor(f.u.lang).functionScopedBind {
		for _, e := range body {
			if e.declare {
				for _, name := range e.names {
					b.vars[name] = f.vars[name]
				}
			}
		}
		if binding != "" {
			b.vars[binding] = f.vars[binding]
		}
	}
	return &b
}

func (f *frame) join(left, right *frame) {
	// Preserve the same visitation order when multiple names need joins.
	for _, key := range slices.Sorted(maps.Keys(f.vars)) {
		old := f.vars[key]
		a, b := left.vars[key], right.vars[key]
		if a == old && b == old {
			continue
		}
		if a == b {
			f.vars[key] = a
			continue
		}
		f.vars[key] = f.add(&Value{Span: old.Span, Kind: "join", Raw: key, Unknown: true, Deps: []*Value{a, b}})
	}
	for receiver, original := range f.mocks {
		if left.mocks[receiver] != original || right.mocks[receiver] != original {
			delete(f.mocks, receiver)
		}
	}
}

func (f *frame) run(events []event) {
	for idx, e := range events {
		f.budget--
		if f.budget <= 0 {
			f.test.declarationUnknown("instruction budget", f.test.Span)
			return
		}
		if isGoSettleEvent(e) {
			for _, c := range f.test.Checks {
				if c.Unsettled && c.Variant == "goroutine" {
					c.Unsettled = false
				}
			}
		}
		inst := instruction{op: e.op, at: e.at}
		switch e.op {
		case "bind":
			f.bind(e)
			continue
		case "write", "invalidate":
			f.write(e)
			continue
		case "mock":
			f.setupMock(e)
			continue
		case "output":
			for _, arg := range e.args {
				f.resolve(arg)
			}
			continue
		case "framework":
			// Scheduling and environment changes are effects, not opaque assertions.
			if recv := f.vars[f.u.handle()]; recv != nil && !recv.testingHandle && (recv.Kind != "id" || recv.Raw != f.u.handle() || recv.Unknown) {
				f.test.declarationUnknown("shadowed test receiver", e.at)
			}
			op := &Operation{Span: e.at, Name: e.name, Effects: []*Effect{{Span: e.at, Kind: "framework", Escapes: true}}}
			for _, arg := range e.args {
				op.Arguments = append(op.Arguments, f.resolve(arg))
			}
			f.test.Operations = append(f.test.Operations, op)
			f.state++
			inst.operation = op
		case "setup":
			savedVars := maps.Clone(f.vars)
			savedSteps := len(f.steps)
			savedRet := f.ret
			f.ret = nil
			f.run(e.body)
			f.ret = savedRet
			if e.name != "" {
				dotPrefix := e.name + "."
				arrowPrefix := e.name + "->"
				nextVars := savedVars
				for _, k := range slices.Sorted(maps.Keys(f.vars)) {
					if strings.HasPrefix(k, dotPrefix) || strings.HasPrefix(k, arrowPrefix) {
						nextVars[k] = f.vars[k]
					}
				}
				f.vars = nextVars
			} else {
				for _, sub := range e.body {
					if sub.declare {
						for _, name := range sub.names {
							if prev, ok := savedVars[name]; ok {
								f.vars[name] = prev
							} else {
								delete(f.vars, name)
							}
						}
					}
				}
			}
			hookSteps := slices.Clone(f.steps[savedSteps:])
			f.steps = f.steps[:savedSteps]
			f.steps = append(f.steps, instruction{op: "helper", at: e.at, body: hookSteps})
			continue
		case "eval":
			if f.u.lang == "rs" && e.name != "" && len(e.args) == 1 && strings.HasSuffix(e.args[0].name, "!") {
				if handled, stop := f.rustForwardMacro(e); handled {
					if stop {
						return
					}
					continue
				}
			}
			if f.u.lang == "py" && e.name != "" {
				if entry, ok := f.p.pythonImportEntry(f.u.Path, e.name); ok {
					switch entry.Effect {
					case fw.Skip:
						f.test.Skipped = true
						f.steps = append(f.steps, instruction{op: "skip", at: e.at})
						return
					case fw.Check:
						c := applyReexport(entry, e)
						if c.op == "unknown" {
							f.test.constructUnknown(c.name, c.at)
							f.steps = append(f.steps, instruction{op: "unknown", at: c.at, unknown: true})
						} else {
							f.check(c)
						}
						continue
					case fw.None:
						continue
					}
				}
			}
			v := f.resolve(e.args[0])
			if v.Origin != nil && v.Span == e.args[0].at {
				v.Origin.Discarded = true
				if !v.Origin.Pure {
					f.writeState++
				}
				if v.Double && v.DoubleAutoMembers && !v.DoubleConfigured && strings.Contains(v.Name, ".") && f.caller == nil {
					f.recordCheck(event{op: "check", at: e.at, name: "inert", expr: v.Raw}, []*Value{v})
					continue
				}
			}
			if f.confineReceiverStateChange(e, v) {
				continue
			}
			if v.Origin == nil || (v.Origin.Unknown && (v.Origin.Summary == nil || v.Origin.Production)) {
				reason := "unresolved call"
				if strings.HasSuffix(v.Name, "!") {
					reason = "macro expansion"
				} else if v.Origin != nil {
					if v.Origin.Target != "" {
						reason = "opaque call body"
					} else if strings.Contains(v.Name, ".") {
						reason = "unresolved qualified call"
					}
				}
				reach := v.Deps
				if f.u.receiver != "" {
					touchesRecv := e.args[0].receiver == f.u.receiver || slices.ContainsFunc(e.args[0].args, func(a term) bool {
						return a.kind == "id" && a.raw == f.u.receiver
					})
					if touchesRecv {
						prefix := f.u.receiver + "."
						for _, k := range slices.Sorted(maps.Keys(f.vars)) {
							if strings.HasPrefix(k, prefix) {
								reach = append(reach, f.vars[k])
							}
						}
					}
				}
				f.test.callUnknownWithShape(reason, e.at, v.Origin, reach, f.callShape(v, e.args[0], true))
			}
			continue
		case "check":
			f.check(e)
			continue
		case "return":
			for _, x := range e.args {
				f.ret = append(f.ret, f.resolve(x))
			}
		case "throw":
			if len(e.args) > 0 {
				inst.guard = f.resolve(e.args[0])
			}
		case "if":
			inst.guard = f.resolve(e.args[0])
			if f.caller != nil {
				f.caller.Summary.Guards = append(f.caller.Summary.Guards, inst.guard)
			}
			left, right := f.branch(e.body, inst.guard, "", nil), f.branch(e.other, inst.guard, "", nil)
			inst.body, inst.other = left.steps, right.steps
			f.join(left, right)
		case "loop":
			inst.guard = f.resolve(e.args[0])
			if e.expr == "foreach" && inst.guard.Kind != "collection" && inst.guard.Type != "array" {
				// Without proven array/collection receiver evidence, .forEach
				// may be a user-defined method; preserve uncertainty.
				o := &Operation{Span: e.at, Name: "forEach", Arguments: []*Value{inst.guard}, Unknown: true}
				f.test.Operations = append(f.test.Operations, o)
				f.test.callUnknown("unverified forEach receiver", e.at, o, []*Value{inst.guard})
				continue
			}
			l := &Loop{Items: (e.expr == "items" || e.expr == "foreach") && !adapterFor(f.u.lang).rangeSingleVarIsKey, Collection: f.iteration(e, inst.guard), Span: e.at, Guard: inst.guard, Element: f.add(&Value{Span: e.at, Kind: "element", Raw: e.name, Deps: []*Value{inst.guard}})}
			l.Items = l.Items || l.Collection != nil
			inst.loop = l
			f.test.Loops = append(f.test.Loops, l)
			n := len(f.test.Checks)
			child := f.branch(e.body, inst.guard, e.name, l.Element)
			inst.body = child.steps
			l.Checks = f.test.Checks[n:]
			f.join(child, f)
			inst.unknown = e.variant != ""
		case "try", "defer":
			inst.body = f.branch(e.body, nil, "", nil).steps
			var caught *Value
			if e.op == "try" && e.expr != "" {
				caught = f.add(&Value{Span: e.at, Kind: "caught", Raw: e.expr})
				inst.guard = caught
			}
			inst.other = f.branch(e.other, nil, e.expr, caught).steps
			inst.cleanup = f.branch(e.cleanup, nil, "", nil).steps
			inst.catches = e.name == "catch"
			inst.unknown = e.variant != ""
		case "with_expected":
			checkIdx := len(f.test.Checks)
			f.check(event{op: "check", at: e.at, name: "throws", expr: e.expr, broadFailure: e.broadFailure, names: e.names})
			opStart := len(f.test.Operations)
			f.run(e.body)
			var mayFail []*Operation
			for _, op := range f.test.Operations[opStart:] {
				if !op.Total && !op.Pure && !op.MockSetup {
					mayFail = append(mayFail, op)
				}
			}
			if len(mayFail) >= 2 && checkIdx < len(f.test.Checks) {
				c := f.test.Checks[checkIdx]
				c.AmbiguousFailure = true
				sp := mayFail[1].Span
				c.CompetingFailure = &sp
				c.CompetingFailureLabel = mayFail[1].Name
			} else if len(mayFail) == 1 && checkIdx < len(f.test.Checks) {
				c := f.test.Checks[checkIdx]
				if c.BroadFailure && c.CompetingFailure == nil {
					if sp, label, ok := findCompetingInOperation(f.p, f.u, mayFail[0]); ok {
						c.CompetingFailure = &sp
						c.CompetingFailureLabel = label
					}
				}
			}
			continue
		case "with":
			expectedCount, unknownCount := 0, 0
			for _, item := range e.names {
				eff := item
				if fn, deferred := strings.CutPrefix(item, "call:"); deferred {
					eff = ""
					if entry, ok := f.p.pythonImportEntry(f.u.Path, fn); ok {
						eff = contextEffect(entry)
					}
				}
				switch eff {
				case fw.ExpectedFailure:
					expectedCount++
				case fw.ScopedState:
				default:
					unknownCount++
				}
			}
			if unknownCount > 0 || expectedCount > 1 {
				if expectedCount > 0 {
					f.check(event{op: "check", at: e.at, name: "throws", expr: e.expr})
				}
				f.test.constructUnknown("context manager", e.at)
				f.steps = append(f.steps, instruction{op: "unknown", at: e.at, unknown: true})
				f.run(e.body)
				continue
			}
			f.run(e.cleanup)
			if expectedCount == 0 {
				f.run(e.body)
				continue
			}
			if len(e.other) == 1 {
				f.check(e.other[0])
				continue
			}
			f.check(event{op: "check", at: e.at, name: "throws", expr: e.expr})
			f.run(e.body)
			continue
		case "unknown":
			f.test.constructUnknown(e.name, e.at)
			inst.unknown = true
		}
		f.steps = append(f.steps, inst)
		if strings.Contains(" return throw skip fail break continue ", " "+e.op+" ") {
			if f.caller == nil && idx+1 < len(events) {
				f.recordIdleChecks(events[idx+1:])
			}
			return
		}
	}
}

func (f *frame) recordIdleChecks(events []event) {
	for _, e := range events {
		if e.op == "check" && e.name != "inert" {
			e.idle = true
			f.check(e)
		}
		if len(e.body) > 0 {
			f.recordIdleChecks(e.body)
		}
		if len(e.other) > 0 {
			f.recordIdleChecks(e.other)
		}
	}
}

func (f *frame) callShape(v *Value, x term, discarded bool) *CallShape {
	shape := &CallShape{
		Result: "used",
	}
	if discarded {
		shape.Result = "discarded"
	}
	if v == nil {
		shape.Receiver = "none"
		return shape
	}
	if v.Origin != nil {
		shape.TargetResolved = v.Origin.Target != ""
		shape.CalleeTracked = v.Origin.Production || v.Origin.Summary != nil
	}
	recvName := x.receiver
	if recvName == "" {
		if i := strings.Index(v.Name, "->"); i > 0 {
			recvName = v.Name[:i]
		} else if i := strings.IndexByte(v.Name, '.'); i > 0 {
			recvName = v.Name[:i]
		} else if i := strings.Index(v.Name, "::"); i > 0 {
			recvName = v.Name[:i]
		}
	}
	if recvName == "" {
		shape.Receiver = "none"
		return shape
	}
	if rv := f.vars[recvName]; rv != nil {
		switch {
		case slices.Contains(f.test.Parameters, rv):
			shape.Receiver = "parameter"
		case rv.Kind == "collection" || rv.Kind == "object" || rv.Kind == "literal" ||
			(rv.Kind == "op" && rv.Name == "&") ||
			strings.HasPrefix(rv.Name, "new ") ||
			strings.HasSuffix(rv.Name, ".new") ||
			strings.HasSuffix(rv.Name, "::new") ||
			(rv.Origin != nil && (!rv.Origin.Unknown || rv.Origin.Production)):
			shape.Receiver = "local"
			if !shape.CalleeTracked && f.receiverTypeTracked(rv) {
				shape.CalleeTracked = true
			}
		case rv.Kind == "call" && f.receiverTypeTracked(rv):
			shape.Receiver = "local"
			shape.CalleeTracked = true
		default:
			shape.Receiver = "fixture"
		}
		return shape
	}
	if recvName == "self" || recvName == "this" {
		shape.Receiver = "fixture"
		return shape
	}
	if slices.Contains(f.u.params, recvName) {
		shape.Receiver = "parameter"
		return shape
	}
	shape.Receiver = "module"
	if !shape.CalleeTracked && f.p.resolve(f.u, recvName) != nil {
		shape.CalleeTracked = true
	}
	return shape
}

// confineReceiverStateChange records a resolved discarded production call on a
// locally constructed receiver as a receiver-scoped write effect instead of a
// declaration-wide unknown (RC05, D7/D8).
func (f *frame) confineReceiverStateChange(e event, v *Value) bool {
	if f.caller != nil || v == nil {
		return false
	}
	targetVal := v
	if (targetVal.Name == ".unwrap" || targetVal.Name == ".expect") && len(targetVal.Args) >= 1 && targetVal.Args[0] != nil {
		targetVal = targetVal.Args[0]
	}
	if targetVal.Origin == nil || targetVal.Origin.Target == "" || !targetVal.Origin.Production {
		return false
	}
	alias, _, ok := splitMemberCall(targetVal.Name)
	if !ok || alias == "" || f.invalid[alias] || f.reassigned[alias] {
		return false
	}
	rv := f.vars[alias]
	if rv == nil || rv.Unknown || rv.Killed || f.mocks[rv] != nil || slices.Contains(f.test.Parameters, rv) {
		return false
	}
	ctor := constructedTypeName(f.u.lang, rv)
	if ctor == "" {
		return false
	}
	// Record the write effect on the receiver and on any locally constructed
	// mutable argument passed to the call.
	targetVal.Origin.Effects = append(targetVal.Origin.Effects, &Effect{Span: e.at, Kind: "write", Subject: rv})
	for _, arg := range targetVal.Origin.Arguments {
		if arg != nil && !literal(arg) && arg != rv && constructedTypeName(f.u.lang, arg) != "" {
			targetVal.Origin.Effects = append(targetVal.Origin.Effects, &Effect{Span: e.at, Kind: "write", Subject: arg})
		}
	}
	// Advance the receiver binding while preserving its constructed type so
	// subsequent method calls still resolve and depend on this production write.
	next := f.add(&Value{
		Span:        e.at,
		Kind:        rv.Kind,
		Name:        rv.Name,
		Raw:         rv.Raw,
		Constructed: ctor,
		Origin:      targetVal.Origin,
		Deps:        []*Value{rv, targetVal},
	})
	f.vars[alias] = next
	clear(f.mocks)
	f.state++
	return true
}

func (f *frame) receiverTypeTracked(rv *Value) bool {
	if rv == nil {
		return false
	}
	if rv.Origin != nil && (rv.Origin.Production || rv.Origin.Summary != nil) {
		return true
	}
	name := strings.TrimPrefix(rv.Name, "new ")
	name = strings.TrimSuffix(name, ".new")
	name = strings.TrimSuffix(name, "::new")
	name = strings.TrimPrefix(name, "&")
	name = strings.TrimSuffix(name, "{}")
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	if f.p.resolve(f.u, name) != nil {
		return true
	}
	for _, u := range f.p.defs {
		if u != nil && (strings.HasPrefix(u.name, name+".") || strings.HasPrefix(u.name, name+"::") || strings.HasPrefix(u.name, "(*"+name+").") || strings.HasPrefix(u.name, "("+name+").")) {
			return true
		}
	}
	return false
}

// stableTargetID returns a byte-offset-free identity for a resolved unit that
// survives line shifts while distinguishing distinct same-named declarations
// in one file (by owner, scope, receiver, arity, and declaration order).
func (f *frame) stableTargetID(target *unit) string {
	if target == nil {
		return ""
	}
	base := target.Path + "#" + target.owner + "#" + target.scope + "#" + target.receiver + "#" + target.name + "/" + strconv.Itoa(len(target.params))
	if f == nil || f.p == nil {
		return base
	}
	ord := 1
	for _, u := range f.p.defs {
		if u == nil || u == target {
			continue
		}
		if u.Path == target.Path && u.owner == target.owner && u.scope == target.scope && u.receiver == target.receiver && u.name == target.name && len(u.params) == len(target.params) && u.Start < target.Start {
			ord++
		}
	}
	if ord > 1 {
		return base + "#" + strconv.Itoa(ord)
	}
	return base
}
