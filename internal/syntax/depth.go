package syntax

// maxDepth is how deep a tree can be, for the grammar's nodes and for the
// common ones. Every stage recurses over trees, and Go cannot recover from a
// stack that is full.
const maxDepth = 1000

const tooDeepReason = "nested deeper than the analysis reads"

// tooDeep stands for source below the limit. It is never complete, and a loss
// if there is a parse error in it.
func tooDeep(at Span, broken bool) *Draft {
	if broken {
		return &Draft{Kind: Loss, Span: at, Attrs: map[Attr]string{AttrForm: "error"}}
	}
	return &Draft{Kind: Opaque, Span: at, Attrs: map[Attr]string{AttrReason: tooDeepReason}}
}

// trim cuts what lies deeper than the limit. A rule can make several nodes from
// one of the grammar, and a chain of operators from a list, so the limit of the
// converter is not enough.
func trim(d *Draft, depth int) {
	for _, children := range d.Parts {
		for i, x := range children {
			switch {
			case depth+1 < maxDepth:
				trim(x, depth+1)
			case len(x.Parts) > 0:
				children[i] = tooDeep(x.Span, x.holdsLoss())
			}
		}
	}
}

// holdsLoss loops, because it reads what is too deep to recurse over.
func (d *Draft) holdsLoss() bool {
	for left := []*Draft{d}; len(left) > 0; {
		x := left[len(left)-1]
		left = left[:len(left)-1]
		if x.Kind == Loss {
			return true
		}
		for _, children := range x.Parts {
			left = append(left, children...)
		}
	}
	return false
}
