package graph

import (
	"slices"
	"strings"
)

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

func (f *frame) isShadowedIdent(name string) bool {
	if name == "" {
		return false
	}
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

func (f *frame) classifyValueSemantics(v *Value, x term) {
	if v == nil || v.Unknown {
		return
	}
	if ad := adapterFor(f.u.lang); ad != nil && ad.classifyValue != nil {
		ad.classifyValue(f, v, x)
	}
	f.classifySize(v)
}

func (f *frame) classifySize(v *Value) {
	ad := adapterFor(f.u.lang)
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
		if f.isShadowedIdent(v.Name) {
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
