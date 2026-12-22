package graph

import (
	"slices"
	"strconv"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

// Constructor bindings link a particular local callable to its configuration.
// Avoid assuming arbitrary chains or extra keywords leave the response intact.
func (b *builder) mockAssignment(left, right *node, at Span) (event, bool) {
	if b.adapter.mockAssignment == nil || kind(left) != "identifier" || (kind(right) != "call_expression" && kind(right) != "call") {
		return event{}, false
	}
	fn := field(right, "function")
	args := children(field(right, "arguments"))
	if len(args) != 1 {
		return event{}, false
	}
	base, _, _ := strings.Cut(b.text(fn), ".")
	if b.shadow[base] {
		return event{}, false
	}
	return b.adapter.mockAssignment(b, left, right, fn, args, at)
}

func (f *frame) setupMock(e event) {
	if e.op == "double" {
		(doubleTracker{f}).scopeDouble(e)
		return
	}
	f.state++
	if !e.declare {
		(doubleTracker{f}).configureSpy(e.name, []string{doubleSet})
	}
	if len(e.args) != 1 {
		delete(f.mocks, f.vars[e.name])
		f.test.constructUnknown("unsupported mock arguments", e.at)
		return
	}
	arg := f.resolve(e.args[0])
	v := &Value{Span: e.at, Kind: "call", Name: e.name, Raw: e.name, Args: []*Value{arg}, Deps: []*Value{arg}}
	o := &Operation{Span: e.at, Name: e.name, MockSetup: true, Arguments: v.Args, Results: []*Value{v}, AsyncResponse: e.variant == "mockResolvedValue"}
	v.Origin = o
	// Keep the configuration attached to the receiver through aliases.
	receiver := f.vars[e.name]
	if e.declare || receiver == nil {
		receiver = v
		f.vars[e.name] = v
	}
	if !receiver.Unknown {
		f.mocks[receiver] = v
	}
	f.add(v)
	f.test.Operations = append(f.test.Operations, o)
	f.steps = append(f.steps, instruction{at: e.at, operation: o})
}

func hasSpecKeyword(args []*Value) bool {
	for _, a := range args {
		raw := strings.TrimSpace(a.Raw)
		if strings.HasPrefix(raw, "spec=") || strings.HasPrefix(raw, "spec ") ||
			strings.HasPrefix(raw, "spec_set=") || strings.HasPrefix(raw, "spec_set ") {
			return true
		}
	}
	return false
}

func hasDoubleConfigKeyword(args []*Value) bool {
	for _, a := range args {
		raw := strings.TrimSpace(a.Raw)
		if strings.HasPrefix(raw, "return_value=") || strings.HasPrefix(raw, "return_value ") ||
			strings.HasPrefix(raw, "side_effect=") || strings.HasPrefix(raw, "side_effect ") {
			return true
		}
	}
	return false
}

func hasDoubleAttrKeyword(args []*Value, name string) bool {
	if name == "" {
		return false
	}
	for _, a := range args {
		raw := strings.TrimSpace(a.Raw)
		if strings.HasPrefix(raw, name+"=") || strings.HasPrefix(raw, name+" ") {
			return true
		}
	}
	return false
}

func isPythonMockIntrospection(name string) bool {
	switch name {
	case "call_count", "called", "call_args", "call_args_list", "mock_calls", "method_calls", "await_count", "await_args", "await_args_list":
		return true
	}
	return false
}

func stripGenerics(name string) string {
	if i := strings.IndexByte(name, '<'); i >= 0 {
		return name[:i]
	}
	return name
}

func lastMemberSegment(name string) string {
	for _, sep := range []string{"->", "::", "."} {
		if i := strings.LastIndex(name, sep); i >= 0 {
			name = name[i+len(sep):]
		}
	}
	return stripGenerics(name)
}

func (f *frame) resolveDoubleCall(v *Value, o *Operation) bool {
	if (doubleTracker{f}).doubleOperation(v, o) {
		return true
	}
	mod := f.p.files[f.u.Path]
	switch f.u.lang {
	case "py":
		base, _, _ := strings.Cut(v.Name, ".")
		if f.vars[base] != nil || f.p.resolve(f.u, v.Name) != nil {
			break
		}
		if entry, ok := f.p.pythonImportEntry(f.u.Path, v.Name); ok {
			switch entry.Effect {
			case fw.Double:
				v.Double = true
				v.DoubleConfigured = hasDoubleConfigKeyword(v.Args)
				v.DoubleAutoMembers = entry.AutoMembers && !hasSpecKeyword(v.Args)
				o.MockSetup = true
				o.Target = "double:" + v.Name
				return true
			case fw.Wildcard:
				v.Wildcard = true
				o.Pure = true
				o.Target = "wildcard:" + v.Name
				return true
			case fw.ScopedState:
				o.Target = "scoped_state:" + v.Name
				return true
			}
		}
	case "js", "ts", "tsx":
		base, method, hasDot := strings.Cut(v.Name, ".")
		if hasDot && f.vars[base] == nil {
			if base == "expect" {
				if t, _, ok := f.p.fw.Role(f.u.lang, "expect"); ok {
					if e, listed := t.Names[method]; listed && e.Effect == fw.Wildcard {
						v.Wildcard = true
						o.Pure = true
						o.Target = "wildcard:" + v.Name
						return true
					}
				}
			}
			if _, _, e, ok := f.p.fw.Name(f.u.lang, fw.Global, base, method); ok && e.Effect == fw.Double {
				v.Double = true
				v.DoubleAutoMembers = e.AutoMembers
				o.MockSetup = true
				o.Target = "double:" + v.Name
				return true
			}
			if imp := mod.imports[base]; imp != "" {
				if _, _, e, ok := f.p.fw.Name(f.u.lang, fw.Import, imp, method); ok && e.Effect == fw.Double {
					v.Double = true
					v.DoubleAutoMembers = e.AutoMembers
					o.MockSetup = true
					o.Target = "double:" + v.Name
					return true
				}
			}
		}
	case "java", "kt":
		if strings.Contains(mod.framework, "mockito") {
			method := lastMemberSegment(v.Name)
			if t, _, ok := f.p.fw.Bound(f.u.lang, fw.Import, "org.mockito.Mockito"); ok {
				if e, listed := t.Names[method]; listed {
					switch e.Effect {
					case fw.Double:
						v.Double = true
						v.DoubleAutoMembers = e.AutoMembers
						o.MockSetup = true
						o.Target = "double:" + method
						return true
					case fw.Wildcard:
						v.Wildcard = true
						o.Pure = true
						o.Target = "wildcard:" + method
						return true
					}
				}
			}
		}
	case "cs":
		if strings.Contains(mod.framework, "moq") {
			if t, _, ok := f.p.fw.Bound(f.u.lang, fw.Import, "Moq"); ok {
				if ctor, isNew := strings.CutPrefix(v.Name, "new "); isNew {
					base := stripGenerics(ctor)
					if e, listed := t.Names[base]; listed && e.Effect == fw.Double {
						v.Double = true
						v.DoubleAutoMembers = e.AutoMembers
						o.MockSetup = true
						o.Target = "double:" + base
						return true
					}
				}
				method := lastMemberSegment(v.Name)
				if e, listed := t.Names[method]; listed && e.Effect == fw.Wildcard {
					v.Wildcard = true
					o.Pure = true
					o.Target = "wildcard:" + method
					return true
				}
			}
		}
	case "rb":
		if strings.Contains(mod.framework, "rspec") {
			if t, _, ok := f.p.fw.Bound(f.u.lang, fw.Global, "RSpec"); ok {
				if e, listed := t.Names[v.Name]; listed {
					switch e.Effect {
					case fw.Double:
						v.Double = true
						v.DoubleAutoMembers = e.AutoMembers
						o.MockSetup = true
						o.Target = "double:" + v.Name
						return true
					case fw.Wildcard:
						v.Wildcard = true
						o.Pure = true
						o.Target = "wildcard:" + v.Name
						return true
					}
				}
			}
		}
		if strings.Contains(mod.framework, "minitest") {
			if v.Name == "Minitest::Mock.new" || v.Name == "MiniTest::Mock.new" {
				v.Double = true
				o.MockSetup = true
				o.Target = "double:Minitest::Mock"
				return true
			}
		}
	case "php":
		if strings.Contains(mod.framework, "phpunit") {
			method := lastMemberSegment(v.Name)
			if t, _, ok := f.p.fw.Bound(f.u.lang, fw.Receiver, "$this"); ok {
				if e, listed := t.Names[method]; listed {
					switch e.Effect {
					case fw.Double:
						v.Double = true
						v.DoubleAutoMembers = e.AutoMembers
						o.MockSetup = true
						o.Target = "double:" + method
						return true
					case fw.Wildcard:
						v.Wildcard = true
						o.Pure = true
						o.Target = "wildcard:" + method
						return true
					}
				}
			}
		}
	case "cpp":
		if strings.Contains(mod.framework, "gmock") {
			method := lastMemberSegment(v.Name)
			if t, _, ok := f.p.fw.Bound(f.u.lang, fw.Import, "gmock/gmock.h"); ok {
				if e, listed := t.Names[method]; listed && e.Effect == fw.Wildcard {
					v.Wildcard = true
					o.Pure = true
					o.Target = "wildcard:" + method
					return true
				}
			}
		}
	}
	if recv := f.vars[v.Name]; recv != nil && recv.Double {
		o.Target = "double:" + v.Name
		configured := recv.DoubleConfigured || f.configuredDoubles[v.Name]
		if cfg := f.configuredMockOps[v.Name]; cfg != nil {
			o.Configuration = cfg
		}
		v.DoubleConfigured = configured
		v.Double = recv.DoubleAutoMembers && !configured
		v.DoubleAutoMembers = recv.DoubleAutoMembers && !configured
		return true
	}
	if base, method, hasDot := strings.Cut(v.Name, "."); hasDot {
		if recv := f.vars[base]; recv != nil {
			if recv.Double && recv.DoubleAutoMembers {
				o.Target = "double:" + v.Name
				configured := f.configuredDoubles[v.Name] || f.configuredDoubles[base] || hasDoubleAttrKeyword(recv.Args, method)
				if cfg := f.configuredMockOps[v.Name]; cfg != nil {
					o.Configuration = cfg
				} else if cfg := f.configuredMockOps[base]; cfg != nil {
					o.Configuration = cfg
				}
				v.DoubleConfigured = configured
				v.Double = true
				v.DoubleAutoMembers = !configured
				return true
			}
			for _, p := range recv.Args {
				if p.Kind == "pair" && p.Name == method && len(p.Args) == 2 && p.Args[1].Double {
					o.Target = "double:" + v.Name
					v.Double = p.Args[1].DoubleAutoMembers
					v.DoubleAutoMembers = p.Args[1].DoubleAutoMembers
					return true
				}
			}
		}
	}
	return false
}

func (f *frame) resolveWildcardValue(v *Value) {
	mod := f.p.files[f.u.Path]
	switch f.u.lang {
	case "py":
		base, _, _ := strings.Cut(v.Raw, ".")
		if f.vars[base] != nil {
			return
		}
		if entry, ok := f.p.pythonImportEntry(f.u.Path, v.Raw); ok && entry.Effect == fw.Wildcard {
			v.Wildcard = true
		}
	case "rb":
		if strings.Contains(mod.framework, "rspec") && f.vars[v.Raw] == nil {
			if t, _, ok := f.p.fw.Bound(f.u.lang, fw.Global, "RSpec"); ok {
				if e, listed := t.Names[v.Raw]; listed && e.Effect == fw.Wildcard {
					v.Wildcard = true
				}
			}
		}
	case "cpp":
		if strings.Contains(mod.framework, "gmock") {
			name := lastMemberSegment(v.Raw)
			if t, _, ok := f.p.fw.Bound(f.u.lang, fw.Import, "gmock/gmock.h"); ok {
				if e, listed := t.Names[name]; listed && e.Effect == fw.Wildcard {
					v.Wildcard = true
				}
			}
		}
	}
}

func isValueCheckKind(kind string) bool {
	switch kind {
	case "equal", "identity", "subset", "contains", "pattern", "allclose", "array_equal", "numpy_equal":
		return true
	}
	return false
}

// Replacement steps are parsed from a double's own call syntax. The frame
// applies them in execution order. A trailing "?" step means the installed
// callable may reach the original implementation.
const (
	doublePath    = "path"   // the target is one dotted import path
	doubleObject  = "object" // the target is an object and a member name
	doubleSpy     = "spy"    // installs a wrapper that calls through
	doubleSet     = "set"    // every later call uses the double
	doubleSetAny  = "set?"
	doubleOnce    = "once" // the next call uses the double
	doubleOnceAny = "once?"
	doubleStart   = "start"   // a held patcher becomes active
	doubleStop    = "stop"    // a patcher or spy restores the original
	doubleKeep    = "keep"    // behavior is unchanged
	doubleReset   = "unknown" // behavior afterwards depends on the runner version
)

func joinSteps(steps ...string) string { return strings.Join(steps, ";") }

// callFree reports that evaluating a function literal's body cannot invoke
// another function, so it cannot delegate to what it replaces.
func callFree(n *node) bool {
	free := true
	traverse(n, func(c *node) bool {
		switch kind(c) {
		case "call", "call_expression", "new_expression", "await", "await_expression", "yield", "yield_expression":
			free = false
		}
		return free
	})
	return free
}

// certainty orders what the lowered execution proves about a replacement.
type certainty uint8

const (
	never certainty = iota
	possible
	proven
)

// doubleTarget is the storage a patch overwrites. A call is replaced only
// when it reads its callee from that storage, not merely from the same
// definition.
type doubleTarget struct {
	path   string // the binding, empty when unresolved
	attr   string // the member name, empty when dynamic
	object string // source text of the patched object
	unit   *unit
}

type doubleSlot struct {
	op        *Operation
	value     *Value
	target    doubleTarget
	owner     string // the monkeypatch handle that undoes this patch
	installed certainty
	replaces  certainty
	held      bool // a patcher that has not been started
	started   bool
	once      int
	onceAt    int
	onceSure  bool
	mark      int
}

type doubleChange struct {
	slot doubleSlot
	at   int
}

// doubleState belongs to one frame. The shared log records changes made in
// branches, handlers and callees. A frame that did not run them in sequence
// knows only that they may have happened.
type doubleState struct {
	slots []doubleSlot
	seen  int
	// attempts holds the log length at each open block whose manager may
	// discard an exception.
	attempts []int
}

// doubleTracker follows patches through a frame's execution order.
type doubleTracker struct{ *frame }

func (f doubleTracker) syncDoubles() {
	for _, change := range f.doubleLog[min(f.doubles.seen, len(f.doubleLog)):] {
		i := slices.IndexFunc(f.doubles.slots, func(s doubleSlot) bool { return s.op == change.slot.op })
		s := change.slot
		if i >= 0 {
			s = f.doubles.slots[i]
		}
		s.installed, s.replaces, s.held, s.onceSure = possible, possible, false, false
		f.storeDouble(i, s)
	}
	f.doubles.seen = len(f.doubleLog)
}

// Branches copy the frame, so a stored slot must not write through the slice
// an enclosing frame still holds.
func (f doubleTracker) storeDouble(i int, s doubleSlot) {
	f.doubles.slots = slices.Clone(f.doubles.slots)
	if i < 0 {
		f.doubles.slots = append(f.doubles.slots, s)
	} else {
		f.doubles.slots[i] = s
	}
}

func (f doubleTracker) changeDouble(i int, s doubleSlot) {
	f.syncDoubles()
	f.storeDouble(i, s)
	f.doubleLog = append(f.doubleLog, doubleChange{s, len(f.test.Operations)})
	f.doubles.seen = len(f.doubleLog)
}

func (f doubleTracker) changeDoubles(match func(doubleSlot) bool, change func(*doubleSlot)) {
	f.syncDoubles()
	for i, s := range f.doubles.slots {
		if match(s) {
			change(&s)
			f.changeDouble(i, s)
		}
	}
}

// apply advances a slot through the steps its configuration calls perform.
func (s *doubleSlot) apply(steps []string, at int) {
	for _, step := range steps {
		switch step {
		case doubleSet:
			s.replaces, s.once = proven, 0
		case doubleSetAny:
			s.replaces, s.once = possible, 0
		case doubleOnce, doubleOnceAny:
			s.onceSure = step == doubleOnce && (s.once == 0 || s.onceSure)
			s.once++
			s.onceAt = at
		case doubleStart:
			s.installed, s.held, s.started = proven, false, true
		case doubleStop:
			s.installed, s.held = never, false
		case doubleReset:
			s.replaces, s.onceSure = possible, false
			s.once = 0
		}
	}
}

func (f doubleTracker) registerDouble(v *Value, o *Operation, slot doubleSlot) {
	f.syncDoubles()
	o.Patch = true
	slot.op, slot.value, slot.mark = o, v, len(f.doubleLog)
	if slot.target.unit != nil {
		o.PatchTarget = slot.target.unit.Path + ":" + strconv.Itoa(slot.target.unit.Start)
	}
	f.changeDouble(-1, slot)
}

// doubleOperation interprets calls on a mocking API. Control calls keep the
// completeness they would have as unresolved calls.
func (f doubleTracker) doubleOperation(v *Value, o *Operation) (resolved bool) {
	o.WithinProduction = f.caller != nil && (f.caller.Production || f.caller.WithinProduction)
	switch f.u.lang {
	case "py":
		return f.pythonDouble(v, o)
	case "js", "ts", "tsx":
		return f.webDouble(v, o)
	}
	return false
}

func (f doubleTracker) resolvePatch(v *Value, o *Operation) bool {
	if o.PatchTarget == "" {
		return false
	}
	o.MockSetup = true
	o.Target = "patch:" + v.Name
	return true
}

func (f doubleTracker) webDouble(v *Value, o *Operation) bool {
	base, method, ok := cutLast(v.Name)
	if !ok {
		return false
	}
	steps := strings.Split(v.double, ";")
	if (base == "jest" || base == "vi") && f.vars[base] == nil && f.p.files[f.u.Path].imports[base] == "" {
		switch {
		case method == "spyOn" && len(v.Args) >= 2 && steps[0] == doubleSpy:
			slot := doubleSlot{target: f.webTarget(v), installed: proven}
			f.syncDoubles()
			for _, prior := range f.doubles.slots {
				// Spying on an existing mock returns that mock.
				same := min(sameDoubleTarget(prior.target, slot.target), prior.installed)
				if same == proven {
					slot.replaces, slot.once, slot.onceAt, slot.onceSure = prior.replaces, prior.once, prior.onceAt, prior.onceSure
				} else if same == possible && (prior.replaces != never || prior.once > 0) {
					slot.replaces = max(slot.replaces, possible)
				}
			}
			slot.apply(steps[1:], len(f.test.Operations))
			f.registerDouble(v, o, slot)
			return f.resolvePatch(v, o)
		case method == "restoreAllMocks":
			o.doubleControl = true
			f.changeDoubles(func(doubleSlot) bool { return true }, func(s *doubleSlot) { s.installed = never })
		case method == "resetAllMocks":
			o.doubleControl = true
			f.changeDoubles(func(doubleSlot) bool { return true }, func(s *doubleSlot) { s.apply([]string{doubleReset}, 0) })
		}
		return false
	}
	if v.double != "" {
		o.doubleControl = f.configureSpy(base, steps)
	}
	return false
}

// configureSpy applies a configuration call to the spy that name holds, or to
// the spied member it spells.
func (f doubleTracker) configureSpy(name string, steps []string) bool {
	f.syncDoubles()
	held := f.vars[name]
	path, _ := f.calleePath(name)
	i := slices.IndexFunc(f.doubles.slots, func(s doubleSlot) bool {
		return held != nil && s.value == held || path != "" && s.target.path == path
	})
	if i < 0 {
		return false
	}
	slot := f.doubles.slots[i]
	f.changeDoubles(func(s doubleSlot) bool {
		return s.op != slot.op && sameDoubleTarget(s.target, slot.target) != never
	}, func(s *doubleSlot) {
		s.installed, s.replaces, s.onceSure = min(s.installed, possible), possible, false
	})
	slot.apply(steps, len(f.test.Operations))
	f.changeDouble(i, slot)
	return true
}

func (f doubleTracker) pythonDouble(v *Value, o *Operation) bool {
	base, method, member := cutLast(v.Name)
	root, _, _ := strings.Cut(v.Name, ".")
	if f.vars[root] == nil && f.p.resolve(f.u, v.Name) == nil {
		if e, ok := f.p.pythonImportEntry(f.u.Path, v.Name); ok && e.Effect == fw.Replacement {
			slot := doubleSlot{target: f.pythonTarget(v), replaces: possible, held: true}
			if steps := strings.Split(v.double, ";"); len(steps) > 1 {
				slot.apply(steps[1:], 0)
			}
			f.registerDouble(v, o, slot)
			if !f.resolvePatch(v, o) {
				o.Target = "scoped_state:" + v.Name
			}
			return true
		}
		if e, ok := f.p.pythonImportEntry(f.u.Path, base); ok && e.Effect == fw.Replacement && method == "stopall" {
			o.doubleControl = true
			f.changeDoubles(func(s doubleSlot) bool { return s.started }, func(s *doubleSlot) { s.installed = never })
			return false
		}
	}
	if !member {
		return false
	}
	if owner := f.monkeypatchOwner(base); owner != "" {
		switch method {
		case "setattr":
			slot := doubleSlot{target: f.pythonTarget(v), owner: owner, installed: proven, replaces: possible}
			if steps := strings.Split(v.double, ";"); len(steps) > 1 {
				slot.apply(steps[1:], 0)
			}
			f.registerDouble(v, o, slot)
			return f.resolvePatch(v, o)
		case "undo":
			o.doubleControl = true
			f.changeDoubles(func(s doubleSlot) bool { return s.owner == owner }, func(s *doubleSlot) { s.installed = never })
		case "context", "setenv", "delenv", "setitem", "delitem", "delattr", "syspath_prepend", "chdir":
			o.doubleControl = true
		}
		return false
	}
	if held := f.vars[base]; held != nil && (method == doubleStart || method == doubleStop) {
		f.changeDoubles(func(s doubleSlot) bool { return s.value == held }, func(s *doubleSlot) {
			s.apply([]string{method}, 0)
			o.doubleControl = true
		})
	}
	return false
}

// monkeypatchOwner identifies the pytest fixture or a context opened on it.
func (f doubleTracker) monkeypatchOwner(name string) string {
	held := f.vars[name]
	if name == "monkeypatch" && slices.Contains(f.u.params, name) && (held == nil || held.Kind == "id" && held.Raw == name && !held.Unknown) {
		return name
	}
	if held != nil && held.Kind == "call" {
		if base, method, ok := cutLast(held.Name); ok && method == "context" && base != name && f.monkeypatchOwner(base) != "" {
			return contextOwner(held.Span)
		}
	}
	return ""
}

func contextOwner(at Span) string { return "context:" + strconv.Itoa(at.Start) }

// scopeDouble brackets the block or decorated body in which a patch holds.
func (f doubleTracker) scopeDouble(e event) {
	switch e.variant {
	case "attempt":
		f.syncDoubles()
		f.doubles.attempts = append(slices.Clone(f.doubles.attempts), len(f.doubleLog))
		return
	case "attempted":
		// Any statement in the block may not have run.
		last := len(f.doubles.attempts) - 1
		f.doubles.seen = min(f.doubles.seen, f.doubles.attempts[last])
		f.doubles.attempts = f.doubles.attempts[:last]
		f.syncDoubles()
		return
	case "enter":
		f.changeDoubles(func(s doubleSlot) bool { return s.held && s.op.Span == e.at }, func(s *doubleSlot) {
			s.installed, s.held = proven, false
		})
		return
	}
	f.syncDoubles()
	for i := len(f.doubles.slots) - 1; i >= 0; i-- {
		s := f.doubles.slots[i]
		if s.owner == contextOwner(e.at) || s.op.Span == e.at && s.installed != never {
			balanced := s.owner == "" && !slices.ContainsFunc(f.doubleLog[s.mark:], func(c doubleChange) bool { return c.slot.op != s.op })
			s.installed = never
			f.changeDouble(i, s)
			if balanced {
				// A block that restores what it installed leaves no trace.
				f.doubleLog = f.doubleLog[:s.mark]
				f.doubles.seen = s.mark
			}
		}
	}
}

// leaveDoubles closes the blocks that a return, throw or jump leaves early.
// Their closing events follow it in rest, after statements that never run.
func (f doubleTracker) leaveDoubles(rest []event) {
	skipped := 0
	for _, e := range rest {
		if e.op != "double" || e.variant == "enter" {
			continue
		}
		if e.variant == "attempt" {
			skipped++
		} else if e.variant == "attempted" && skipped > 0 {
			skipped--
		} else {
			f.scopeDouble(e)
		}
	}
}

// configureMockWrite handles assignments such as mock.side_effect = value.
func (f doubleTracker) configureMockWrite(e event) {
	x := e.args[0]
	if f.u.lang != "py" || x.kind != "member" {
		return
	}
	recv := strings.TrimSuffix(x.raw, "."+x.name)
	path, _ := f.calleePath(x.raw)
	f.changeDoubles(func(s doubleSlot) bool { return path != "" && s.target.path == path }, func(s *doubleSlot) {
		s.installed = min(s.installed, possible)
	})
	if x.name != "side_effect" && x.name != "_mock_wraps" || len(e.args) < 2 {
		return
	}
	switch e.args[1].kind {
	case "number", "text", "bool", "null", "collection":
		return
	}
	held := f.vars[recv]
	known := held != nil && slices.ContainsFunc(f.doubles.slots, func(s doubleSlot) bool { return s.value == held })
	f.changeDoubles(func(s doubleSlot) bool { return !known || s.value == held }, func(s *doubleSlot) {
		s.replaces = min(s.replaces, possible)
	})
}

// observeDoubles records which patches a completed call ran under, then
// weakens those it may have changed.
func (f doubleTracker) observeDoubles(v *Value, o *Operation) {
	f.syncDoubles()
	if len(f.doubles.slots) == 0 || o.Patch || o.doubleControl || strings.HasPrefix(o.Target, "double:") || strings.HasPrefix(o.Target, "mock:") {
		return
	}
	covered := false
	for i := len(f.doubles.slots) - 1; i >= 0; i-- {
		s := f.doubles.slots[i]
		present := min(f.matchesCall(s.target, v, o), f.installation(s))
		if present == never {
			continue
		}
		effect := s.replaces
		if s.once > 0 && effect != proven {
			effect = possible
			if s.onceSure && f.undisturbed(s, o) {
				effect = proven
			}
			s.once--
			s.onceSure = s.onceSure && present == proven
			s.onceAt = len(f.test.Operations)
			f.changeDouble(i, s)
		}
		result := min(present, effect)
		if covered {
			result = min(result, possible)
		}
		covered = true
		if result != never {
			o.noteDouble(s.op, result)
		}
	}
	if o.Unknown {
		f.escapeDoubles(v)
	}
}

func (o *Operation) noteDouble(patch *Operation, c certainty) {
	if o.doubles == nil {
		o.doubles = map[*Operation]certainty{}
	}
	o.doubles[patch] = c
}

// A patcher bound to a local name and never used is known to be inactive.
func (f doubleTracker) installation(s doubleSlot) certainty {
	if !s.held {
		return s.installed
	}
	if s.value.Used || f.test.Widest() > VariableExtent {
		return possible
	}
	for _, v := range f.vars {
		if v == s.value {
			return never
		}
	}
	return possible
}

// undisturbed reports that nothing between the configuration and this call
// could have consumed a one-shot result.
func (f doubleTracker) undisturbed(s doubleSlot, call *Operation) bool {
	for _, o := range f.test.Operations[min(s.onceAt, len(f.test.Operations)):] {
		if o == call {
			return true
		}
		if !o.Pure && !o.Patch && !o.MockSetup {
			return false
		}
	}
	return true
}

// escapeDoubles weakens patches whose controls or target object an
// unresolved call receives.
func (f doubleTracker) escapeDoubles(v *Value) {
	if f.u.lang == "py" && v.Name == "self.addCleanup" {
		return
	}
	reach := slices.Clone(v.Args)
	if v.Receiver != nil {
		reach = append(reach, v.Receiver)
	}
	f.changeDoubles(func(s doubleSlot) bool {
		return slices.ContainsFunc(reach, func(a *Value) bool {
			if a == nil {
				return false
			}
			return a == s.value || slices.Contains(a.Args, s.value) || a.Raw != "" && (a.Raw == s.target.object || a.Raw == s.owner)
		})
	}, func(s *doubleSlot) {
		s.installed, s.replaces = possible, possible
		s.held, s.onceSure = false, false
	})
}

// A later iteration can run an earlier call after a change made further down
// the body.
func (f doubleTracker) repeatDoubles(firstOp, firstChange int) {
	for _, change := range f.doubleLog[min(firstChange, len(f.doubleLog)):] {
		attr := change.slot.target.attr
		for _, o := range f.test.Operations[firstOp:min(change.at, len(f.test.Operations))] {
			if !o.Patch && (attr == "" || o.Target == "" || lastMemberSegment(o.Name) == attr) {
				o.noteDouble(change.slot.op, possible)
			}
		}
	}
}

// deferDoubles marks calls whose execution time is not the lexical position.
func (f doubleTracker) deferDoubles(firstOp int) {
	for _, o := range f.test.Operations[firstOp:] {
		o.doublesDeferred = true
	}
}

// Replaces reports whether patch installed a double, proved never to reach
// the original, in the binding call reads its callee from.
func Replaces(patch, call *Operation) (replaced, known bool) {
	if patch == nil || call == nil {
		return false, false
	}
	if patch == call {
		return false, true
	}
	if !patch.Patch {
		return false, !patch.Unknown || patch.doubleControl
	}
	if call.doublesDeferred {
		return false, false
	}
	switch call.doubles[patch] {
	case proven:
		return true, true
	case possible:
		return false, false
	}
	return false, true
}

func cutLast(name string) (base, member string, ok bool) {
	i := strings.LastIndexByte(name, '.')
	if i <= 0 || i+1 >= len(name) {
		return name, "", false
	}
	return name[:i], name[i+1:], true
}
