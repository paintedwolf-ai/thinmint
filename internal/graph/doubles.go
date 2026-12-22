package graph

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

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
	if e.variant == "enter" {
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

// moduleBinding reports whether name still denotes the file's own import or
// definition in this frame.
func (f doubleTracker) moduleBinding(name string) bool {
	if slices.Contains(f.u.params, name) || f.reassigned[name] || f.invalid[name] {
		return false
	}
	v := f.vars[name]
	return v == nil || v.Kind == "id" && v.Raw == name && !v.Unknown
}

// calleePath names the storage a dotted name reads, and its member.
func (f doubleTracker) calleePath(name string) (path, attr string) {
	base, rest, dotted := strings.Cut(name, ".")
	attr = lastMemberSegment(name)
	if base == "" || strings.ContainsAny(name, "()[] ") || !f.moduleBinding(base) {
		return "", attr
	}
	if f.u.lang == "py" {
		if !dotted {
			return f.p.pythonModuleName(f.u.Path) + "." + name, attr
		}
		if target := f.p.files[f.u.Path].pyImports[base]; target != "" {
			return f.p.pythonAbsolute(f.u.Path, target) + "." + rest, attr
		}
		return "", attr
	}
	imported, isImport := f.p.files[f.u.Path].imports[base]
	switch {
	case !dotted && !isImport:
		return "local:" + f.u.Path + "\x00" + name, attr
	case !dotted:
		module, symbol, _ := strings.Cut(imported, "\x00")
		return "named:" + module + "\x00" + symbol, symbol
	case strings.HasSuffix(imported, "\x00*") && !strings.Contains(rest, "."):
		return strings.TrimSuffix(imported, "*") + rest, attr
	}
	return "", attr
}

func (f doubleTracker) webTarget(v *Value) doubleTarget {
	t := doubleTarget{object: v.Args[0].Raw}
	t.attr, _ = v.Args[1].StringValue()
	if t.attr == "" {
		return t
	}
	name := t.object + "." + t.attr
	if t.path, _ = f.calleePath(name); t.path != "" {
		t.unit = f.p.resolve(f.u, name)
	}
	return t
}

func (f doubleTracker) pythonTarget(v *Value) doubleTarget {
	var t doubleTarget
	switch form, _, _ := strings.Cut(v.double, ";"); {
	case form == doublePath && len(v.Args) > 0:
		spec, _ := v.Args[0].StringValue()
		if _, attr, ok := cutLast(spec); ok {
			t.path, t.attr = spec, attr
		}
	case form == doubleObject && len(v.Args) > 1:
		t.object = v.Args[0].Raw
		if t.attr, _ = v.Args[1].StringValue(); t.attr != "" {
			t.path, _ = f.calleePath(t.object + "." + t.attr)
		}
	}
	if t.path != "" {
		t.unit = f.p.pythonDefinition(f.u.Path, t.path)
	}
	return t
}

func sameDoubleTarget(a, b doubleTarget) certainty {
	if a.path != "" && a.path == b.path {
		return proven
	}
	if a.attr != "" && b.attr != "" && a.attr != b.attr {
		return never
	}
	return possible
}

// matchesCall compares the patched storage with the one the call read.
func (f doubleTracker) matchesCall(t doubleTarget, v *Value, o *Operation) certainty {
	if o.Target == "" || t.attr == "" {
		return possible
	}
	target := f.callTarget(v)
	path, attr := f.calleePath(v.Name)
	if path != "" && path == t.path {
		return proven
	}
	if target != nil {
		if owner, method := unitOwnerMethod(target); owner != "" {
			// Instances find the method on the class that defines it.
			if t.unit == target && (f.u.lang != "py" || f.importsModuleOf(t.path)) {
				return proven
			}
			if t.attr == method || t.attr == owner || t.unit == nil && t.attr[0] >= 'A' && t.attr[0] <= 'Z' {
				return possible
			}
			return never
		}
	}
	if f.u.lang == "py" {
		if t.attr != attr {
			if slices.Contains(strings.Split(path, "."), t.attr) {
				return possible
			}
			return never
		}
		if path == "" || t.path == "" {
			return possible
		}
		patched, read := f.p.pythonModuleFile(f.u.Path, t.path), f.p.pythonModuleFile(f.u.Path, path)
		if patched != "" && read != "" && patched != read {
			return never
		}
		return possible
	}
	if t.attr != attr || strings.HasPrefix(path, "local:") {
		return never
	}
	if t.unit != nil && target != nil && t.unit != target {
		return never
	}
	return possible
}

// importsModuleOf reports that this file imports a prefix of path by the same
// dotted name, so both reach one module object.
func (f doubleTracker) importsModuleOf(path string) bool {
	for _, target := range f.p.files[f.u.Path].pyImports {
		if target != "" && strings.HasPrefix(path, f.p.pythonAbsolute(f.u.Path, target)+".") {
			return true
		}
	}
	return false
}

// pythonModuleName follows __init__.py files, which define the package a
// module belongs to.
func (p *program) pythonModuleName(path string) string {
	name := strings.TrimSuffix(filepath.Base(path), ".py")
	pkg := p.pythonPackage(filepath.Dir(path))
	if name == "__init__" {
		return pkg
	}
	if pkg == "" {
		return name
	}
	return pkg + "." + name
}

func (p *program) pythonPackage(dir string) string {
	var parts []string
	for dir != "." && dir != "/" {
		if _, ok := p.files[filepath.ToSlash(filepath.Join(dir, "__init__.py"))]; !ok {
			break
		}
		parts = append([]string{filepath.Base(dir)}, parts...)
		dir = filepath.Dir(dir)
	}
	return strings.Join(parts, ".")
}

// pythonAbsolute rewrites a relative import against the importing package.
func (p *program) pythonAbsolute(path, target string) string {
	rest := strings.TrimLeft(target, ".")
	dots := len(target) - len(rest)
	if dots == 0 {
		return target
	}
	dir := filepath.Dir(path)
	for range dots - 1 {
		dir = filepath.Dir(dir)
	}
	if pkg := p.pythonPackage(dir); pkg != "" {
		return pkg + "." + rest
	}
	return "<" + filepath.ToSlash(dir) + ">." + rest
}

// pythonModuleFile finds the one tracked module holding a dotted binding.
// Import roots are unknown, so each ancestor directory of the importing file
// is a candidate and two matches settle nothing.
func (p *program) pythonModuleFile(from, path string) string {
	file, _ := p.pythonSplit(from, path)
	return file
}

func (p *program) pythonSplit(from, path string) (file, member string) {
	module := path
	for {
		parent, _, ok := cutLast(module)
		if !ok {
			return "", ""
		}
		module = parent
		found := map[string]bool{}
		rel := strings.ReplaceAll(module, ".", "/")
		for dir := filepath.Dir(from); ; dir = filepath.Dir(dir) {
			for _, root := range []string{dir, filepath.Join(dir, "src")} {
				for _, tail := range []string{rel + ".py", rel + "/__init__.py"} {
					candidate := filepath.ToSlash(filepath.Join(root, tail))
					if _, ok := p.files[candidate]; ok {
						found[candidate] = true
					}
				}
			}
			if dir == "." || dir == "/" {
				break
			}
		}
		if len(found) > 1 {
			return "", ""
		}
		for candidate := range found {
			return candidate, path[len(module)+1:]
		}
	}
}

func (p *program) pythonDefinition(from, path string) *unit {
	file, member := p.pythonSplit(from, path)
	if file == "" {
		return nil
	}
	if strings.Contains(member, ".") {
		return p.methods[file+"\x00"+member]
	}
	return p.defs[p.fileScope(file)+"\x00"+member]
}
