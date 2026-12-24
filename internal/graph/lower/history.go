package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// maxEvents bounds what the facts of one test may list on all its paths.
const maxEvents = 2_000_000

// told is what is certain on a stretch of history, in order. open says that
// more may have happened.
type told struct {
	events []any
	open   bool
}

// histories reads what happened on paths. Many paths share the point where two
// others became one, so what happened there is read once.
type histories struct {
	both map[*event]told // of an event that joins two paths
	read int
	full bool
}

// of lists the events after an earlier point.
func (h *histories) of(e, after *event) told {
	var out told
	for ; e != after && !h.full; e = e.before {
		if _, more := e.what.(more); more {
			out.open = true
			continue
		}
		if _, joins := e.what.(either); !joins {
			out.events = append(out.events, e.what)
			h.count(1)
			continue
		}
		t := h.joined(e)
		out.open = out.open || t.open
		for _, x := range slices.Backward(t.events) {
			out.events = append(out.events, x)
		}
		h.count(len(t.events))
	}
	slices.Reverse(out.events)
	return out
}

// joined is what both of two paths did after what they share.
func (h *histories) joined(e *event) told {
	if t, ok := h.both[e]; ok {
		return t
	}
	two := e.what.(either)
	a, b := h.of(two[0], e.before), h.of(two[1], e.before)
	on := make(map[any]bool, len(b.events))
	for _, x := range b.events {
		on[x] = true
	}
	var t told
	for _, x := range a.events {
		if on[x] {
			t.events = append(t.events, x)
		}
	}
	t.open = a.open || b.open || len(t.events) < len(a.events) || len(t.events) < len(b.events)
	h.both[e] = t
	return t
}

func (h *histories) count(n int) {
	h.read += n
	h.full = h.full || h.read > maxEvents
}

// has says whether something happened on a history. seen keeps the answers where
// two paths became one.
func (e *event) has(what any, seen map[*event]verdict) verdict {
	absent := no
	for ; e != nil; e = e.before {
		if e.what == what {
			return yes
		}
		if _, more := e.what.(more); more {
			absent = perhaps
		}
		two, joins := e.what.(either)
		if !joins {
			continue
		}
		v, ok := seen[e]
		if !ok {
			v = perhaps
			if a, b := two[0].has(what, seen), two[1].has(what, seen); a == b {
				v = a
			}
			seen[e] = v
		}
		return max(v, absent)
	}
	return absent
}

// checkState records whether a check ran and whether a failure exit for it was
// already recorded on a history.
type checkState struct {
	ran, failed verdict
}

// checkStatus reports whether e ran c and whether it already records a failure
// exit for c, stopping once depth cannot hold events from c onward. seen
// memoizes actual answers per event so shared prefixes under either are
// resolved consistently and visited at most once.
func (e *event) checkStatus(c *graph.Check, since int, seen map[*event]checkState, work *int) checkState {
	var trail []*event
	var res checkState
	for cur := e; cur != nil; cur = cur.before {
		if st, ok := seen[cur]; ok {
			res = st
			break
		}
		*work++
		if ex, ok := cur.what.(*graph.Exit); ok && ex.Kind == byFailure && ex.Check == c {
			res = checkState{yes, yes}
			seen[cur] = res
			break
		}
		if cur.what == c {
			res = checkState{yes, no}
			seen[cur] = res
			break
		}
		if two, joins := cur.what.(either); joins {
			a := two[0].checkStatus(c, since, seen, work)
			b := two[1].checkStatus(c, since, seen, work)
			res = checkState{ran: perhaps, failed: perhaps}
			if a.ran == b.ran {
				res.ran = a.ran
			}
			if a.failed == b.failed {
				res.failed = a.failed
			}
			seen[cur] = res
			break
		}
		if cur.depth <= since {
			res = checkState{no, no}
			seen[cur] = res
			break
		}
		trail = append(trail, cur)
	}
	for i := len(trail) - 1; i >= 0; i-- {
		cur := trail[i]
		if _, isMore := cur.what.(more); isMore {
			res.ran = max(res.ran, perhaps)
			res.failed = max(res.failed, perhaps)
		}
		seen[cur] = res
	}
	return res
}
