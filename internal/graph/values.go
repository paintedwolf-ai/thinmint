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
	doubleLog  []doubleChange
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
	doubles           doubleState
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
	if u.dynamicRows {
		t.declarationUnknown("dynamic rows", t.Span)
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
	t.routes(f.steps)
	for _, c := range t.Checks {
		if c.Variant == "assertion_count" {
			for _, r := range t.Regions {
				if r.Kind == "detached" {
					r.Settled = true
				}
			}
			break
		}
	}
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
	v := &Value{ValueSemantics: ValueSemantics{ShapeKind: x.shape, StdKind: x.stdKind, LookupKind: x.lookupKind, ApproxKind: x.approxKind}, MemberCall: x.memberCall, double: x.double, Span: x.at, Kind: x.kind, Raw: x.raw, Name: x.name, Type: x.typ, Constructed: x.ctorType, Awaited: x.awaited, Unknown: x.kind == ""}
	assignLiteralType(v, x.kind)
	for _, arg := range x.args {
		if f.budget < 0 {
			break
		}
		v.Args = append(v.Args, f.resolve(arg))
	}
	assignBinaryNumericType(v, x)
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
			v.Receiver = receiver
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
		if !ad.bareZeroArgCalls {
			if target := f.projectMethodTarget(&Value{Name: x.raw}); target != nil && !target.unknown {
				v.AlwaysTruthy = true
			}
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
		if !ad.bareZeroArgCalls && !slices.Contains(f.u.params, x.raw) && f.p.resolve(f.u, x.raw) != nil {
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
	if x.kind != "call" {
		if o, impure := makeAmbientScope(f.u.lang, f.u.Path, f.u.name, f.u.params, f.vars, f.p.files).evalNonCall(v, f.writeState); o != nil {
			f.test.Operations = append(f.test.Operations, o)
			f.steps = append(f.steps, instruction{at: v.Span, operation: o})
			if impure {
				clear(f.mocks)
				f.state++
			}
		}
	}
	if !v.Ambient && (v.Origin == nil || !v.Origin.Production) {
		for _, d := range v.Deps {
			if d != nil && d.Ambient {
				v.Ambient = true
				break
			}
		}
	}
	(valueClassifier{f}).classifyValueSemantics(v, x)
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
		(doubleTracker{f}).observeDoubles(v, o)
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
	target := f.callTarget(v)
	if target == nil {
		if canonical, ok := makeAmbientScope(f.u.lang, f.u.Path, f.u.name, f.u.params, f.vars, f.p.files).resolve(v); ok {
			pure, total := ambientSemantics(canonical, v)
			v.Ambient = true
			o.Target = "ambient:" + v.Name
			o.Pure = pure
			o.Total = total
			return
		}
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
	if target == nil {
		if callee := f.vars[v.Name]; callee != nil {
			v.Deps = append(v.Deps, callee)
		}
		assignUnresolvedBuiltinType(f, v)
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
	o.StableTarget = stableTargetID(f.p, target)
	o.Production = !target.test && !target.helper && !target.testOnly
	if target.returnsArray && v.Type == "" {
		v.Type = "array"
	}
	o.Membership = f.lookup(target, o)
	o.goResults = target.goResults
	o.FailureExits = target.failureExits
	o.FailureTypes = target.failureTypes
	o.AlwaysThrows = target.alwaysThrows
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
	child := &frame{analysis: f.analysis, u: target, vars: map[string]*Value{}, mocks: map[*Value]*Value{}, invalid: map[string]bool{}, reassigned: map[string]bool{}, configuredDoubles: map[string]bool{}, configuredMockOps: map[string]*Operation{}, caller: o, controls: f.controls, doubles: f.doubles}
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
	if plan != nil && plan.write != nil && plan.write.args[0].kind == "expression" {
		if recv := writeTargetReceiver(plan.write.args[0]); recv == "" || !isPlainContainer(child.vars[recv]) {
			plan = nil
		}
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
		if len(child.ret) == 1 && plan.guard < 0 && !valueMayDependOnAny(child.ret[0], v.Args, 0) {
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
		return allTotalExprs(t.args)
	case "expression":
		switch t.name {
		case "+", "-", "*", "==", "!=", "interpolate":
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
	(doubleTracker{f}).configureMockWrite(e)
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
		} else if x.kind == "expression" {
			if recv := writeTargetReceiver(x); recv != "" && isPlainContainer(f.vars[recv]) {
				target = f.vars[recv]
			}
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

func (f *frame) run(events []event) {
	for idx, e := range events {
		f.budget--
		if f.budget <= 0 {
			f.test.declarationUnknown("instruction budget", f.test.Span)
			return
		}
		if e.op != "region" && len(e.settleKeys) > 0 {
			settleDetachedSteps(f.steps, "goroutine", e.settleKeys)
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
		case "double":
			(doubleTracker{f}).scopeDouble(e)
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
							(checkRecorder{f}).check(c)
						}
						continue
					case fw.None:
						continue
					}
				}
			}
			v := f.resolve(e.args[0])
			if e.variant == "expected_failure" {
				continue
			}
			if v.Origin != nil && v.Span == e.args[0].at {
				v.Origin.Discarded = true
				if !v.Origin.Pure {
					f.writeState++
				}
				if v.Double && v.DoubleAutoMembers && !v.DoubleConfigured && strings.Contains(v.Name, ".") && f.caller == nil {
					(checkRecorder{f}).recordCheck(event{op: "check", at: e.at, name: "inert", expr: v.Raw}, []*Value{v})
					continue
				}
			}
			if (callConfinement{f}).confineReceiverStateChange(e, v) {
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
				f.test.callUnknownWithShape(reason, e.at, v.Origin, reach, (callConfinement{f}).callShape(v, e.args[0], true))
			}
			continue
		case "check":
			(checkRecorder{f}).check(e)
			continue
		case "return":
			for _, x := range e.args {
				f.ret = append(f.ret, f.resolve(x))
			}
		case "throw":
			switch e.variant {
			case "exception":
				inst.throwKind = throwException
			case "rethrow":
				inst.throwKind = throwRethrow
			}
			if len(e.args) > 0 {
				inst.guard = f.resolve(e.args[0])
			}
		case "if":
			inst.guard = f.resolve(e.args[0])
			if f.caller != nil {
				f.caller.Summary.Guards = append(f.caller.Summary.Guards, inst.guard)
			}
			cf := frameControlFlow{f}
			left, right := cf.branch(e.body, inst.guard, "", nil), cf.branch(e.other, inst.guard, "", nil)
			inst.body, inst.other = left.steps, right.steps
			cf.join(left, right)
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
			iterSource := inst.guard
			if e.expr == "items" {
				iterSource = SharedReferenceTarget(inst.guard)
			}
			l := &Loop{Items: e.expr == "items" || e.expr == "foreach", Collection: f.iteration(e, iterSource), Span: e.at, Guard: inst.guard, Element: f.add(&Value{Span: e.at, Kind: "element", Raw: e.name, Deps: []*Value{iterSource}})}
			l.Items = l.Items || l.Collection != nil
			inst.loop = l
			f.test.Loops = append(f.test.Loops, l)
			n, ops, changes := len(f.test.Checks), len(f.test.Operations), len(f.doubleLog)
			cf := frameControlFlow{f}
			child := cf.branch(e.body, inst.guard, e.name, l.Element)
			(doubleTracker{f}).repeatDoubles(ops, changes)
			inst.body = child.steps
			l.Checks = f.test.Checks[n:]
			cf.join(child, f)
			inst.unknown = e.variant != ""
		case "try", "defer":
			cf := frameControlFlow{f}
			inst.body = cf.branch(e.body, nil, "", nil).steps
			var caught *Value
			if e.op == "try" && e.expr != "" {
				caught = f.add(&Value{Span: e.at, Kind: "caught", Raw: e.expr})
				inst.guard = caught
			}
			inst.other = cf.branch(e.other, nil, e.expr, caught).steps
			inst.cleanup = cf.branch(e.cleanup, nil, "", nil).steps
			if e.name == "catch" {
				switch e.variant {
				case "all":
					inst.catchScope = catchAll
				case "exception":
					inst.catchScope = catchException
				case "assertion":
					inst.catchScope = catchAssertion
				default:
					inst.catchScope = catchNarrow
					inst.unknown = true
					f.test.constructUnknown("narrow exception handler", e.at)
				}
			}
		case "region":
			ops := len(f.test.Operations)
			child := (frameControlFlow{f}).branch(e.body, nil, "", nil)
			if e.expr != "expected_failure" {
				(doubleTracker{f}).deferDoubles(ops)
			} else if e.variant == "closure" {
				linkExpectedFailureClosureDeps(child.steps)
			}
			f.steps = append(f.steps, instruction{op: e.expr, expr: e.variant, at: e.at, body: child.steps, settleKeys: e.settleKeys, settledUnknown: e.settledUnknown})
			continue
		case "with_expected":
			stepStart := len(f.steps)
			(checkRecorder{f}).check(event{op: "check", at: e.at, name: "throws", expr: e.expr, variant: e.variant, names: e.names, expectedFailures: e.expectedFailures})
			f.run(e.body)
			bodySteps := slices.Clone(f.steps[stepStart:])
			f.steps = append(f.steps[:stepStart], instruction{op: "expected_failure", expr: "block", at: e.at, body: bodySteps})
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
					(checkRecorder{f}).check(event{op: "check", at: e.at, name: "throws", expr: e.expr})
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
				(checkRecorder{f}).check(e.other[0])
				continue
			}
			(checkRecorder{f}).check(event{op: "check", at: e.at, name: "throws", expr: e.expr})
			f.run(e.body)
			continue
		case "unknown":
			f.test.constructUnknown(e.name, e.at)
			inst.unknown = true
		}
		f.steps = append(f.steps, inst)
		if strings.Contains(" return throw skip fail break continue ", " "+e.op+" ") {
			if f.caller == nil && idx+1 < len(events) {
				(checkRecorder{f}).recordIdleChecks(events[idx+1:])
			}
			return
		}
	}
}
