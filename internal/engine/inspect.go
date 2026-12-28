package engine

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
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
	Kind           string   `json:"kind"`
	Index          int      `json:"index"`
	Label          string   `json:"label"`
	Role           string   `json:"role,omitempty"`
	Signature      string   `json:"signature,omitempty"`
	Operands       []string `json:"operands,omitempty"`
	alignTargets   []string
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

var inspectableKinds = map[string]bool{
	"Test": true, "Check": true, "Operation": true, "Value": true, "Path": true, "Loop": true, "Unknown": true, "Effect": true, "ConstraintObservation": true,
}

func validateInspectFilters(entityFilter, factFilter string) error {
	kinds := slices.Sorted(maps.Keys(inspectableKinds))
	if entityFilter != "" && !slices.ContainsFunc(kinds, func(k string) bool { return strings.EqualFold(k, entityFilter) }) {
		return fmt.Errorf("unknown entity %q (choose %s)", entityFilter, strings.Join(kinds, ", "))
	}
	if factFilter != "" {
		reg := Registry()
		sig := reg.Facts[factFilter]
		if len(sig) == 0 {
			return fmt.Errorf("unknown fact %q", factFilter)
		}
		if !inspectableKinds[sig[0]] {
			return fmt.Errorf("fact %q cannot be inspected on a declaration", factFilter)
		}
		if entityFilter != "" && !strings.EqualFold(sig[0], entityFilter) {
			return fmt.Errorf("fact %q requires --entity %s", factFilter, sig[0])
		}
	}
	return nil
}

// InspectFacts evaluates registered facts on one declaration identified as PATH::TEST
// using the production evaluator and full repository snapshot (including support files).
func InspectFacts(o Options, target, entityFilter, factFilter string) (*FactReport, error) {
	return inspectFacts(o, target, entityFilter, factFilter, false)
}

func inspectFacts(o Options, target, entityFilter, factFilter string, keepAllDescriptors bool) (*FactReport, error) {
	filePath, testName, ok := strings.Cut(target, "::")
	if !ok || filePath == "" || testName == "" {
		return nil, fmt.Errorf("expected PATH::TEST, got %q", target)
	}
	filePath = filepath.ToSlash(filepath.Clean(filePath))

	if err := validateInspectFilters(entityFilter, factFilter); err != nil {
		return nil, err
	}
	effectiveEntity := entityFilter
	if effectiveEntity == "" && factFilter != "" {
		if sig := Registry().Facts[factFilter]; len(sig) > 0 {
			effectiveEntity = sig[0]
		}
	}
	// Empty collections are valid filters even if this test has no such item.
	byKind := map[string][]inspectItem{
		"Test": nil, "Check": nil, "Operation": nil, "Value": nil, "Path": nil, "Loop": nil, "Unknown": nil, "Effect": nil, "ConstraintObservation": nil,
	}
	reg := Registry()

	match, _, err := inspectedTest(o, filePath, testName)
	if err != nil {
		return nil, err
	}

	a := newArena()
	testNode := a.wrap(match)

	rep := &FactReport{
		Path:     filePath,
		Test:     match.Name,
		Language: match.Lang,
		Span:     match.Span,
	}
	for _, u := range a.unknowns(match) {
		rep.Unknowns = append(rep.Unknowns, unknownEntryFrom(u))
	}

	// Collect all primary entities before evaluating facts so relational facts
	// can evaluate against all target entities regardless of entityFilter.
	var allItems []inspectItem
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
	effectIdx := 0
	for _, op := range match.Operations {
		for _, e := range op.Effects {
			sp := e.Span
			if sp.Line == 0 {
				sp = op.Span
			}
			register(inspectItem{
				kind:  "Effect",
				index: effectIdx,
				label: effectLabel(e),
				role:  "write",
				sig:   effectSignature(e, op),
				span:  sp,
				node:  a.wrap(e),
				raw:   e,
				owner: op,
			})
			effectIdx++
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
	opRefByPtr := map[*graph.Operation]string{}
	for i, op := range match.Operations {
		opRefByPtr[op] = fmt.Sprintf("Operation#%d", i)
	}

	factNames := slices.Sorted(maps.Keys(reg.Facts))
	for _, item := range allItems {
		selectedEntity := effectiveEntity == "" || strings.EqualFold(effectiveEntity, item.kind)
		if !keepAllDescriptors && entityFilter != "" && !strings.EqualFold(entityFilter, item.kind) {
			continue
		}
		var operands, alignTargets []string
		if c, ok := item.raw.(*graph.Check); ok {
			operands, alignTargets = checkDescriptors(c, valueRefByPtr, opRefByPtr)
		}
		ef := EntityFacts{
			Kind:         item.kind,
			Index:        item.index,
			Label:        item.label,
			Role:         item.role,
			Signature:    item.sig,
			Operands:     operands,
			alignTargets: alignTargets,
			Span:         item.span,
			Unknowns:     attributeEntityUnknowns(a, match, item),
		}
		if !selectedEntity {
			rep.Entities = append(rep.Entities, ef)
			continue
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

func inspectedTest(o Options, filePath, testName string) (*graph.Test, []*graph.Test, error) {
	conventions := o.Frameworks
	if conventions == nil {
		conventions = frameworks.Builtin()
	}
	snap, err := snapshotOf("", []string{filePath}, o.Workers, conventions, nil, newScanStorage())
	if err != nil {
		return nil, nil, err
	}
	snap.discover(snap.index.Open(), graph.FileLimit, false)
	if _, exists := snap.files[filePath]; !exists {
		return nil, nil, fmt.Errorf("file %q not found in tracked sources", filePath)
	}

	tests, err := snap.lower(filePath)
	if err != nil {
		return nil, nil, err
	}
	if err := scannerFailure(snap.failed()); err != nil {
		return nil, nil, err
	}
	match := findTestByName(tests, testName)
	if match == nil {
		return nil, nil, fmt.Errorf("test %q not found in %s", testName, filePath)
	}
	return match, tests, nil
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
	unknowns := a.unknowns(match)
	var out []UnknownEntry
	seen := map[UnknownEntry]bool{}
	add := func(u *graph.Unknown) {
		e := unknownEntryFrom(u)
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
	for i, u := range unknowns {
		switch v := item.raw.(type) {
		case *graph.Test:
			if hidesCall(u) {
				add(u)
			}
		case *graph.Operation:
			if u.Call == v || u.Extent == graph.DeclarationExtent || (v.Unknown && u.Site == v.Span) {
				add(u)
			}
			if info := a.insights(match)[v]; info != nil && info.heldOpenBy(i, u) {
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
			for _, note := range info.reasons(op) {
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
	if v.Kind != "function" && v.Name != "" {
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
	if op.Setup {
		return "setup"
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
	if v.Kind != "function" && v.Name != "" {
		return clip(v.Name)
	}
	return v.Kind
}

func valueRole(t *graph.Test, v *graph.Value) string {
	if slices.ContainsFunc(t.Parameters, func(p graph.Parameter) bool { return p.Value == v || p.Key == v }) {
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
	if v.Kind != "function" && v.Name != "" {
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
		return fmt.Sprintf("write(%s)", valueLabel(e.Subject))
	}
	return "write"
}

func effectSignature(e *graph.Effect, owner *graph.Operation) string {
	var parts []string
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
