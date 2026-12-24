package graph

// MayRepeat reports whether a loop's element source is not statically bounded
// to zero or one iteration.
func (l *Loop) MayRepeat() bool {
	if len(l.Element.Deps) != 1 {
		return false
	}
	n := iterations(l.Element.Deps[0])
	return n != once && n != empty
}
