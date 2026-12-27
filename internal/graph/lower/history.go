package lower

import "slices"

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
	both   map[*event]told // of an event that joins two paths
	missed map[rejection]bool
	read   int
	full   bool
}

// of lists the events on root that occur on every merged branch, in order.
// Paths without joins are read linearly; joined DAGs are intersected in one
// topological bitset pass so repeated merges over shared prefixes stay linear.
func (h *histories) of(root, after *event) told {
	if root == after || h.full {
		return told{}
	}
	// Fast path: no join nodes on this path.
	var linear told
	hasJoin := false
	for e := root; e != after && !h.full; e = e.before {
		if _, joins := e.what.(either); joins {
			hasJoin = true
			break
		}
		if _, isMore := e.what.(more); isMore {
			linear.open = true
			continue
		}
		linear.events = append(linear.events, e.what)
		h.count(1)
	}
	if !hasJoin {
		slices.Reverse(linear.events)
		return linear
	}

	// Collect one reference branch (following two[0] at joins) to bound the
	// universe of candidate events that can appear on every branch.
	var ref []any
	idOf := map[any]int{}
	for e := root; e != after; {
		if two, joins := e.what.(either); joins {
			e = two[0]
			continue
		}
		if _, isMore := e.what.(more); !isMore {
			ref = append(ref, e.what)
		}
		e = e.before
	}
	slices.Reverse(ref)
	for _, x := range ref {
		if _, ok := idOf[x]; !ok {
			idOf[x] = len(idOf)
		}
	}

	// Collect every reachable DAG node once in post-order (ancestors before descendants).
	type frame struct {
		e    *event
		done bool
	}
	seen := map[*event]bool{after: true}
	var order []*event
	stack := []frame{{e: root}}
	for len(stack) > 0 && !h.full {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if f.e == after {
			continue
		}
		if f.done {
			order = append(order, f.e)
			continue
		}
		if seen[f.e] {
			continue
		}
		seen[f.e] = true
		h.count(1)
		stack = append(stack, frame{e: f.e, done: true})
		if two, joins := f.e.what.(either); joins {
			if !seen[two[1]] {
				stack = append(stack, frame{e: two[1]})
			}
			if !seen[two[0]] {
				stack = append(stack, frame{e: two[0]})
			}
		} else if !seen[f.e.before] {
			stack = append(stack, frame{e: f.e.before})
		}
	}
	if h.full {
		return told{open: true}
	}

	words := (len(idOf) + 63) / 64
	slab := make([]uint64, len(order)*words)
	open := make([]bool, len(order))
	extra := make([]bool, len(order))
	index := make(map[*event]int, len(order))
	for i, e := range order {
		index[e] = i
		dst := slab[i*words : (i+1)*words]
		if two, joins := e.what.(either); joins {
			ai, aok := index[two[0]]
			bi, bok := index[two[1]]
			if aok && bok {
				as := slab[ai*words : (ai+1)*words]
				bs := slab[bi*words : (bi+1)*words]
				diff := false
				for w := range words {
					dst[w] = as[w] & bs[w]
					if as[w] != bs[w] {
						diff = true
					}
				}
				open[i] = open[ai] || open[bi] || extra[ai] || extra[bi] || diff
			} else if aok {
				open[i] = true
			} else if bok {
				open[i] = true
			}
			continue
		}
		if pi, ok := index[e.before]; ok {
			copy(dst, slab[pi*words:(pi+1)*words])
			open[i] = open[pi]
			extra[i] = extra[pi]
		}
		if _, isMore := e.what.(more); isMore {
			open[i] = true
			continue
		}
		if id, ok := idOf[e.what]; ok {
			dst[id/64] |= 1 << (uint(id) % 64)
		} else {
			extra[i] = true
		}
	}

	ri := index[root]
	rootBits := slab[ri*words : (ri+1)*words]
	out := told{open: open[ri] || extra[ri]}
	for _, x := range ref {
		id := idOf[x]
		if rootBits[id/64]&(1<<(uint(id)%64)) != 0 {
			out.events = append(out.events, x)
		}
	}
	h.count(len(out.events))
	return out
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
