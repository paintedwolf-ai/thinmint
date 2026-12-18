package graph

import (
	"slices"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func isRootFailureType(entry fw.Entry, raw string) bool {
	if len(entry.RootTypes) == 0 {
		return false
	}
	base := catchBaseName(strings.TrimSuffix(strings.TrimSpace(raw), ".class"))
	return slices.Contains(entry.RootTypes, base)
}

func (b *builder) pythonExpectedFailureEntry(mgr *node) (fw.Entry, bool) {
	if kind(mgr) != "call" {
		return fw.Entry{}, false
	}
	fn := b.text(field(mgr, "function"))
	if fn == "" {
		return fw.Entry{}, false
	}
	if e, ok := b.pythonImportEntry(fn); ok {
		return e, true
	}
	if base, method, ok := strings.Cut(fn, "."); ok && base == "self" && !b.pyAssigned["self"] {
		if t, _, bound := b.fw.Bound("py", fw.Receiver, "self"); bound {
			if e, listed := t.Names[method]; listed {
				return e, true
			}
		}
	}
	return fw.Entry{}, false
}

func (b *builder) pythonBroadExpectedFailure(mgr *node) bool {
	entry, ok := b.pythonExpectedFailureEntry(mgr)
	if !ok || len(entry.RootTypes) == 0 {
		return false
	}
	args := children(field(mgr, "arguments"))
	if len(args) == 0 {
		return true
	}
	var firstPos *node
	for _, arg := range args {
		if kind(arg) == "keyword_argument" {
			k := b.text(field(arg, "name"))
			if k == "match" || k == "expected_regex" {
				return false
			}
			continue
		}
		if firstPos == nil {
			firstPos = arg
		}
	}
	if firstPos == nil {
		return true
	}
	if kind(firstPos) == "tuple" {
		for _, item := range children(firstPos) {
			if isRootFailureType(entry, b.text(item)) {
				return true
			}
		}
		return false
	}
	return isRootFailureType(entry, b.text(firstPos))
}

func valueDependsOn(v, target *Value) bool {
	if v == nil || target == nil {
		return false
	}
	seen := map[*Value]bool{v: true}
	queue := []*Value{v}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == target {
			return true
		}
		for _, next := range cur.Deps {
			if next != nil && !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
		for _, next := range cur.Args {
			if next != nil && !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	return false
}

func hasCheckStep(steps []instruction) bool {
	for _, s := range steps {
		if s.op == "check" && s.check != nil && !s.check.Idle && !s.check.Inert {
			return true
		}
		if hasCheckStep(s.body) || hasCheckStep(s.other) || hasCheckStep(s.cleanup) {
			return true
		}
	}
	return false
}

func hasCallStep(steps []instruction) bool {
	for _, s := range steps {
		if s.operation != nil && !s.operation.Total {
			return true
		}
		if hasCallStep(s.body) || hasCallStep(s.other) {
			return true
		}
	}
	return false
}

func (t *Test) clearCheckedCaughtFailures() {
	for _, c := range t.Checks {
		if !c.BroadFailure || c.Caught == nil {
			continue
		}
		for _, other := range t.Checks {
			if other == c || other.Idle || other.Inert {
				continue
			}
			for _, op := range other.Operands {
				if valueDependsOn(op, c.Caught) {
					c.BroadFailure = false
					break
				}
			}
			if !c.BroadFailure {
				break
			}
		}
	}
}
