package graph

import (
	"encoding/binary"
	"sync"
)

// Pack parser-owned event trees before indexing. Most support bodies are
// never queried. Keep only a pointer-free byte stream for each body and
// materialize a short-lived tree on demand. This is an in-process format,
// never read from external input.
type packed []byte

func (b *packed) count(i int) { *b = binary.AppendUvarint(*b, uint64(i)) }
func (b *packed) number() int {
	n, k := binary.Uvarint(*b)
	*b = (*b)[k:]
	return int(n)
}
func (b *packed) text(s *string, write bool) {
	if write {
		b.count(len(*s))
		*b = append(*b, *s...)
		return
	}
	n := b.number()
	*s = string((*b)[:n])
	*b = (*b)[n:]
}
func (b *packed) span(s *Span, path string, write bool) {
	if write {
		b.count(s.Start)
		b.count(s.End)
		b.count(s.Line)
		b.count(s.Column)
	} else {
		s.Start = b.number()
		s.End = b.number()
		s.Line = b.number()
		s.Column = b.number()
		if s.Line > 0 {
			s.Path = path
		}
	}
}
func (b *packed) flag(v *bool, write bool) {
	if write {
		*b = binary.AppendUvarint(*b, 0)
		if *v {
			(*b)[len(*b)-1] = 1
		}
	} else {
		*v = b.number() != 0
	}
}
func (b *packed) terms(args *[]term, path string, write bool) {
	if write {
		b.count(len(*args))
	} else if n := b.number(); n != 0 {
		*args = make([]term, n)
	}
	for i := range *args {
		x := &(*args)[i]
		b.span(&x.at, path, write)
		b.text(&x.kind, write)
		b.text(&x.raw, write)
		b.text(&x.name, write)
		b.text(&x.receiver, write)
		b.text(&x.iterSource, write)
		if write {
			b.count(int(x.iterBound))
			b.count(int(x.iterKind))
			b.count(len(x.iterArgIndices))
			for _, idx := range x.iterArgIndices {
				b.count(idx)
			}
		} else {
			x.iterBound = cardinality(b.number())
			x.iterKind = IteratorKind(b.number())
			if n := b.number(); n != 0 {
				x.iterArgIndices = make([]int, n)
				for j := range x.iterArgIndices {
					x.iterArgIndices[j] = b.number()
				}
			}
		}
		b.flag(&x.memberCall, write)
		b.flag(&x.awaited, write)
		if write {
			b.count(int(x.shape))
			b.count(int(x.stdKind))
			b.count(int(x.lookupKind))
			b.count(int(x.approxKind))
		} else {
			x.shape = ShapeKind(b.number())
			x.stdKind = StdKind(b.number())
			x.lookupKind = LookupKind(b.number())
			x.approxKind = ApproxKind(b.number())
		}
		b.text(&x.typ, write)
		b.text(&x.ctorType, write)
		b.terms(&x.args, path, write)
	}
}
func (b *packed) events(events *[]event, path string, write bool) {
	if write {
		b.count(len(*events))
	} else if n := b.number(); n != 0 {
		*events = make([]event, n)
	}
	for i := range *events {
		x := &(*events)[i]
		b.span(&x.at, path, write)
		b.text(&x.op, write)
		b.text(&x.name, write)
		b.text(&x.expr, write)
		b.text(&x.variant, write)
		b.flag(&x.declare, write)
		b.flag(&x.fatal, write)
		b.flag(&x.throws, write)
		b.flag(&x.hasMsg, write)
		b.flag(&x.settledUnknown, write)
		b.flag(&x.detached, write)
		if x.hasMsg {
			ms := []term{x.msg}
			b.terms(&ms, path, write)
			if !write && len(ms) == 1 {
				x.msg = ms[0]
			}
		}
		if write {
			b.count(len(x.names))
		} else if n := b.number(); n != 0 {
			x.names = make([]string, n)
		}
		for j := range x.names {
			b.text(&x.names[j], write)
		}
		if write {
			b.count(len(x.settleKeys))
		} else if n := b.number(); n != 0 {
			x.settleKeys = make([]string, n)
		}
		for j := range x.settleKeys {
			b.text(&x.settleKeys[j], write)
		}
		if write {
			b.count(len(x.expectedFailures))
		} else if n := b.number(); n != 0 {
			x.expectedFailures = make([]string, n)
		}
		for j := range x.expectedFailures {
			b.text(&x.expectedFailures[j], write)
		}
		b.terms(&x.args, path, write)
		b.events(&x.body, path, write)
		b.events(&x.other, path, write)
		b.events(&x.cleanup, path, write)
	}
}
func (u *unit) pack() {
	if !u.test && !u.unknown && u.loss == nil && u.transfer == nil {
		u.transfer = sync.OnceValue(func() *transfer { return compileTransfer(u.lang, u.params, u.instructions()) })
	}
	if len(u.events) > 0 {
		u.body.events(&u.events, u.Path, true)
		u.events = nil
	}
}
func (u *unit) instructions() []event {
	var result []event
	if b := u.body; len(b) != 0 {
		b.events(&result, u.Path, false)
	}
	return result
}
