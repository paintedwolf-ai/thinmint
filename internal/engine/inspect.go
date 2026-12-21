package engine

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// TruthAbsent marks a fact key that was not evaluated or whose target entity
// was absent/unmatched on one side of a FactDiff, distinguishing absence from
// an evaluated false.
const TruthAbsent query.Truth = "absent"

// maxFactCombinations bounds relational and ternary fact enumeration per
// (entity, fact) pair so large declarations finish promptly with explicit
// truncation markers while keeping --entity/--fact filtering invariant.
const maxFactCombinations = 256

// FactEntry is one evaluated fact on an entity.
type FactEntry struct {
	Name  string      `json:"name"`
	Arg   string      `json:"arg,omitempty"`
	Truth query.Truth `json:"truth"`
}

// UnknownEntry records a limitation observed while lowering the test.
type UnknownEntry struct {
	Reason string     `json:"reason"`
	Extent string     `json:"extent,omitempty"`
	Call   string     `json:"call,omitempty"`
	Span   graph.Span `json:"span"`
}

// EntityFacts holds all evaluated facts and attributed unknowns for one lowered entity in a test.
type EntityFacts struct {
	Kind           string         `json:"kind"`
	Index          int            `json:"index"`
	Label          string         `json:"label"`
	Role           string         `json:"role,omitempty"`
	Signature      string         `json:"signature,omitempty"`
	Operands       []string       `json:"operands,omitempty"`
	Span           graph.Span     `json:"span"`
	Facts          []FactEntry    `json:"facts"`
	Unknowns       []UnknownEntry `json:"unknowns,omitempty"`
	Truncated      bool           `json:"truncated,omitempty"`
	TruncatedFacts []string       `json:"truncated_facts,omitempty"`
}

// FactReport is the complete fact view of one test declaration.
type FactReport struct {
	Path      string         `json:"path"`
	Test      string         `json:"test"`
	Language  string         `json:"language"`
	Span      graph.Span     `json:"span"`
	Entities  []EntityFacts  `json:"entities"`
	Unknowns  []UnknownEntry `json:"unknowns,omitempty"`
	Truncated bool           `json:"truncated,omitempty"`
	Warnings  []string       `json:"warnings,omitempty"`
}

// EntityAlignment records how one entity in the left report was paired with the right report.
type EntityAlignment struct {
	Kind       string `json:"kind"`
	LeftIndex  int    `json:"left_index"`
	RightIndex int    `json:"right_index"`
	LeftLabel  string `json:"left_label,omitempty"`
	RightLabel string `json:"right_label,omitempty"`
	Shifted    bool   `json:"shifted,omitempty"`
}

// UnmatchedEntity records an entity present in only one side or not structurally alignable.
type UnmatchedEntity struct {
	Side  string `json:"side"`
	Kind  string `json:"kind"`
	Index int    `json:"index"`
	Label string `json:"label,omitempty"`
}

// FactDiffRow records a single fact whose truth value differs between two aligned entities.
type FactDiffRow struct {
	EntityKind  string      `json:"entity_kind"`
	EntityIndex int         `json:"entity_index"`
	RightIndex  int         `json:"right_index,omitempty"`
	Shifted     bool        `json:"shifted,omitempty"`
	Fact        string      `json:"fact"`
	Arg         string      `json:"arg,omitempty"`
	Left        query.Truth `json:"left"`
	Right       query.Truth `json:"right"`
}

// FactDiff compares two FactReports aligned structurally by entity kind, role, and shape.
type FactDiff struct {
	Left       string            `json:"left"`
	Right      string            `json:"right"`
	Alignments []EntityAlignment `json:"alignments,omitempty"`
	Unmatched  []UnmatchedEntity `json:"unmatched,omitempty"`
	Warnings   []string          `json:"warnings,omitempty"`
	Diffs      []FactDiffRow     `json:"diffs"`
}

type inspectItem struct {
	kind  string
	index int
	ref   string
	label string
	role  string
	sig   string
	span  graph.Span
	node  *query.Node
	raw   any
	owner *graph.Operation
}

// InspectFacts evaluates registered facts on one declaration identified as PATH::TEST
// using the production evaluator and full repository snapshot (including support files).
func InspectFacts(o Options, target, entityFilter, factFilter string) (*FactReport, error) {
	filePath, testName, ok := strings.Cut(target, "::")
	if !ok || filePath == "" || testName == "" {
		return nil, fmt.Errorf("expected PATH::TEST, got %q", target)
	}
	filePath = filepath.ToSlash(filepath.Clean(filePath))

	conventions := o.Frameworks
	if conventions == nil {
		conventions = frameworks.Builtin()
	}
	snap, err := snapshotOf("", []string{filePath}, o.Workers, conventions, nil)
	if err != nil {
		return nil, err
	}
	if err := snap.finish(); err != nil {
		return nil, err
	}
	if _, exists := snap.files[filePath]; !exists {
		return nil, fmt.Errorf("file %q not found in tracked sources", filePath)
	}

	tests := snap.lower(filePath)
	match := findTestByName(tests, testName)
	if match == nil {
		return nil, fmt.Errorf("test %q not found in %s", testName, filePath)
	}

	reg := Registry()
	a := newArena()
	a.domains = fileDomains(tests)
	a.tracked = snap.tracked
	testNode := a.wrap(match)

	rep := &FactReport{
		Path:     filePath,
		Test:     match.Name,
		Language: match.Lang,
		Span:     match.Span,
	}
	for _, u := range match.Unknowns {
		rep.Unknowns = append(rep.Unknowns, UnknownEntry{
			Reason: u.Reason,
			Extent: u.Extent.String(),
			Span:   u.Site,
		})
	}

	// Collect all primary entities before evaluating facts so relational facts
	// can evaluate against all target entities regardless of entityFilter.
	var allItems []inspectItem
	byKind := map[string][]inspectItem{}
	register := func(item inspectItem) {
		item.ref = fmt.Sprintf("%s#%d", item.kind, item.index)
		allItems = append(allItems, item)
		byKind[item.kind] = append(byKind[item.kind], item)
	}

	register(inspectItem{
		kind:  "Test",
		index: 0,
		label: match.Name,
		role:  "test",
		sig:   match.Name,
		span:  match.Span,
		node:  testNode,
		raw:   match,
	})
	for i, c := range match.Checks {
		register(inspectItem{
			kind:  "Check",
			index: i,
			label: clip(c.Expr),
			role:  checkRole(c),
			sig:   checkSignature(c),
			span:  c.Span,
			node:  a.wrap(c),
			raw:   c,
		})
	}
	for i, op := range match.Operations {
		register(inspectItem{
			kind:  "Operation",
			index: i,
			label: clip(op.Name),
			role:  operationRole(op),
			sig:   operationSignature(op),
			span:  op.Span,
			node:  a.wrap(op),
			raw:   op,
		})
	}
	for i, v := range match.Values {
		register(inspectItem{
			kind:  "Value",
			index: i,
			label: valueLabel(v),
			role:  valueRole(match, v),
			sig:   valueSignature(v),
			span:  v.Span,
			node:  a.wrap(v),
			raw:   v,
		})
	}
	for i, p := range modeledPaths(match) {
		register(inspectItem{
			kind:  "Path",
			index: i,
			label: pathLabel(i, p),
			role:  pathRole(p),
			sig:   pathSignature(p),
			span:  pathSpan(match, p),
			node:  a.wrap(p),
			raw:   p,
		})
	}
	for i, l := range match.Loops {
		register(inspectItem{
			kind:  "Loop",
			index: i,
			label: loopLabel(i, l),
			role:  loopRole(l),
			sig:   loopSignature(l),
			span:  l.Span,
			node:  a.wrap(l),
			raw:   l,
		})
	}
	for i, fe := range match.Flows {
		if fe == nil {
			continue
		}
		sp := fe.To.Span
		if sp.Line == 0 && fe.From != nil {
			sp = fe.From.Span
		}
		register(inspectItem{
			kind:  "FlowEdge",
			index: i,
			label: valueLabel(fe.From) + " -> " + valueLabel(fe.To),
			role:  fe.Kind,
			sig:   fe.Kind,
			span:  sp,
			node:  a.wrap(fe),
			raw:   fe,
		})
	}
	for i, u := range match.Unknowns {
		if u == nil {
			continue
		}
		register(inspectItem{
			kind:  "Unknown",
			index: i,
			label: clip(u.Reason),
			role:  u.Extent.String(),
			sig:   u.Extent.String() + ":" + u.Reason,
			span:  u.Site,
			node:  a.wrap(u),
			raw:   u,
		})
	}
	seenEffects := map[*graph.Effect]bool{}
	effectIdx := 0
	addEffect := func(e *graph.Effect, owner *graph.Operation) {
		if e == nil || seenEffects[e] {
			return
		}
		seenEffects[e] = true
		sp := e.Span
		if sp.Line == 0 && owner != nil {
			sp = owner.Span
		}
		register(inspectItem{
			kind:  "Effect",
			index: effectIdx,
			label: effectLabel(e),
			role:  e.Kind,
			sig:   effectSignature(e, owner),
			span:  sp,
			node:  a.wrap(e),
			raw:   e,
			owner: owner,
		})
		effectIdx++
	}
	for _, op := range match.Operations {
		for _, e := range op.Effects {
			addEffect(e, op)
		}
		if op.Summary != nil {
			for _, e := range op.Summary.Effects {
				addEffect(e, op)
			}
		}
	}
	if coNodes, ok := testNode.Fields["constraints"].([]*node); ok {
		for i, coNode := range coNodes {
			co, ok := coNode.Data.(*constraintObservation)
			if !ok || co == nil {
				continue
			}
			sp := match.Span
			if co.check != nil && co.check.Span.Line > 0 {
				sp = co.check.Span
			} else if co.operation != nil && co.operation.Span.Line > 0 {
				sp = co.operation.Span
			}
			register(inspectItem{
				kind:  "ConstraintObservation",
				index: i,
				label: constraintObservationLabel(co),
				role:  co.kind,
				sig:   constraintObservationSignature(co),
				span:  sp,
				node:  coNode,
				raw:   co,
				owner: co.operation,
			})
		}
	}

	valueRefByPtr := map[*graph.Value]string{}
	for i, v := range match.Values {
		valueRefByPtr[v] = fmt.Sprintf("Value#%d", i)
	}

	factNames := slices.Sorted(mapsKeys(reg.Facts))
	for _, item := range allItems {
		if entityFilter != "" && !strings.EqualFold(entityFilter, item.kind) {
			continue
		}
		var operands []string
		if c, ok := item.raw.(*graph.Check); ok {
			for _, opnd := range c.Operands {
				if ref, exists := valueRefByPtr[opnd]; exists {
					operands = append(operands, ref)
				} else {
					operands = append(operands, "")
				}
			}
		}
		ef := EntityFacts{
			Kind:      item.kind,
			Index:     item.index,
			Label:     item.label,
			Role:      item.role,
			Signature: item.sig,
			Operands:  operands,
			Span:      item.span,
			Unknowns:  attributeEntityUnknowns(a, match, item),
		}
		for _, fname := range factNames {
			if factFilter != "" && fname != factFilter {
				continue
			}
			sig := reg.Facts[fname]
			if len(sig) == 0 || sig[0] != item.kind {
				continue
			}
			switch len(sig) {
			case 1:
				tr := a.fact(fname, []any{item.node})
				ef.Facts = append(ef.Facts, FactEntry{Name: fname, Truth: tr})
			case 2:
				if choices, ok := reg.Choices[sig[1]]; ok {
					for _, ch := range choices {
						tr := a.fact(fname, []any{item.node, ch})
						ef.Facts = append(ef.Facts, FactEntry{Name: fname, Arg: ch, Truth: tr})
					}
				} else if targets, ok := byKind[sig[1]]; ok {
					evaluated := 0
					for _, tgt := range targets {
						if evaluated >= maxFactCombinations {
							ef.Truncated = true
							ef.TruncatedFacts = append(ef.TruncatedFacts, fname)
							rep.Truncated = true
							rep.Warnings = append(rep.Warnings, fmt.Sprintf("truncated: %s %s capped at %d of %d combinations", item.ref, fname, maxFactCombinations, len(targets)))
							break
						}
						tr := a.fact(fname, []any{item.node, tgt.node})
						ef.Facts = append(ef.Facts, FactEntry{Name: fname, Arg: tgt.ref, Truth: tr})
						evaluated++
					}
				}
			case 3:
				targets, ok1 := byKind[sig[1]]
				if !ok1 {
					continue
				}
				if choices, ok2 := reg.Choices[sig[2]]; ok2 {
					evaluated := 0
					total := len(targets) * len(choices)
				choiceLoop:
					for _, tgt := range targets {
						for _, ch := range choices {
							if evaluated >= maxFactCombinations {
								ef.Truncated = true
								ef.TruncatedFacts = append(ef.TruncatedFacts, fname)
								rep.Truncated = true
								rep.Warnings = append(rep.Warnings, fmt.Sprintf("truncated: %s %s capped at %d of %d combinations", item.ref, fname, maxFactCombinations, total))
								break choiceLoop
							}
							tr := a.fact(fname, []any{item.node, tgt.node, ch})
							ef.Facts = append(ef.Facts, FactEntry{Name: fname, Arg: tgt.ref + ", " + ch, Truth: tr})
							evaluated++
						}
					}
				} else if targets2, ok2 := byKind[sig[2]]; ok2 {
					evaluated := 0
					total := len(targets) * len(targets2)
				pairLoop:
					for _, tgt1 := range targets {
						for _, tgt2 := range targets2 {
							if evaluated >= maxFactCombinations {
								ef.Truncated = true
								ef.TruncatedFacts = append(ef.TruncatedFacts, fname)
								rep.Truncated = true
								rep.Warnings = append(rep.Warnings, fmt.Sprintf("truncated: %s %s capped at %d of %d combinations", item.ref, fname, maxFactCombinations, total))
								break pairLoop
							}
							tr := a.fact(fname, []any{item.node, tgt1.node, tgt2.node})
							ef.Facts = append(ef.Facts, FactEntry{Name: fname, Arg: tgt1.ref + ", " + tgt2.ref, Truth: tr})
							evaluated++
						}
					}
				}
			}
		}
		rep.Entities = append(rep.Entities, ef)
	}
	return rep, nil
}

func findTestByName(tests []*graph.Test, want string) *graph.Test {
	counts := map[string]int{}
	for _, t := range tests {
		label := t.Name
		if label == "" {
			label = "anonymous"
		}
		counts[label]++
		qualified := label
		if counts[label] > 1 {
			qualified = fmt.Sprintf("%s #%d", label, counts[label])
		}
		if t.Name == want || qualified == want {
			return t
		}
	}
	return nil
}

func attributeEntityUnknowns(a *arena, match *graph.Test, item inspectItem) []UnknownEntry {
	if len(match.Unknowns) == 0 {
		return nil
	}
	var out []UnknownEntry
	seen := map[UnknownEntry]bool{}
	add := func(u *graph.Unknown) {
		e := UnknownEntry{Reason: u.Reason, Extent: u.Extent.String(), Span: u.Site}
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	addEntry := func(e UnknownEntry) {
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	for _, u := range match.Unknowns {
		switch v := item.raw.(type) {
		case *graph.Test:
			if u.Extent >= graph.ConstructExtent {
				add(u)
			}
		case *graph.Operation:
			if u.Call == v || u.Extent == graph.DeclarationExtent || (v.Unknown && u.Site == v.Span) {
				add(u)
			}
			if info := a.insights(match)[v]; info != nil && slices.Contains(info.incompleteCauses, u) {
				add(u)
			}
		case *graph.Value:
			if valueAffectedByUnknown(a, v, u) {
				add(u)
			}
		case *graph.Check:
			affected := u.Extent >= graph.ConstructExtent || (v.Kind == "condition" && u.Site == v.Span)
			if !affected {
				for _, opnd := range v.Operands {
					if valueAffectedByUnknown(a, opnd, u) {
						affected = true
						break
					}
				}
			}
			if !affected {
				for _, ctrl := range v.Controls {
					if valueAffectedByUnknown(a, ctrl, u) {
						affected = true
						break
					}
				}
			}
			if affected {
				add(u)
			}
		case *graph.Path:
			if (u.Call != nil && slices.Contains(v.Assumptions, u.Call)) || (v.Unknown && u.Extent >= graph.ConstructExtent) {
				add(u)
			}
		case *graph.Loop:
			affected := u.Extent >= graph.ConstructExtent || valueAffectedByUnknown(a, v.Element, u) || valueAffectedByUnknown(a, v.Guard, u)
			if !affected {
				for _, c := range v.Checks {
					for _, opnd := range c.Operands {
						if valueAffectedByUnknown(a, opnd, u) {
							affected = true
							break
						}
					}
				}
			}
			if affected {
				add(u)
			}
		case *graph.Effect:
			if (item.owner != nil && u.Call == item.owner) || valueAffectedByUnknown(a, v.Subject, u) || u.Extent == graph.DeclarationExtent {
				add(u)
			}
		case *constraintObservation:
			if (v.operation != nil && u.Call == v.operation) || valueAffectedByUnknown(a, v.result, u) || valueAffectedByUnknown(a, v.expected, u) || u.Extent >= graph.ConstructExtent {
				add(u)
			}
		}
	}
	if op, ok := item.raw.(*graph.Operation); ok {
		if info := a.insights(match)[op]; info != nil {
			for _, note := range info.incompleteNotes {
				addEntry(note)
			}
		}
	}
	return out
}

func valueAffectedByUnknown(a *arena, v *graph.Value, u *graph.Unknown) bool {
	if v == nil || u == nil {
		return false
	}
	if v.Origin != nil && u.Call != nil && v.Origin == u.Call {
		return true
	}
	if u.Extent >= graph.ConstructExtent {
		return v.Unknown
	}
	return a.unknownReaches(u, v) == query.True
}

func checkRole(c *graph.Check) string {
	if c.Kind == "condition" {
		return "condition"
	}
	return observationKind(c)
}

func checkSignature(c *graph.Check) string {
	if len(c.Operands) == 0 {
		return ""
	}
	return valueRootKey(c.Operands[0], 0)
}

func valueRootKey(v *graph.Value, depth int) string {
	if v == nil || depth > 8 {
		return ""
	}
	if v.Name != "" {
		return "var:" + v.Name
	}
	if v.Origin != nil {
		if s := operationSignature(v.Origin); s != "" {
			return "origin:" + s
		}
	}
	for _, d := range deps(v) {
		if k := valueRootKey(d, depth+1); k != "" {
			return k
		}
	}
	return ""
}

func operationRole(op *graph.Operation) string {
	if op.MockSetup {
		return "mock_setup"
	}
	if op.Production {
		return "production"
	}
	return "call"
}

func operationSignature(op *graph.Operation) string {
	if op.Target != "" {
		return op.Target
	}
	return op.Name
}

func valueLabel(v *graph.Value) string {
	if v.Raw != "" {
		return clip(v.Raw)
	}
	if v.Name != "" {
		return clip(v.Name)
	}
	return v.Kind
}

func valueRole(t *graph.Test, v *graph.Value) string {
	if slices.Contains(t.Parameters, v) {
		return "parameter"
	}
	if v.Origin != nil {
		return "result"
	}
	for _, c := range t.Checks {
		if len(c.Operands) > 0 && c.Operands[0] == v {
			return "subject"
		}
		if len(c.Operands) > 1 && c.Operands[1] == v {
			return "expected"
		}
	}
	for _, op := range t.Operations {
		if slices.Contains(op.Arguments, v) {
			return "argument"
		}
	}
	if _, ok := literal(v); ok {
		return "literal"
	}
	return v.Kind
}

func valueSignature(v *graph.Value) string {
	var parts []string
	if v.Name != "" {
		parts = append(parts, "name="+v.Name)
	}
	if v.Origin != nil {
		if s := operationSignature(v.Origin); s != "" {
			parts = append(parts, "origin="+s)
		}
	}
	if len(parts) == 0 && v.Kind != "" {
		parts = append(parts, "kind="+v.Kind)
	}
	return strings.Join(parts, ";")
}

func pathLabel(i int, p *graph.Path) string {
	if p.Guard != nil && p.Guard.Raw != "" {
		return fmt.Sprintf("path#%d(%s)", i, clip(p.Guard.Raw))
	}
	return fmt.Sprintf("path#%d", i)
}

func pathRole(p *graph.Path) string {
	switch {
	case p.HasCaughtFailure():
		return "caught_failure"
	case p.InRegion("handler"):
		return "handler_path"
	case p.HasExit("return"):
		return "early_return"
	case p.InRegion("branch"):
		return "conditional"
	case p.IsSuccessful():
		return "successful"
	default:
		return "path"
	}
}

func pathSignature(p *graph.Path) string {
	if p.Guard != nil && p.Guard.Raw != "" {
		return pathRole(p) + ":" + clip(p.Guard.Raw)
	}
	return pathRole(p)
}

func pathSpan(t *graph.Test, p *graph.Path) graph.Span {
	if len(p.Steps) > 0 {
		return p.Steps[0]
	}
	return t.Span
}

func loopLabel(i int, l *graph.Loop) string {
	if l.Element != nil && l.Element.Name != "" {
		return fmt.Sprintf("loop#%d(%s)", i, clip(l.Element.Name))
	}
	return fmt.Sprintf("loop#%d", i)
}

func loopRole(l *graph.Loop) string {
	if l.Items {
		return "items"
	}
	return "loop"
}

func loopSignature(l *graph.Loop) string {
	if l.Element != nil {
		return valueRootKey(l.Element, 0)
	}
	return ""
}

func effectLabel(e *graph.Effect) string {
	if e.Subject != nil && valueLabel(e.Subject) != "" {
		return fmt.Sprintf("%s(%s)", e.Kind, valueLabel(e.Subject))
	}
	return e.Kind
}

func effectSignature(e *graph.Effect, owner *graph.Operation) string {
	var parts []string
	if e.Kind != "" {
		parts = append(parts, "kind="+e.Kind)
	}
	if e.Subject != nil {
		if k := valueRootKey(e.Subject, 0); k != "" {
			parts = append(parts, "subject="+k)
		}
	}
	if owner != nil {
		if s := operationSignature(owner); s != "" {
			parts = append(parts, "op="+s)
		}
	}
	return strings.Join(parts, ";")
}

func constraintObservationLabel(co *constraintObservation) string {
	if co.check != nil && co.check.Expr != "" {
		return clip(co.check.Expr)
	}
	if co.result != nil {
		return fmt.Sprintf("%s(%s)", co.kind, valueLabel(co.result))
	}
	return co.kind
}

func constraintObservationSignature(co *constraintObservation) string {
	var parts []string
	if co.operation != nil {
		if s := operationSignature(co.operation); s != "" {
			parts = append(parts, "op="+s)
		}
	}
	if co.result != nil {
		if k := valueRootKey(co.result, 0); k != "" {
			parts = append(parts, "res="+k)
		}
	}
	return strings.Join(parts, ";")
}

// DiffFacts aligns entities of two FactReports structurally by kind, role, and
// operand/origin shape, reporting unmatched entities, shifted roles, and every
// fact whose truth value differs (with unknown counted as a value).
func DiffFacts(left, right *FactReport) *FactDiff {
	out := &FactDiff{
		Left:  left.Path + "::" + left.Test,
		Right: right.Path + "::" + right.Test,
	}

	groupByKind := func(rep *FactReport) map[string][]EntityFacts {
		m := map[string][]EntityFacts{}
		for _, e := range rep.Entities {
			m[e.Kind] = append(m[e.Kind], e)
		}
		return m
	}
	lg := groupByKind(left)
	rg := groupByKind(right)

	type alignedPair struct {
		left  EntityFacts
		right EntityFacts
	}
	var pairs []alignedPair
	alignedLeftOfRight := map[string]string{} // rightRef -> leftRef
	alignedRightOfLeft := map[string]string{} // leftRef -> rightRef
	alignedOpSigs := map[string]bool{}
	alignedValSigs := map[string]bool{}

	recordPair := func(l, r EntityFacts) {
		lref := fmt.Sprintf("%s#%d", l.Kind, l.Index)
		rref := fmt.Sprintf("%s#%d", r.Kind, r.Index)
		alignedLeftOfRight[rref] = lref
		alignedRightOfLeft[lref] = rref
		pairs = append(pairs, alignedPair{left: l, right: r})
		shifted := l.Index != r.Index
		out.Alignments = append(out.Alignments, EntityAlignment{
			Kind:       l.Kind,
			LeftIndex:  l.Index,
			RightIndex: r.Index,
			LeftLabel:  l.Label,
			RightLabel: r.Label,
			Shifted:    shifted,
		})
		if shifted {
			out.Warnings = append(out.Warnings, fmt.Sprintf("alignment note: shifted %s#%d -> %s#%d (%s vs %s)", l.Kind, l.Index, r.Kind, r.Index, l.Label, r.Label))
		}
		if l.Kind == "Operation" && l.Signature != "" {
			alignedOpSigs[l.Signature] = true
		}
		if l.Kind == "Value" && l.Signature != "" {
			alignedValSigs[l.Signature] = true
		}
	}

	type matchCandidate struct {
		li, ri int
		score  int
		dist   int
	}
	matchKind := func(kind string, minScore int, scoreFn func(l, r EntityFacts) int) (unmatchedL, unmatchedR []EntityFacts) {
		ls := lg[kind]
		rs := rg[kind]
		var cands []matchCandidate
		for li, l := range ls {
			for ri, r := range rs {
				sc := scoreFn(l, r)
				if sc >= minScore {
					d := l.Index - r.Index
					if d < 0 {
						d = -d
					}
					cands = append(cands, matchCandidate{li: li, ri: ri, score: sc, dist: d})
				}
			}
		}
		slices.SortFunc(cands, func(a, b matchCandidate) int {
			if a.score != b.score {
				return b.score - a.score
			}
			if a.dist != b.dist {
				return a.dist - b.dist
			}
			if a.li != b.li {
				return a.li - b.li
			}
			return a.ri - b.ri
		})
		usedL := make([]bool, len(ls))
		usedR := make([]bool, len(rs))
		for _, c := range cands {
			if usedL[c.li] || usedR[c.ri] {
				continue
			}
			usedL[c.li] = true
			usedR[c.ri] = true
			recordPair(ls[c.li], rs[c.ri])
		}
		for i, l := range ls {
			if !usedL[i] {
				unmatchedL = append(unmatchedL, l)
			}
		}
		for i, r := range rs {
			if !usedR[i] {
				unmatchedR = append(unmatchedR, r)
			}
		}
		return unmatchedL, unmatchedR
	}

	recordUnmatched := func(kind string, ul, ur []EntityFacts) {
		for _, l := range ul {
			out.Unmatched = append(out.Unmatched, UnmatchedEntity{Side: "left", Kind: kind, Index: l.Index, Label: l.Label})
		}
		for _, r := range ur {
			out.Unmatched = append(out.Unmatched, UnmatchedEntity{Side: "right", Kind: kind, Index: r.Index, Label: r.Label})
		}
		if len(ul) > 0 || len(ur) > 0 {
			out.Warnings = append(out.Warnings, fmt.Sprintf("alignment warning: unmatched %s entities (%d left, %d right)", kind, len(ul), len(ur)))
		}
	}

	// 1. Test (always align singleton Test#0 <-> Test#0).
	if len(lg["Test"]) > 0 && len(rg["Test"]) > 0 {
		recordPair(lg["Test"][0], rg["Test"][0])
	}

	// 2. Operation: align by target/name signature and label.
	uOpL, uOpR := matchKind("Operation", 4, func(l, r EntityFacts) int {
		sc := 0
		if l.Signature != "" && l.Signature == r.Signature {
			sc += 8
		}
		if l.Label != "" && l.Label == r.Label {
			sc += 4
		}
		if l.Role != "" && l.Role == r.Role {
			sc += 2
		}
		return sc
	})
	recordUnmatched("Operation", uOpL, uOpR)

	// 3. Value (Pass 1): align by variable name, aligned origin, or exact label.
	uValL, uValR := matchKind("Value", 4, func(l, r EntityFacts) int {
		sc := 0
		if l.Signature != "" && l.Signature == r.Signature && !strings.HasPrefix(l.Signature, "kind=") {
			sc += 8
		}
		ln, lo := sigToken(l.Signature, "name="), sigToken(l.Signature, "origin=")
		rn, ro := sigToken(r.Signature, "name="), sigToken(r.Signature, "origin=")
		if ln != "" && ln == rn {
			sc += 5
		}
		if lo != "" && lo == ro {
			sc += 5
		}
		if l.Label != "" && l.Label == r.Label {
			sc += 4
		}
		if l.Role != "" && l.Role == r.Role && l.Role != "literal" {
			sc += 2
		}
		return sc
	})

	sharedContext := len(alignedOpSigs) > 0 || len(alignedValSigs) > 0 || (len(lg["Operation"]) == 0 && len(rg["Operation"]) == 0 && len(lg["Value"]) > 0 && len(rg["Value"]) > 0 && len(pairs) > 1)

	// 4. Check: align by exact expression, aligned subject/operation relation, or subject root.
	uChkL, uChkR := matchKind("Check", 5, func(l, r EntityFacts) int {
		sc := 0
		if l.Label != "" && l.Label == r.Label {
			sc += 10
		}
		if l.Signature != "" && l.Signature == r.Signature {
			sc += 6
		}
		if checkSharesAlignedTarget(l, r, alignedRightOfLeft) {
			sc += 5
		}
		if l.Role != "" && l.Role == r.Role {
			sc += 2
		}
		return sc
	})
	// Fallback: if both tests share aligned setup (operations/values) and have a
	// single remaining check on each side (e.g., assert True vs assert x == 1),
	// align them so the diff surfaces the weak-vs-strong check contrast.
	if sharedContext && len(uChkL) == 1 && len(uChkR) == 1 {
		recordPair(uChkL[0], uChkR[0])
		uChkL, uChkR = nil, nil
	}
	recordUnmatched("Check", uChkL, uChkR)

	// 4b. Value (Pass 2): align unmatched operand Values only when aligned Checks
	// induce a strictly unique 1-to-1 correspondence across all aligned slots.
	if len(uValL) > 0 && len(uValR) > 0 {
		uValLByRef := make(map[string]EntityFacts, len(uValL))
		for _, v := range uValL {
			uValLByRef[fmt.Sprintf("Value#%d", v.Index)] = v
		}
		uValRByRef := make(map[string]EntityFacts, len(uValR))
		for _, v := range uValR {
			uValRByRef[fmt.Sprintf("Value#%d", v.Index)] = v
		}
		rightCands := map[string]map[string]bool{}
		leftCands := map[string]map[string]bool{}
		for _, p := range pairs {
			if p.left.Kind != "Check" || len(p.left.Operands) == 0 || len(p.left.Operands) != len(p.right.Operands) {
				continue
			}
			for slot := range p.left.Operands {
				lref := p.left.Operands[slot]
				rref := p.right.Operands[slot]
				if lref == "" || rref == "" {
					continue
				}
				if _, alreadyL := alignedRightOfLeft[lref]; alreadyL {
					continue
				}
				if _, alreadyR := alignedLeftOfRight[rref]; alreadyR {
					continue
				}
				if _, okL := uValLByRef[lref]; !okL {
					continue
				}
				if _, okR := uValRByRef[rref]; !okR {
					continue
				}
				if rightCands[lref] == nil {
					rightCands[lref] = map[string]bool{}
				}
				rightCands[lref][rref] = true
				if leftCands[rref] == nil {
					leftCands[rref] = map[string]bool{}
				}
				leftCands[rref][lref] = true
			}
		}
		ambiguousSlots := false
		for _, v := range uValL {
			lref := fmt.Sprintf("Value#%d", v.Index)
			rc := rightCands[lref]
			if len(rc) == 0 {
				continue
			}
			if len(rc) > 1 {
				ambiguousSlots = true
				continue
			}
			var rref string
			for k := range rc {
				rref = k
			}
			if len(leftCands[rref]) != 1 {
				ambiguousSlots = true
				continue
			}
			recordPair(uValLByRef[lref], uValRByRef[rref])
			delete(uValLByRef, lref)
			delete(uValRByRef, rref)
		}
		if ambiguousSlots {
			out.Warnings = append(out.Warnings, "alignment warning: ambiguous operand-slot correspondence left unmatched")
		}
		var remL, remR []EntityFacts
		for _, v := range uValL {
			if _, still := uValLByRef[fmt.Sprintf("Value#%d", v.Index)]; still {
				remL = append(remL, v)
			}
		}
		for _, v := range uValR {
			if _, still := uValRByRef[fmt.Sprintf("Value#%d", v.Index)]; still {
				remR = append(remR, v)
			}
		}
		uValL, uValR = remL, remR
	}
	recordUnmatched("Value", uValL, uValR)

	nonTestAligned := 0
	for _, a := range out.Alignments {
		if a.Kind != "Test" {
			nonTestAligned++
		}
	}

	// 5. ConstraintObservation, Effect, Loop, Path.
	uCoL, uCoR := matchKind("ConstraintObservation", 6, func(l, r EntityFacts) int {
		sc := 0
		if l.Signature != "" && l.Signature == r.Signature {
			sc += 8
		}
		if l.Label != "" && l.Label == r.Label {
			sc += 4
		}
		if l.Role != "" && l.Role == r.Role {
			sc += 2
		}
		return sc
	})
	recordUnmatched("ConstraintObservation", uCoL, uCoR)

	uEffL, uEffR := matchKind("Effect", 4, func(l, r EntityFacts) int {
		sc := 0
		if l.Signature != "" && l.Signature == r.Signature {
			sc += 8
		}
		if l.Label != "" && l.Label == r.Label {
			sc += 4
		}
		if l.Role != "" && l.Role == r.Role {
			sc += 2
		}
		return sc
	})
	recordUnmatched("Effect", uEffL, uEffR)

	uLoopL, uLoopR := matchKind("Loop", 4, func(l, r EntityFacts) int {
		sc := 0
		if l.Signature != "" && l.Signature == r.Signature {
			sc += 6
		}
		if l.Label != "" && l.Label == r.Label {
			sc += 4
		}
		if l.Role != "" && l.Role == r.Role {
			sc += 2
		}
		return sc
	})
	if nonTestAligned > 0 && len(uLoopL) == 1 && len(uLoopR) == 1 {
		recordPair(uLoopL[0], uLoopR[0])
		uLoopL, uLoopR = nil, nil
	}
	recordUnmatched("Loop", uLoopL, uLoopR)

	// Only align paths if the two tests share at least one aligned non-Test entity
	// (or neither test has any operations/values/checks at all).
	hasBody := len(lg["Operation"])+len(lg["Value"])+len(lg["Check"])+len(rg["Operation"])+len(rg["Value"])+len(rg["Check"]) > 0
	if !hasBody || nonTestAligned > 0 {
		uPathL, uPathR := matchKind("Path", 4, func(l, r EntityFacts) int {
			sc := 0
			if l.Signature != "" && l.Signature == r.Signature {
				sc += 4
			}
			if l.Role != "" && l.Role == r.Role {
				sc += 2
			}
			return sc
		})
		recordUnmatched("Path", uPathL, uPathR)
	} else {
		recordUnmatched("Path", lg["Path"], rg["Path"])
	}

	if hasBody && nonTestAligned == 0 {
		out.Warnings = append(out.Warnings, "alignment warning: tests appear structurally unrelated (0 aligned entities)")
	}

	if left.Truncated || right.Truncated {
		out.Warnings = append(out.Warnings, "alignment warning: fact comparison is incomplete because one or both reports were truncated")
	}

	// Sort alignments deterministically for stable diff output.
	slices.SortFunc(pairs, func(a, b alignedPair) int {
		if a.left.Kind != b.left.Kind {
			return strings.Compare(a.left.Kind, b.left.Kind)
		}
		if a.left.Index != b.left.Index {
			return a.left.Index - b.left.Index
		}
		return a.right.Index - b.right.Index
	})

	for _, p := range pairs {
		le, re := p.left, p.right
		lf := indexFactEntries(le.Facts, nil)
		rf := indexFactEntries(re.Facts, alignedLeftOfRight)
		fkeys := map[string]bool{}
		for fk := range lf {
			fkeys[fk] = true
		}
		for fk := range rf {
			fkeys[fk] = true
		}
		for _, fk := range slices.Sorted(mapsKeys(fkeys)) {
			lt, lok := lf[fk]
			if !lok {
				lt = TruthAbsent
			}
			rt, rok := rf[fk]
			if !rok {
				rt = TruthAbsent
			}
			if lt != rt {
				fname, farg, _ := strings.Cut(fk, "\x00")
				row := FactDiffRow{
					EntityKind:  le.Kind,
					EntityIndex: le.Index,
					Fact:        fname,
					Arg:         farg,
					Left:        lt,
					Right:       rt,
				}
				if le.Index != re.Index {
					row.RightIndex = re.Index
					row.Shifted = true
				}
				out.Diffs = append(out.Diffs, row)
			}
		}
	}
	return out
}

func sigToken(sig, prefix string) string {
	for _, part := range strings.Split(sig, ";") {
		if v, ok := strings.CutPrefix(part, prefix); ok {
			return v
		}
	}
	return ""
}

func checkSharesAlignedTarget(l, r EntityFacts, alignedRightOfLeft map[string]string) bool {
	lTargets := map[string]bool{}
	for _, f := range l.Facts {
		if f.Truth != query.True || f.Arg == "" {
			continue
		}
		if mapped, ok := alignedRightOfLeft[f.Arg]; ok {
			lTargets[mapped] = true
		}
	}
	for _, f := range r.Facts {
		if f.Truth == query.True && lTargets[f.Arg] {
			return true
		}
	}
	return false
}

func indexFactEntries(entries []FactEntry, remap map[string]string) map[string]query.Truth {
	m := make(map[string]query.Truth, len(entries))
	for _, e := range entries {
		arg := canonicalizeArg(e.Arg, remap)
		m[e.Name+"\x00"+arg] = e.Truth
	}
	return m
}

func canonicalizeArg(arg string, remap map[string]string) string {
	if arg == "" || len(remap) == 0 {
		return arg
	}
	if mapped, ok := remap[arg]; ok {
		return mapped
	}
	if strings.Contains(arg, ", ") {
		parts := strings.Split(arg, ", ")
		changed := false
		for i, p := range parts {
			if mapped, ok := remap[p]; ok {
				parts[i] = mapped
				changed = true
			}
		}
		if changed {
			return strings.Join(parts, ", ")
		}
	}
	return arg
}

func mapsKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// WhyNotBinding summarizes one candidate binding evaluated for a rule.
type WhyNotBinding struct {
	SubjectID       string         `json:"subject_id"`
	Label           string         `json:"label"`
	Span            graph.Span     `json:"span"`
	Truth           query.Truth    `json:"truth"`
	Decisive        *query.Step    `json:"decisive,omitempty"`
	Blocking        []UnknownEntry `json:"blocking,omitempty"`
	Steps           []query.Step   `json:"steps,omitempty"`
	ProofTruncated  bool           `json:"proof_truncated,omitempty"`
	BudgetExhausted bool           `json:"budget_exhausted,omitempty"`
}

// WhyNotReport explains why a rule matched or stayed silent on one test.
type WhyNotReport struct {
	RuleID            string          `json:"rule_id"`
	Path              string          `json:"path"`
	Test              string          `json:"test"`
	Skipped           bool            `json:"skipped,omitempty"`
	Incomplete        bool            `json:"incomplete,omitempty"`
	BindingsTruncated bool            `json:"bindings_truncated,omitempty"`
	BudgetExhausted   bool            `json:"budget_exhausted,omitempty"`
	Bindings          []WhyNotBinding `json:"bindings"`
	Unknowns          []UnknownEntry  `json:"unknowns,omitempty"`
}

const maxWhyNotBindings = 64

func unknownEntryFrom(u *graph.Unknown) UnknownEntry {
	e := UnknownEntry{
		Reason: u.Reason,
		Extent: u.Extent.String(),
		Span:   u.Site,
	}
	if u.Call != nil {
		if u.Call.Name != "" {
			e.Call = u.Call.Name
		} else if u.Call.Target != "" {
			e.Call = u.Call.Target
		}
	}
	return e
}

func blockingUnknownsForBinding(a *arena, match *graph.Test, raw any, truth query.Truth, decisive *query.Step) []UnknownEntry {
	if truth != query.Unknown || len(match.Unknowns) == 0 {
		return nil
	}
	// Missing references and budget exhaustion are self-contained causes;
	// never blame an unrelated call in the declaration.
	if decisive != nil && (decisive.Op == "ref" || decisive.Op == "budget") {
		return nil
	}
	var out []UnknownEntry
	seen := map[UnknownEntry]bool{}
	add := func(u *graph.Unknown) {
		e := unknownEntryFrom(u)
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	for _, u := range match.Unknowns {
		switch v := raw.(type) {
		case *constraintObservation:
			if (v.operation != nil && u.Call == v.operation) || valueAffectedByUnknown(a, v.result, u) || valueAffectedByUnknown(a, v.expected, u) || u.Extent >= graph.ConstructExtent {
				add(u)
			}
		case *graph.Operation:
			if u.Call == v || u.Extent == graph.DeclarationExtent || (v.Unknown && u.Site == v.Span) {
				add(u)
			} else if info := a.insights(match)[v]; info != nil && slices.Contains(info.incompleteCauses, u) {
				add(u)
			} else {
				for _, res := range v.Results {
					if valueAffectedByUnknown(a, res, u) {
						add(u)
						break
					}
				}
			}
		case *graph.Value:
			if valueAffectedByUnknown(a, v, u) || u.Extent >= graph.ConstructExtent {
				add(u)
			}
		case *observation:
			if valueAffectedByUnknown(a, v.result, u) || u.Extent >= graph.ConstructExtent {
				add(u)
			}
		case *graph.Check:
			affected := u.Extent >= graph.ConstructExtent || (v.Kind == "condition" && u.Site == v.Span)
			if !affected {
				for _, opnd := range v.Operands {
					if valueAffectedByUnknown(a, opnd, u) {
						affected = true
						break
					}
				}
			}
			if affected {
				add(u)
			}
		case *graph.Path:
			if (u.Call != nil && slices.Contains(v.Assumptions, u.Call)) || (v.Unknown && u.Extent >= graph.ConstructExtent) {
				add(u)
			}
		}
	}
	return out
}

// ExplainRule replays one rule against PATH::TEST using the full repository
// snapshot (including cross-file support definitions) and production evaluation
// semantics, returning each candidate binding with its structural decisive cause.
func ExplainRule(p *query.Plan, o Options, ruleID, target string) (*WhyNotReport, error) {
	filePath, testName, ok := strings.Cut(target, "::")
	if !ok || filePath == "" || testName == "" {
		return nil, fmt.Errorf("expected PATH::TEST, got %q", target)
	}
	filePath = filepath.ToSlash(filepath.Clean(filePath))

	var ruleScope string
	for _, r := range p.Rules {
		if r.ID == ruleID {
			ruleScope = r.Scope
			break
		}
	}
	if ruleScope == "" {
		return nil, fmt.Errorf("unknown rule %q", ruleID)
	}
	if ruleScope != "test" && ruleScope != "assertion" {
		return nil, fmt.Errorf("rule %s has scope %s (explain --rule supports test and assertion scopes)", ruleID, ruleScope)
	}

	conventions := o.Frameworks
	if conventions == nil {
		conventions = frameworks.Builtin()
	}
	snap, err := snapshotOf("", []string{filePath}, o.Workers, conventions, nil)
	if err != nil {
		return nil, err
	}
	if err := snap.finish(); err != nil {
		return nil, err
	}
	if _, exists := snap.files[filePath]; !exists {
		return nil, fmt.Errorf("file %q not found in tracked sources", filePath)
	}
	tests := snap.lower(filePath)
	match := findTestByName(tests, testName)
	if match == nil {
		return nil, fmt.Errorf("test %q not found in %s", testName, filePath)
	}

	rep := &WhyNotReport{
		RuleID:  ruleID,
		Path:    filePath,
		Test:    match.Name,
		Skipped: match.Skipped,
	}
	for _, u := range match.Unknowns {
		rep.Unknowns = append(rep.Unknowns, unknownEntryFrom(u))
	}
	if match.Skipped {
		return rep, nil
	}

	a := newArena()
	a.domains = fileDomains(tests)
	a.tracked = snap.tracked
	root := a.wrap(match)

	appendTrace := func(tr query.TraceResult) {
		rep.Incomplete = rep.Incomplete || tr.Incomplete
		rep.BindingsTruncated = rep.BindingsTruncated || tr.BindingsTruncated
		rep.BudgetExhausted = rep.BudgetExhausted || tr.BudgetExhausted
		for _, tb := range tr.Bindings {
			if len(rep.Bindings) >= maxWhyNotBindings {
				rep.BindingsTruncated = true
				continue
			}
			rep.Bindings = append(rep.Bindings, WhyNotBinding{
				SubjectID:       tb.Subject.ID,
				Label:           clip(evidence(tb.Subject.Data)),
				Span:            location(tb.Subject.Data),
				Truth:           tb.Truth,
				Decisive:        tb.Decisive,
				Blocking:        blockingUnknownsForBinding(a, match, tb.Subject.Data, tb.Truth, tb.Decisive),
				Steps:           tb.Steps,
				ProofTruncated:  tb.ProofTruncated,
				BudgetExhausted: tb.BudgetExhausted,
			})
		}
	}

	switch ruleScope {
	case "test":
		tr, err := p.TraceRule(ruleID, "test", fields{"test": root}, a.fact)
		if err != nil {
			return nil, err
		}
		appendTrace(tr)
	case "assertion":
		for _, c := range match.Checks {
			check := a.wrap(c)
			roots := fields{"test": root, "assertion": check, "actual": check.Fields["subject"], "expected": check.Fields["expected"]}
			tr, err := p.TraceRule(ruleID, "assertion", roots, a.fact)
			if err != nil {
				return nil, err
			}
			appendTrace(tr)
		}
	}
	return rep, nil
}

// ExampleFailure records one inline rule example whose outcome differed from its expectation.
type ExampleFailure struct {
	RuleID  string `json:"rule_id"`
	Example string `json:"example"`
	Surface string `json:"surface"`
	Expect  string `json:"expect"`
	Got     string `json:"got"`
	Detail  string `json:"detail,omitempty"`
}

// RuleExampleCoverage reports live-catalog and capability-matrix example
// coverage for one rule.
type RuleExampleCoverage struct {
	RuleID              string            `json:"rule_id"`
	Scope               string            `json:"scope"`
	Examples            int               `json:"examples"`
	HasMatch            bool              `json:"has_match"`
	HasControl          bool              `json:"has_control"`
	HasUnknown          bool              `json:"has_unknown"`
	SupportedSurfaces   []string          `json:"supported_surfaces"`
	UnsupportedSurfaces map[string]string `json:"unsupported_surfaces,omitempty"`
	CoveredSurfaces     []string          `json:"covered_surfaces,omitempty"`
	UnknownSurfaces     []string          `json:"unknown_surfaces,omitempty"`
	MissingSurfaces     []string          `json:"missing_surfaces,omitempty"`
}

// ExampleTestReport summarizes running inline rule examples in memory.
type ExampleTestReport struct {
	Total    int                   `json:"total"`
	Passed   int                   `json:"passed"`
	Failures []ExampleFailure      `json:"failures,omitempty"`
	Coverage []RuleExampleCoverage `json:"coverage,omitempty"`
}

// TestRuleExamples runs every inline example on every rule in p in memory,
// without touching disk or executing scanned code. Outcomes (match, clear,
// unknown) are derived independently for ONLY the selected rule and target
// declaration under production scope (test, assertion, family, change) and
// structured witness semantics, checked against the capability matrix.
func TestRuleExamples(p *query.Plan, o Options) (*ExampleTestReport, error) {
	conventions := o.Frameworks
	if conventions == nil {
		conventions = frameworks.Builtin()
	}
	reg := Registry()
	allSurfaces := graph.SurfacesWith(conventions)
	allSurfaceNames := make([]string, 0, len(allSurfaces))
	surfaceCaps := map[string]map[string]graph.CapabilityStatus{}
	for _, s := range allSurfaces {
		allSurfaceNames = append(allSurfaceNames, s.Name)
		surfaceCaps[s.Name] = s.Capabilities
	}
	factSurfaces := make(map[string][]string, len(reg.FactDocs)+1)
	factReasons := make(map[string]map[string]string, len(reg.FactDocs)+1)
	for name, meta := range reg.FactDocs {
		if meta.Capability == "" {
			continue
		}
		var surfs []string
		reasons := map[string]string{}
		for _, s := range allSurfaces {
			if st, exists := s.Capabilities[meta.Capability]; !exists || st.Supported {
				surfs = append(surfs, s.Name)
			} else if st.Reason != "" {
				reasons[s.Name] = st.Reason
			}
		}
		factSurfaces[name] = surfs
		if len(reasons) > 0 {
			factReasons[name] = reasons
		}
	}
	applyConstruct := func(key, parentCap, construct string) {
		stBySurf := graph.ConstructSupport(construct, conventions)
		var surfs []string
		reasons := map[string]string{}
		for _, s := range allSurfaces {
			if pst, ok := s.Capabilities[parentCap]; ok && !pst.Supported {
				if pst.Reason != "" {
					reasons[s.Name] = pst.Reason
				}
				continue
			}
			if st, ok := stBySurf[s.Name]; ok && st.Supported {
				surfs = append(surfs, s.Name)
			} else if st.Reason != "" {
				reasons[s.Name] = st.Reason
			}
		}
		factSurfaces[key] = surfs
		if len(reasons) > 0 {
			factReasons[key] = reasons
		}
	}
	applyConstruct("truncating_loop", "branches_and_loops", "truncating_loop")
	applyConstruct("varying_input", "declared_rows", "parameter_uses")
	applyConstruct("field:parameters", "declared_rows", "parameter_uses")
	rep := &ExampleTestReport{}
	for _, rule := range p.Rules {
		if len(o.Rules) > 0 && !slices.Contains(o.Rules, rule.ID) {
			continue
		}
		supportedSurfaces, unsupportedSurfaces := p.RuleSurfaceSupport(rule.ID, allSurfaceNames, factSurfaces, factReasons)
		cov := RuleExampleCoverage{
			RuleID:              rule.ID,
			Scope:               rule.Scope,
			Examples:            len(rule.Examples),
			SupportedSurfaces:   supportedSurfaces,
			UnsupportedSurfaces: unsupportedSurfaces,
		}
		if o.RequireExamples && len(rule.Examples) == 0 {
			rep.Total++
			rep.Failures = append(rep.Failures, ExampleFailure{
				RuleID: rule.ID,
				Expect: "examples",
				Got:    "no_examples",
				Detail: "rule has no inline examples",
			})
			cov.MissingSurfaces = append([]string(nil), supportedSurfaces...)
			rep.Coverage = append(rep.Coverage, cov)
			continue
		}
		surfMatch := map[string]bool{}
		surfControl := map[string]bool{}
		surfUnknown := map[string]bool{}
		for _, ex := range rule.Examples {
			switch ex.Expect {
			case "match":
				cov.HasMatch = true
			case "clear":
				cov.HasControl = true
			case "unknown":
				cov.HasUnknown = true
			}
			rep.Total++
			fail := func(got, detail string) {
				rep.Failures = append(rep.Failures, ExampleFailure{
					RuleID:  rule.ID,
					Example: ex.Name,
					Surface: ex.Surface,
					Expect:  ex.Expect,
					Got:     got,
					Detail:  detail,
				})
			}
			if _, ok := surfaceCaps[ex.Surface]; !ok {
				fail("invalid_surface", fmt.Sprintf("unknown surface %q", ex.Surface))
				continue
			}
			if ex.Expect == "match" && !slices.Contains(supportedSurfaces, ex.Surface) {
				fail("unsupported_surface", fmt.Sprintf("surface %q is not supported for rule %s", ex.Surface, rule.ID))
				continue
			}

			parseFiles := func(raw map[string]string) (*graph.Index, map[string]bool, []string, bool) {
				idx := &graph.Index{Frameworks: conventions}
				tracked := map[string]bool{}
				paths := make([]string, 0, len(raw))
				norm := make(map[string]string, len(raw))
				rawKeys := make([]string, 0, len(raw))
				for k := range raw {
					rawKeys = append(rawKeys, k)
				}
				slices.Sort(rawKeys)
				for _, rawPath := range rawKeys {
					fpath := query.NormalizeExamplePath(rawPath)
					if _, dup := norm[fpath]; dup {
						fail("error", fmt.Sprintf("duplicate normalized example path %q", fpath))
						return nil, nil, nil, false
					}
					norm[fpath] = raw[rawPath]
					tracked[fpath] = true
					paths = append(paths, fpath)
				}
				slices.Sort(paths)
				for _, fpath := range paths {
					if err := idx.Add(fpath, []byte(norm[fpath])); err != nil {
						fail("error", fmt.Sprintf("%s: %v", fpath, err))
						return nil, nil, nil, false
					}
					if idx.HasParseError(fpath) {
						fail("parse_error", fmt.Sprintf("syntax error in %s", fpath))
						return nil, nil, nil, false
					}
				}
				return idx, tracked, paths, true
			}

			idx, tracked, paths, ok := parseFiles(ex.Files)
			if !ok {
				continue
			}

			lower := idx.Lowerer(tracked)
			testsByFile := map[string][]*graph.Test{}
			var allTests []*graph.Test
			for _, fpath := range paths {
				ft := lower(fpath)
				testsByFile[fpath] = ft
				allTests = append(allTests, ft...)
			}
			if len(allTests) == 0 {
				fail("no_tests", "no test declarations discovered")
				continue
			}

			var targets []*graph.Test
			if ex.Target != "" {
				tPath, tName, ok := strings.Cut(ex.Target, "::")
				if !ok || tPath == "" || tName == "" {
					fail("invalid_target", fmt.Sprintf("expected PATH::TEST, got %q", ex.Target))
					continue
				}
				tPath = query.NormalizeExamplePath(tPath)
				match := findTestByName(testsByFile[tPath], tName)
				if match == nil {
					fail("missing_target", fmt.Sprintf("test %q not found in %s", tName, tPath))
					continue
				}
				targets = []*graph.Test{match}
			} else {
				targets = allTests
			}

			surfaceMismatch := false
			for _, t := range targets {
				if t.Lang != ex.Surface {
					fail("surface_mismatch", fmt.Sprintf("declared surface %q, parsed %q in %s", ex.Surface, t.Lang, t.Path))
					surfaceMismatch = true
					break
				}
			}
			if surfaceMismatch {
				continue
			}

			var findings []Finding
			ruleUnknown := false
			dummyReport := &Report{Run: Run{Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}}}
			recordEval := func(g *Group, a *arena, res query.Result) {
				if res.Unknown > 0 {
					ruleUnknown = true
				}
				if len(res.Matches) > 0 {
					dummyReport.collect(g, a, res)
				}
			}

			evalErr := false
			evaluated := 0
			switch rule.Scope {
			case "test":
				for _, t := range targets {
					if t.Skipped {
						continue
					}
					evaluated++
					a := newArena()
					a.domains = fileDomains(testsByFile[t.Path])
					a.tracked = tracked
					root := a.wrap(t)
					g := &Group{Declaration: t.Span, Test: t.Name}
					res, err := p.EvalRule(rule.ID, "test", fields{"test": root}, a.fact)
					if err != nil {
						fail("error", err.Error())
						evalErr = true
						break
					}
					recordEval(g, a, res)
					findings = append(findings, g.Findings...)
				}
			case "assertion":
				for _, t := range targets {
					if t.Skipped {
						continue
					}
					a := newArena()
					a.domains = fileDomains(testsByFile[t.Path])
					a.tracked = tracked
					root := a.wrap(t)
					g := &Group{Declaration: t.Span, Test: t.Name}
					for _, c := range t.Checks {
						evaluated++
						check := a.wrap(c)
						roots := fields{"test": root, "assertion": check, "actual": check.Fields["subject"], "expected": check.Fields["expected"]}
						res, err := p.EvalRule(rule.ID, "assertion", roots, a.fact)
						if err != nil {
							fail("error", err.Error())
							evalErr = true
							break
						}
						recordEval(g, a, res)
					}
					if evalErr {
						break
					}
					findings = append(findings, g.Findings...)
				}
			case "family":
				targetSet := map[*graph.Test]bool{}
				for _, t := range targets {
					targetSet[t] = true
				}
				families := map[string][]*graph.Test{}
				for _, t := range allTests {
					if key := bucket(t); key != "" {
						families[key] = append(families[key], t)
					}
				}
				for _, key := range slices.Sorted(mapsKeys(families)) {
					famTests := families[key]
					if len(famTests) < 2 {
						continue
					}
					if ex.Target != "" && !slices.ContainsFunc(famTests, func(t *graph.Test) bool { return targetSet[t] }) {
						continue
					}
					evaluated++
					a := newArena()
					a.tracked = tracked
					family := a.family(famTests)
					g := &Group{Declaration: famTests[0].Span, Test: famTests[0].Name}
					roots := fields{"family": family, "families": []*node{family}}
					res, err := p.EvalRule(rule.ID, "family", roots, a.fact)
					if err != nil {
						fail("error", err.Error())
						evalErr = true
						break
					}
					recordEval(g, a, res)
					findings = append(findings, g.Findings...)
				}
			case "change":
				if len(ex.Before) == 0 {
					fail("missing_before", "change-scope example requires before files")
					continue
				}
				beforeIdx, beforeTracked, beforePaths, ok := parseFiles(ex.Before)
				if !ok {
					continue
				}
				beforeLower := beforeIdx.Lowerer(beforeTracked)
				var beforeTests []*graph.Test
				for _, fpath := range beforePaths {
					beforeTests = append(beforeTests, beforeLower(fpath)...)
				}
				paired := pairTests(beforeTests, allTests)
				for _, t := range targets {
					prev := paired[t]
					if prev == nil {
						fail("unpaired_before", fmt.Sprintf("no matching base test for %s::%s in before files", t.Path, t.Name))
						evalErr = true
						break
					}
					change := delta(prev, t)
					if change == nil {
						continue
					}
					evaluated++
					a := newArena()
					a.tracked = tracked
					g := &Group{Declaration: t.Span, Test: t.Name}
					res, err := p.EvalRule(rule.ID, "change", a.revision(change), a.fact)
					if err != nil {
						fail("error", err.Error())
						evalErr = true
						break
					}
					recordEval(g, a, res)
					findings = append(findings, g.Findings...)
				}
			default:
				fail("unsupported_scope", fmt.Sprintf("scope %q not supported by inline rule examples", rule.Scope))
				continue
			}
			if evalErr {
				continue
			}
			if evaluated == 0 {
				fail("no_evaluated_targets", "rule was never evaluated (all targets skipped or no applicable scope inputs)")
				continue
			}

			// Derive actual outcome independently of ex.Expect.
			got := "clear"
			if len(findings) > 0 {
				got = "match"
			} else if ruleUnknown {
				got = "unknown"
			}
			if got != ex.Expect {
				fail(got, "")
				continue
			}
			needWitness := ex.WitnessType != "" || ex.WitnessValue != nil
			if got == "match" && (ex.Span != "" || needWitness) {
				wantSpan := ex.Span
				if i := strings.LastIndexByte(wantSpan, ':'); i > 0 {
					wantSpan = query.NormalizeExamplePath(wantSpan[:i]) + wantSpan[i:]
				}
				matchedEvidence := false
				for _, f := range findings {
					spanOK := wantSpan == "" || fmt.Sprintf("%s:%d", f.Span.Path, f.Span.Line) == wantSpan
					witnessOK := true
					if needWitness {
						if f.Witness == nil {
							witnessOK = false
						} else {
							if ex.WitnessType != "" && f.Witness.Type != ex.WitnessType {
								witnessOK = false
							}
							if ex.WitnessValue != nil && f.Witness.Value != *ex.WitnessValue {
								witnessOK = false
							}
						}
					}
					if spanOK && witnessOK {
						matchedEvidence = true
						break
					}
				}
				if !matchedEvidence {
					var gotDesc []string
					for _, f := range findings {
						w := " witness=<nil>"
						if f.Witness != nil {
							w = fmt.Sprintf(" witness=%s:%q", f.Witness.Type, f.Witness.Value)
						}
						gotDesc = append(gotDesc, fmt.Sprintf("%s:%d%s", f.Span.Path, f.Span.Line, w))
					}
					wantVal := "<any>"
					if ex.WitnessValue != nil {
						wantVal = fmt.Sprintf("%q", *ex.WitnessValue)
					}
					fail("evidence_mismatch", fmt.Sprintf("want span=%q witness_type=%q witness_value=%s; got [%s]", ex.Span, ex.WitnessType, wantVal, strings.Join(gotDesc, "; ")))
					continue
				}
			}
			if ex.Expect == "match" {
				surfMatch[ex.Surface] = true
			} else if ex.Expect == "clear" {
				surfControl[ex.Surface] = true
			} else if ex.Expect == "unknown" {
				surfUnknown[ex.Surface] = true
			}
			rep.Passed++
		}
		for _, s := range supportedSurfaces {
			if surfUnknown[s] {
				cov.UnknownSurfaces = append(cov.UnknownSurfaces, s)
			}
			if surfMatch[s] && surfControl[s] {
				cov.CoveredSurfaces = append(cov.CoveredSurfaces, s)
			} else {
				cov.MissingSurfaces = append(cov.MissingSurfaces, s)
			}
		}
		if o.RequireExamples {
			if !cov.HasMatch {
				rep.Total++
				rep.Failures = append(rep.Failures, ExampleFailure{
					RuleID: rule.ID,
					Expect: "match",
					Got:    "missing_positive",
					Detail: "rule has no expect: match example",
				})
			}
			if !cov.HasControl {
				rep.Total++
				rep.Failures = append(rep.Failures, ExampleFailure{
					RuleID: rule.ID,
					Expect: "clear",
					Got:    "missing_control",
					Detail: "rule has no expect: clear example",
				})
			}
		}
		if o.RequireSurfaces {
			for _, surf := range cov.MissingSurfaces {
				rep.Total++
				rep.Failures = append(rep.Failures, ExampleFailure{
					RuleID:  rule.ID,
					Surface: surf,
					Expect:  "match+clear",
					Got:     "missing_surface",
					Detail:  fmt.Sprintf("supported surface %q lacks a passing match+clear pair", surf),
				})
			}
		}
		rep.Coverage = append(rep.Coverage, cov)
	}
	return rep, nil
}
