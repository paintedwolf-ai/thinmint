package engine

import "unsafe"

func backing[T any](a []T) uint64 {
	var entry T
	return uint64(cap(a)) * uint64(unsafe.Sizeof(entry))
}

func textSize(texts []string) uint64 {
	var n uint64
	for _, s := range texts {
		n += uint64(len(s))
	}
	return n
}

// Charge each projection once, while its graph is still live. Shared source,
// spans' paths and the immutable rule plan are already owned outside the row.
// Reserve logical entries for numbering maps even when a key is repeated.
func (r *pendingRow) retained() uint64 {
	g := r.group
	const counter = unsafe.Sizeof("") + unsafe.Sizeof(0)
	n := uint64(3*counter+unsafe.Sizeof(r.hash)*2) + uint64(len(r.scope)+2*len(r.identity.id)+len(g.Test))
	n += backing(r.limits) + backing(r.keys) + backing(r.cuts) + backing(r.warnings) + textSize(r.warnings) + backing(r.gates)
	n += backing(r.errors) + backing(r.reporting)
	for _, e := range r.errors {
		n += uint64(len(e.Reason))
	}
	for _, e := range r.reporting {
		n += uint64(len(e.Reason))
	}
	for _, gate := range r.gates {
		n += uint64(len(gate.Reason))
	}
	for _, k := range r.keys {
		n += uint64(len(k.subject) + len(k.inputs))
	}
	n += backing(g.Reasons) + textSize(g.Reasons) + backing(g.Findings)
	n += uint64(len(g.causes)) * uint64(2*unsafe.Sizeof(""))
	// Cut membership is recorded later by test ID.
	n += uint64(len(r.cuts)+len(r.limits)) * uint64(unsafe.Sizeof("")+unsafe.Sizeof(true))
	for i := range g.Findings {
		f := &g.Findings[i]
		n += backing(f.loopKeys) + textSize(f.loopKeys) + backing(f.Related) + backing(f.Assumed) + backing(f.Proof)
		n += uint64(len(f.Binding) + len(f.Evidence) + len(f.dedupKey))
		for _, assumption := range f.Assumed {
			n += uint64(len(assumption.Name) + len(assumption.Reason))
		}
		for _, step := range f.Proof {
			n += backing(step.Args) + textSize(step.Args)
		}
		if w := f.Witness; w != nil {
			n += uint64(unsafe.Sizeof(*w)) + uint64(len(w.Value)+len(w.ValidatedValue)+len(w.Cause)+len(w.SecondSite)+len(w.CallName)+len(w.Assumptions))
		}
	}
	if d := r.diagnostic; d != nil {
		n += uint64(unsafe.Sizeof(*d)) + backing(d.Causes)
		for _, c := range d.Causes {
			n += uint64(len(c.Reason))
		}
	}
	if tr := g.trace; tr != nil {
		n += uint64(unsafe.Sizeof(*tr)) + backing(tr.Observations)
		for i := range tr.Observations {
			if c := tr.Observations[i].Check; c != nil {
				n += uint64(unsafe.Sizeof(*c))
			}
		}
	}
	return n
}

// Final numbering creates output arrays, labels, identities and advice.
// Charge only new backing and the current row, never the preceding groups.
func (f *fullScan) outputBytes() uint64 {
	return backing(f.Groups) + backing(f.Diagnostics) + backing(f.Run.Errors) + backing(f.Run.GateCuts) + backing(f.Run.Warnings)
}

func (g *Group) renderedBytes() uint64 {
	n := uint64(len(g.Test))
	for i := range g.Findings {
		x := &g.Findings[i]
		n += uint64(len(x.key.subject) + len(x.ID) + len(x.key.inputs) + len(x.Recommendation))
	}
	return n
}
