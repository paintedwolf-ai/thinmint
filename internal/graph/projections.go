package graph

import (
	"slices"
	"strings"
)

// ProjectionBase follows only the selected receiver. The index expression
// may depend on a different operation and is not itself projected.
func ProjectionBase(v *Value) *Value {
	if v == nil || v.Unknown || v.Killed {
		return nil
	}
	if v.Kind == "member" && len(v.Args) == 1 || v.Kind == "expression" && v.ShapeKind == IndexAccess && v.Name == "index" && len(v.Args) == 2 {
		return v.Args[0]
	}
	return nil
}

// MessageOf recognizes projections on the same binding, not similarly
// spelled expressions from other invocations.
func MessageOf(v, source *Value) bool {
	if ad := adapterForPath(v.Path); ad != nil {
		return ad.messageOf(v, source)
	}
	return false
}

// SameView requires the same conversion, binding and effect epoch.
func SameView(x, y *Value) bool {
	return x == y || x.textView && y.textView && x.epoch == y.epoch && x.Args[0] == y.Args[0] && !x.Args[0].Unknown
}

// NullableLookup reports whether v is a proven standard nullable lookup
// (for example Python dict.get on a mapping receiver or a DOM query on an
// unshadowed document or DOM element). Unresolved receivers and custom
// user-defined methods abstain.
func NullableLookup(v *Value) bool {
	if v == nil || v.Kind != "call" || v.Origin == nil || len(v.Args) != 1 {
		return false
	}
	if v.Origin.Target != "" && !strings.HasPrefix(v.Origin.Target, "ambient:") {
		return false
	}
	if _, ok := v.Args[0].StringValue(); !ok {
		return false
	}
	return v.LookupKind == LookupNullable
}

// SizeOf models proven standard size projections, keeping the original binding.
// Builtin size functions (when unshadowed) and member/method size projections
// on receivers with positive standard collection/text identity return the
// underlying binding. Custom methods and unresolved receivers return nil.
func SizeOf(v *Value) *Value {
	if v == nil || v.Unknown || v.Origin != nil && v.Origin.Target != "" {
		return nil
	}
	if v.SizeKind != SizeStandard {
		return nil
	}
	if ad := adapterForPath(v.Path); ad != nil {
		return ad.sizeOf(v)
	}
	return nil
}

// valueClassifier binds builtin shadowing, lookup, and standard size projection
// semantics onto lowered values within one frame.
type valueClassifier struct {
	f *frame
}

func (vc valueClassifier) isShadowedIdent(name string) bool {
	if name == "" {
		return false
	}
	f := vc.f
	if ad := adapterFor(f.u.lang); ad != nil && ad.isBuiltinShadowed != nil {
		return ad.isBuiltinShadowed(f, name)
	}
	if slices.Contains(f.u.params, name) || f.vars[name] != nil {
		return true
	}
	if f.p.defs[f.u.scope+"\x00"+name] != nil {
		return true
	}
	if file, ok := f.p.files[f.u.Path]; ok && file.imports[name] != "" {
		return true
	}
	return false
}

func (vc valueClassifier) classifyValueSemantics(v *Value, x term) {
	if v == nil || v.Unknown {
		return
	}
	f := vc.f
	if ad := adapterFor(f.u.lang); ad != nil && ad.classifyValue != nil {
		ad.classifyValue(f, v, x)
	}
	vc.classifySize(v)
}

func (vc valueClassifier) classifySize(v *Value) {
	ad := adapterFor(vc.f.u.lang)
	if ad == nil || ad.sizeOf == nil {
		return
	}
	target := ad.sizeOf(v)
	if target == nil {
		return
	}
	if v.Origin != nil && v.Origin.Target != "" {
		v.SizeKind = SizeNone
		return
	}
	// Builtin free-function size projections (Go/Python len, PHP count/sizeof/strlen).
	if v.Kind == "call" && !v.MemberCall && !strings.HasPrefix(v.Name, ".") {
		if vc.isShadowedIdent(v.Name) {
			v.SizeKind = SizeUnknown
			return
		}
		v.SizeKind = SizeStandard
		return
	}
	// Member/method size projections require positive standard collection/text
	// identity matching the specific size operation.
	if ad.validSizeReceiver != nil {
		if ad.validSizeReceiver(v, target) {
			v.SizeKind = SizeStandard
			return
		}
		v.SizeKind = SizeUnknown
		return
	}
	if isStandardSizeReceiver(target) {
		v.SizeKind = SizeStandard
		return
	}
	v.SizeKind = SizeUnknown
}

func isStandardSizeReceiver(recv *Value) bool {
	if recv == nil || recv.Unknown {
		return false
	}
	if recv.Kind == "collection" || recv.Kind == "text" {
		return true
	}
	if recv.Type == "collection" || recv.Type == "text" || recv.Type == "array" {
		return true
	}
	if recv.ShapeKind == SequenceLiteral || recv.ShapeKind == MappingLiteral {
		return true
	}
	return recv.StdKind == StdArray || recv.StdKind == StdCollection || recv.StdKind == StdText || recv.StdKind == StdMapping
}

// Normalize the standard binary boundary predicates. Extra arguments can
// select an offset or range, so a two-argument relation would be unsound.
func (s source) textBoundary(v term, neg bool) (event, bool) {
	if s.adapter.textBoundary == nil {
		return event{}, false
	}
	return s.adapter.textBoundary(v, neg)
}

// TextArgument admits simple line feeds without interpreting other escapes.
// Language-specific raw and interpolated literals require separate handling.
func TextArgument(v *Value) (string, bool) {
	if v == nil || v.Unknown || v.Kind != "text" {
		return "", false
	}
	if s, ok := v.StringValue(); ok {
		return s, true
	}
	raw := v.Raw
	if len(raw) < 2 || len(raw) > 4096 {
		return "", false
	}
	quote := raw[0]
	body := raw[1 : len(raw)-1]
	if raw[len(raw)-1] != quote || strings.ContainsAny(body, "\r"+string(quote)) || strings.Contains(body, "${") {
		return "", false
	}
	if quote == 96 {
		if ad := adapterForPath(v.Path); ad != nil && ad.rawBacktickStrings {
			return body, true
		}
	}
	if quote != 34 && quote != 39 && quote != 96 {
		return "", false
	}
	s := strings.ReplaceAll(body, "\\n", "\n")
	return s, !strings.Contains(s, "\\")
}
