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
	missed map[rejection]bool
	read   int
	full   bool
}

// of lists the events on root that occur on every merged branch, in order.
// Paths without joins are read linearly; joined DAGs are intersected in
// topological order, using the same row until the history forks.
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

	rootBits, open := intersectHistory(order, idOf)
	out := told{open: open}
	for _, x := range ref {
		id := idOf[x]
		if rootBits[id/64]&(1<<(uint(id)%64)) != 0 {
			out.events = append(out.events, x)
		}
	}
	h.count(len(out.events))
	return out
}

// A row needs storage only until its last direct consumer. Zero is the
// missing parent at the start of the history.
type historyRow struct {
	left, right int
	last, slot  int
	open, extra bool
}

func historyLayout(order []*event) ([]historyRow, int) {
	rows := make([]historyRow, len(order)+1)
	index := make(map[*event]int, len(order))
	for i, e := range order {
		n := i + 1
		index[e] = n
		r := &rows[n]
		if two, joins := e.what.(either); joins {
			r.left, r.right = index[two[0]], index[two[1]]
		} else {
			r.left = index[e.before]
		}
		rows[r.left].last, rows[r.right].last = n, n
	}
	var free []int
	slots := 0
	for i := 1; i < len(rows); i++ {
		r := &rows[i]
		// The current row can overwrite either input, word by word.
		if r.left != 0 && rows[r.left].last == i {
			free = append(free, rows[r.left].slot)
		}
		if r.right != 0 && r.right != r.left && rows[r.right].last == i {
			free = append(free, rows[r.right].slot)
		}
		if len(free) == 0 {
			r.slot = slots
			slots++
		} else {
			r.slot, free = free[len(free)-1], free[:len(free)-1]
		}
	}
	return rows, slots
}

// intersectHistory solves disjoint word ranges independently if the live
// rows cannot all fit at full width. There are at most maxEvents rows.
func intersectHistory(order []*event, ids map[any]int) ([]uint64, bool) {
	rows, slots := historyLayout(order)
	words := max(1, (len(ids)+63)/64)
	width := min(words, maxEvents/slots)
	slab := make([]uint64, slots*width)
	bits := func(r historyRow) []uint64 { return slab[r.slot*width : (r.slot+1)*width] }
	root := make([]uint64, words)
	open := false
	for start := 0; start < words; start += width {
		for i, e := range order {
			r := &rows[i+1]
			a, b := rows[r.left], rows[r.right]
			dst := bits(*r)
			r.open, r.extra = false, false
			if _, joins := e.what.(either); joins {
				if r.left == 0 || r.right == 0 {
					clear(dst)
					r.open = true
					continue
				}
				r.open = a.open || b.open || a.extra || b.extra
				left, right := bits(a), bits(b)
				for j := range dst {
					x, y := left[j], right[j]
					r.open = r.open || x != y
					dst[j] = x & y
				}
				continue
			}
			if r.left == 0 {
				clear(dst)
			} else {
				if a.slot != r.slot {
					copy(dst, bits(a))
				}
				r.open, r.extra = a.open, a.extra
			}
			if _, more := e.what.(more); more {
				r.open = true
			} else if id, ok := ids[e.what]; !ok {
				r.extra = true
			} else if j := id/64 - start; j >= 0 && j < width {
				dst[j] |= 1 << (uint(id) % 64)
			}
		}
		last := rows[len(order)]
		copy(root[start:], bits(last))
		open = open || last.open || last.extra
	}
	return root, open
}

func (h *histories) count(n int) {
	h.read += n
	h.full = h.full || h.read > maxEvents
}

// has says whether something happened on a history. seen keeps the answers where
// two paths became one.
func (w *ways) has(e *event, what any, seen map[*event]verdict) verdict {
	if w.overBudget() {
		return perhaps
	}
	absent := no
	for ; e != nil; e = e.before {
		w.cost.Work++
		if w.overBudget() {
			return perhaps
		}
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
			if a, b := w.has(two[0], what, seen), w.has(two[1], what, seen); a == b {
				v = a
			}
			if w.overBudget() {
				return perhaps
			}
			seen[e] = v
		}
		return max(v, absent)
	}
	return absent
}
