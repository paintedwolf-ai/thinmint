package query

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// An ordinary graph with no test vocabulary also exercises the public host boundary.
var toy = Registry{
	Fields: map[string]map[string]string{
		"Program": {"blocks": "[]Block", "entry": "Block"},
		"Block":   {"visited": "[]Item", "limit": "Count"},
		"Item":    {},
	},
	Scopes:    map[string]map[string]string{"unit": {"program": "Program"}},
	Facts:     map[string][]string{"contains": {"[]T", "T"}, "same": {"T", "T"}, "active": {"Item"}},
	Witnesses: map[string][]string{"trace": {"Block"}},
}

const predYAML = `schema: thinmint.rules/v1
predicates:
  - name: scope.some
    params: [{body: Block}]
    where:
      exists:
        from: body.visited
        as: block
        where:
          call: [scope.marked, block]
  - name: scope.marked
    params: [{value: Item}]
    where:
      fact: [active, value]
`
const predJSON = `{
  "schema": "thinmint.rules/v1",
  "predicates": [
   {"name":"scope.marked","params":[{"value":"Item"}],"where":{"fact":["active","value"]}},
   {"name":"scope.some","params":[{"body":"Block"}],"where":{"exists":{
      "from":"body.visited","as":"block","where":{"call":["scope.marked","block"]}
   }}}
  ]
}`

func rule(where string) Source {
	return Source{"rule.yaml", []byte(`schema: thinmint.rules/v1
rules:
  - id: Sample
    title: Find an active item
    scope: unit
    severity: low
    claim: cannot_fail
    risk: The block contains an active item.
    advice: Inspect item state.
    witness: trace
    select:
      from: program.blocks
      as: block
      where: ` + where + "\n")}
}

func build(t testing.TB, s ...Source) *Plan {
	t.Helper()
	p, err := Compile(s, toy)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func graph(incomplete bool, status ...Truth) map[string]any {
	nodes := make([]*Node, len(status))
	for i, s := range status {
		nodes[i] = &Node{Type: "Item", ID: strconvID(i), Data: s}
	}
	b := &Node{Type: "Block", ID: "b", Fields: map[string]any{"visited": nodes, "limit": 2}, Incomplete: map[string]bool{"visited": incomplete}}
	return map[string]any{"program": &Node{Type: "Program", ID: "p", Fields: map[string]any{"blocks": []*Node{b}, "entry": b}}}
}
func strconvID(i int) string { return fmt.Sprintf("i%d", i) }
func facts(name string, args []any) Truth {
	switch name {
	case "active":
		return args[0].(*Node).Data.(Truth)
	case "contains":
		if slices.Contains(args[0].([]*Node), args[1].(*Node)) {
			return True
		}
		return False
	case "same":
		if args[0] == args[1] {
			return True
		}
		return False
	}
	return Unknown
}
func outcome(r Result) Truth {
	if len(r.Matches) > 0 {
		return True
	}
	if r.Unknown > 0 {
		return Unknown
	}
	return False
}

func TestModuleEquivalence(t *testing.T) {
	y := rule("{call: [scope.some, block]}")
	j := Source{"unit.json", []byte(`{"schema":"thinmint.rules/v1","rules":[{
 "id":"Sample","title":"Find an active item","scope":"unit","severity":"low","risk":"The block contains an active item.",
 "advice":"Inspect item state.","witness":"trace","claim":"cannot_fail",
 "select":{"from":"program.blocks","as":"block","where":{"call":["scope.some","block"]}}
 }]}`)}
	var digest string
	for _, pair := range [][]Source{{y, {"p.yml", []byte(predYAML)}}, {j, {"p.yml", []byte(predYAML)}}, {{"p.json", []byte(predJSON)}, y}, {{"p.json", []byte(predJSON)}, j}} {
		p := build(t, pair...)
		if digest != "" && p.Digest != digest {
			t.Fatal("equivalent plans hashed differently")
		}
		digest = p.Digest
		r := p.Eval("unit", graph(false, False, True), facts)
		if len(r.Matches) != 1 || r.Matches[0].Subject.ID != "b" {
			t.Fatal(r)
		}
		steps := r.Matches[0].Proof
		if len(steps) != 4 || steps[0].Args[0] != "i1" || steps[0].Span.Line == 0 || steps[3].Span.File != r.Matches[0].Rule.Span.File {
			t.Fatal(steps)
		}
		if v := p.Eval("unit", graph(false, False), facts); outcome(v) != False {
			t.Fatal(v)
		}
		if v := p.Eval("unit", graph(true, False), facts); outcome(v) != Unknown {
			t.Fatal(v)
		}
		for kind, id := range map[string]string{"predicates": "scope.marked", "rules": "Sample"} {
			if _, err := p.Describe(kind, id); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestQuantification(t *testing.T) {
	programs := map[string]*Plan{}
	for _, op := range []string{"exists", "every", "none"} {
		programs[op] = build(t, rule("{"+op+": {from: block.visited, as: item, where: {fact: [active, item]}}}"))
	}
	for _, c := range []struct {
		items               []Truth
		partial             bool
		exists, every, none Truth
	}{
		{nil, false, False, False, True},
		{nil, true, Unknown, Unknown, Unknown},
		{[]Truth{True}, false, True, True, False},
		{[]Truth{False}, false, False, False, True},
		{[]Truth{False, True}, true, True, False, False},
		{[]Truth{Unknown, True}, false, True, Unknown, False},
		{[]Truth{False, Unknown}, false, Unknown, False, Unknown},
		{[]Truth{False, Unknown, True}, false, True, False, False},
		{[]Truth{False}, true, Unknown, False, Unknown},
		{[]Truth{True}, true, True, Unknown, False},
	} {
		for name, want := range map[string]Truth{"exists": c.exists, "every": c.every, "none": c.none} {
			r := programs[name].Eval("unit", graph(c.partial, c.items...), facts)
			if got := outcome(r); got != want {
				t.Errorf("%s %+v got %s want %s", name, c, got, want)
			}
		}
	}
}
func TestCountAndUnknown(t *testing.T) {
	p := build(t, rule("{compare: [eq, block.limit, {count: {from: block.visited, as: item, where: {fact: [active, item]}}}]}"))
	r := graph(false, True, True)
	if outcome(p.Eval("unit", r, facts)) != True {
		t.Fatal("count failed")
	}
	items := r["program"].(*Node).Fields["entry"].(*Node).Fields["visited"].([]*Node)
	items[1] = items[0]
	if outcome(p.Eval("unit", r, facts)) != False {
		t.Fatal("duplicate inflated count")
	}
	if outcome(p.Eval("unit", graph(true, True, True), facts)) != Unknown {
		t.Fatal("count accepted incomplete input")
	}
}

func TestRejection(t *testing.T) {
	bad := func(s Source) {
		t.Helper()
		if _, err := Compile([]Source{s}, toy); err == nil {
			t.Fatalf("accepted invalid source: %s", s.Data)
		}
	}
	for _, expr := range []string{
		"{call: [missing.fn, block]}", "{fact: [active, block]}", "{fact: [active, block.visited]}", "{fact: [same, block, program]}", "{fact: [active, item]}", "{fact: [active]}", "{fact: [same, block.visited, block.visited]}",
		"{every: {from: block.visited, as: block, where: {fact: [active, block]}}}", "{any: []}", "{not: {}}",
		"{compare: [eq, 0x2, 2]}", "{compare: [eq, 0.5, 1]}", "{compare: [eq, true, 1]}", "{compare: [eq, -1, 1]}", "{compare: [eq, 012, 1]}", "{compare: [eq, 2147483648, 1]}", "{compare: [eq, 2, 2], not: false}",
	} {
		bad(rule(expr))
	}
	valid := string(rule("{compare: [eq, 2, 2]}").Data)
	for _, s := range []string{
		valid + "---\n{}", valid + "    title: twice", valid + "    unknown_key: x", valid + "    <<: {}",
		strings.Replace(valid, "Sample", "&label Sample", 1), strings.Replace(valid, "Sample", "!!str Sample", 1),
		strings.Replace(valid, "Sample", "! Sample", 1),
		strings.Replace(valid, "Inspect item state.", "2026-12-14t23:21:00z", 1),
		strings.Replace(valid, "Sample", "yes", 1), strings.Replace(valid, "Sample", "2026-12-14", 1),
		strings.Replace(valid, "Sample", "null", 1), strings.Replace(valid, "Sample", "\x24{value}", 1),
		"%YAML 1.1\n---\n" + valid,
		strings.Replace(predYAML, "fact: [active, value]", "not: {call: [scope.marked, value]}", 1),
		strings.Replace(predYAML, "value: Item", "value: Ghost", 1),
	} {
		bad(Source{"bad.yml", []byte(s)})
	}
	for _, s := range []string{
		predJSON + "{}", strings.Replace(predJSON, `"schema"`, `"schema":"x","sch\u0065ma"`, 1),
		strings.Replace(predJSON, "scope.some", `\ud800`, 1), strings.Replace(predJSON, "scope.some", `\udf00`, 1),
	} {
		bad(Source{"bad.json", []byte(s)})
	}
}
func TestLoad(t *testing.T) {
	d := t.TempDir()
	for name, v := range map[string][]byte{"a.JSON": []byte(predJSON), "b.yml": rule("{call: [scope.some, block]}").Data, "skip.md": nil} {
		if err := os.WriteFile(filepath.Join(d, name), v, 0600); err != nil {
			t.Fatal(err)
		}
	}
	sources, err := Load(d)
	if err != nil {
		t.Fatal(err)
	}
	p := build(t, sources...)
	if r := p.Eval("unit", graph(false, True), facts); len(r.Matches) != 1 || r.Matches[0].Rule.ID != "Sample" {
		t.Fatal("failed to link")
	}
	if err := os.Symlink(filepath.Join(d, "a.JSON"), filepath.Join(d, "alias.json")); err != nil {
		t.Fatal(err)
	}
	if _, err = Load(d); err == nil {
		t.Fatal("accepted symlink")
	}
	if !json.Valid(toy.Schema()) || bytes.Equal(toy.Schema(), Registry{}.Schema()) {
		t.Fatal("schema does not reflect vocabulary")
	}
}
func TestLimits(t *testing.T) {
	p := build(t, rule("{none: {from: block.visited, as: item, where: {fact: [active, item]}}}"))
	statuses := make([]Truth, maxVisits+1)
	for i := range statuses {
		statuses[i] = False
	}
	r := p.Eval("unit", graph(false, statuses...), facts)
	if outcome(r) != Unknown || len(r.Diagnostics) != 1 {
		t.Fatal(r)
	}
}
func BenchmarkPredicates(b *testing.B) {
	p := build(b, rule("{call: [scope.some, block]}"), Source{"p.yml", []byte(predYAML)})
	roots := graph(false, False, False, False, False)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.Eval("unit", roots, facts)
	}
}

func TestCacheIndependentProofs(t *testing.T) {
	selector := rule("{call: [scope.some, block]}")
	second := Source{"second.yaml", bytes.Replace(selector.Data, []byte("Sample"), []byte("Other"), 1)}
	p := build(t, Source{"library.yml", []byte(predYAML)}, selector, second)
	statuses := make([]Truth, 600)
	for i := range statuses {
		statuses[i] = False
	}
	statuses[599] = True
	yes := graph(false, statuses...)
	no := graph(false, False)
	for i := 0; i < 8; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			for j := 0; j < 8; j++ {
				r := p.Eval("unit", yes, facts)
				if len(r.Matches) != 2 || len(r.Diagnostics) > 0 {
					t.Fatal(r)
				}
				for _, m := range r.Matches {
					if len(m.Proof) != 4 || m.Proof[0].Args[0] != "i599" {
						t.Fatalf("lost decisive operand: %+v", m.Proof)
					}
				}
				if outcome(p.Eval("unit", no, facts)) != False {
					t.Fatal("a prior context supplied evidence")
				}
			}
		})
	}
}

func TestTransitiveCostAndCycles(t *testing.T) {
	var text strings.Builder
	text.WriteString("schema: thinmint.rules/v1\npredicates:\n")
	text.WriteString("- name: ex.first\n  params: [{item: Item}]\n  where: {fact: [active, item]}\n")
	name := "ex.first"
	for i := 0; i < 12; i++ {
		next := fmt.Sprintf("ex.index%d", i)
		fmt.Fprintf(&text, "- name: %s\n  params: [{item: Item}]\n  where: {all: [{call: [%s, item]}, {call: [%s, item]}]}\n", next, name, name)
		name = next
	}
	if _, err := Compile([]Source{{"large.yml", []byte(text.String())}}, toy); err == nil {
		t.Fatal("exponential expansion accepted")
	}
	for _, s := range []string{
		strings.Replace(predYAML, "fact: [active, value]", "not: {call: [scope.marked, value]}", 1),
		strings.Replace(predYAML, "value: Item", `"value:bad": Item`, 1),
	} {
		if _, err := Compile([]Source{{"cycle.yml", []byte(s)}}, toy); err == nil {
			t.Fatal(s)
		}
	}
}

func TestCountArgumentAndMembership(t *testing.T) {
	p := build(t, rule("{call: [checks.two, block.limit]}"), Source{"count.yml", []byte(`schema: thinmint.rules/v1
predicates:
  - name: checks.two
    params: [{total: Count}]
    where: {compare: [eq, total, 2]}
`)})
	roots := graph(false, False)
	if outcome(p.Eval("unit", roots, facts)) != True {
		t.Fatal("count was lost in call")
	}
	p = build(t, rule("{not: {fact: [contains, program.blocks, program.entry]}}"))
	program := roots["program"].(*Node)
	program.Incomplete = map[string]bool{"blocks": true}
	if outcome(p.Eval("unit", roots, facts)) != Unknown {
		t.Fatal("partial root set must remain incomplete")
	}
	program.Fields["entry"] = &Node{Type: "Block", ID: "other"}
	if len(p.Eval("unit", roots, facts).Matches) != 0 {
		t.Fatal("absence from partial set established membership negation")
	}
	delete(program.Incomplete, "blocks")
	if outcome(p.Eval("unit", roots, facts)) != True {
		t.Fatal("independent absent block")
	}
}

func TestSourceLocations(t *testing.T) {
	s := strings.Replace(predJSON, "active", "unregistered", 1)
	if _, err := Compile([]Source{{"a.json", []byte(s)}, {"b.yaml", rule("{fact: [wrong, block]}").Data}}, toy); err == nil || !strings.Contains(err.Error(), "a.json:4:") || !strings.Contains(err.Error(), "b.yaml:14:") {
		t.Fatal(err)
	}
}

func TestClaimClassValidation(t *testing.T) {
	reg := toy
	reg.Witnesses = map[string][]string{"source_span": {"Block"}, "trace": {"Block"}}

	base := `schema: thinmint.rules/v1
rules:
  - id: R1
    title: Sample
    scope: unit
    severity: low
    %s
    select:
      from: program.blocks
      as: block
      where: {fact: [same, block, block]}
    witness: %s
    risk: Risk.
    advice: Advice.
`
	if _, err := Compile([]Source{{"missing.yaml", []byte(strings.ReplaceAll(base, "%s", "source_span"))}}, reg); err == nil {
		t.Fatal("expected missing claim to fail")
	}
	if _, err := Compile([]Source{{"obs.yaml", []byte("schema: thinmint.rules/v1\nrules:\n  - id: R1\n    title: Sample\n    scope: unit\n    severity: low\n    claim: cannot_fail\n    observation: true\n    select:\n      from: program.blocks\n      as: block\n      where: {fact: [same, block, block]}\n    witness: source_span\n    risk: Risk.\n    advice: Advice.\n")}}, reg); err == nil {
		t.Fatal("expected removed observation key to fail")
	}
	if _, err := Compile([]Source{{"bad_admits.yaml", []byte("schema: thinmint.rules/v1\nrules:\n  - id: R1\n    title: Sample\n    scope: unit\n    severity: low\n    claim: admits\n    select:\n      from: program.blocks\n      as: block\n      where: {fact: [same, block, block]}\n    witness: source_span\n    risk: Risk.\n    advice: Advice.\n")}}, reg); err == nil {
		t.Fatal("expected admits with source_span witness to fail")
	}
	if _, err := Compile([]Source{{"ok_admits.yaml", []byte("schema: thinmint.rules/v1\nrules:\n  - id: R1\n    title: Sample\n    scope: unit\n    severity: low\n    claim: admits\n    select:\n      from: program.blocks\n      as: block\n      where: {fact: [same, block, block]}\n    witness: trace\n    risk: Risk.\n    advice: Advice.\n")}}, reg); err != nil {
		t.Fatalf("expected admits with structured witness to pass, got: %v", err)
	}
}

func TestDescriptionPreservesMetadataWithoutDisplayControls(t *testing.T) {
	src := rule("{fact: [same, block, block]}")
	const title = "left\u202eright\U000e0001"
	src.Data = []byte(strings.Replace(string(src.Data), "Find an active item", title, 1))
	plan := build(t, src)
	out, err := plan.Describe("rules", "Sample")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(out, "\u202e\U000e0001") {
		t.Fatal("raw formatting controls in catalog output")
	}
	_, body, ok := strings.Cut(out, "\n{")
	var meta struct{ Title string }
	if !ok || json.Unmarshal([]byte("{"+body), &meta) != nil || meta.Title != title {
		t.Fatalf("metadata did not round-trip: %q", out)
	}
}

func TestRuleSupportedSurfaces(t *testing.T) {
	reg := Registry{
		Fields: map[string]map[string]string{
			"Program": {"blocks": "[]Block"},
			"Block":   {},
		},
		Scopes:    map[string]map[string]string{"unit": {"program": "Program"}},
		Facts:     map[string][]string{"alpha": {"Block"}, "beta": {"Block"}, "common": {"Block"}},
		Witnesses: map[string][]string{"trace": {"Block"}},
	}
	src := Source{
		Name: "surfaces.yaml",
		Data: []byte(`schema: thinmint.rules/v1
rules:
  - id: R_ANY
    title: Union of branches
    scope: unit
    severity: low
    claim: admits
    select:
      from: program.blocks
      as: b
      where:
        any:
          - fact: [alpha, b]
          - fact: [beta, b]
    witness: trace
    risk: Risk.
    advice: Advice.
  - id: R_ALL
    title: Intersection of branches
    scope: unit
    severity: low
    claim: admits
    select:
      from: program.blocks
      as: b
      where:
        all:
          - fact: [alpha, b]
          - fact: [beta, b]
    witness: trace
    risk: Risk.
    advice: Advice.
  - id: R_NOT
    title: Negated fact does not restrict surfaces
    scope: unit
    severity: low
    claim: admits
    select:
      from: program.blocks
      as: b
      where:
        all:
          - fact: [common, b]
          - not:
              fact: [alpha, b]
    witness: trace
    risk: Risk.
    advice: Advice.
`),
	}
	plan, err := Compile([]Source{src}, reg)
	if err != nil {
		t.Fatal(err)
	}
	all := []string{"go", "js", "py", "rs"}
	factSurfs := map[string][]string{
		"alpha":  {"go", "py"},
		"beta":   {"js", "py"},
		"common": {"go", "js", "py", "rs"},
	}
	if got, _ := plan.RuleSurfaceSupport("R_ANY", all, factSurfs, nil); !slices.Equal(got, []string{"go", "js", "py"}) {
		t.Fatalf("R_ANY surfaces = %v, want [go js py]", got)
	}
	if got, _ := plan.RuleSurfaceSupport("R_ALL", all, factSurfs, nil); !slices.Equal(got, []string{"py"}) {
		t.Fatalf("R_ALL surfaces = %v, want [py]", got)
	}
	if got, _ := plan.RuleSurfaceSupport("R_NOT", all, factSurfs, nil); !slices.Equal(got, []string{"go", "js", "py", "rs"}) {
		t.Fatalf("R_NOT surfaces = %v, want [go js py rs]", got)
	}

	// Prerequisite-path reasons: negated facts must not exclude surfaces or supply
	// reasons, and an alternative supported positive route keeps the surface supported.
	factReasons := map[string]map[string]string{
		"alpha": {"js": "no alpha on js", "rs": "no alpha on rs"},
		"beta":  {"go": "no beta on go", "rs": "no beta on rs"},
	}
	supAny, exclAny := plan.RuleSurfaceSupport("R_ANY", all, factSurfs, factReasons)
	if !slices.Equal(supAny, []string{"go", "js", "py"}) {
		t.Fatalf("R_ANY supported = %v, want [go js py]", supAny)
	}
	if len(exclAny) != 1 || exclAny["rs"] != "no alpha on rs; no beta on rs" {
		t.Fatalf("R_ANY excluded = %v, want only rs with both branch reasons", exclAny)
	}
	supNot, exclNot := plan.RuleSurfaceSupport("R_NOT", all, factSurfs, factReasons)
	if !slices.Equal(supNot, all) || len(exclNot) != 0 {
		t.Fatalf("R_NOT supported=%v excluded=%v, want all surfaces and no exclusions from negated alpha", supNot, exclNot)
	}
}

func TestRuleSurfaceSupportJointFactInvariance(t *testing.T) {
	reg := Registry{
		Fields:    map[string]map[string]string{"Program": {"blocks": "[]Block"}, "Block": {}},
		Scopes:    map[string]map[string]string{"unit": {"program": "Program"}},
		Facts:     map[string][]string{"alpha": {"Block"}, "beta": {"Block"}, "gamma": {"Block"}},
		Witnesses: map[string][]string{"trace": {"Block"}},
	}
	src := Source{
		Name: "joint.yaml",
		Data: []byte(`schema: thinmint.rules/v1
predicates:
  - name: p.named_a
    params: [{b: Block}]
    where:
      all:
        - fact: [alpha, b]
        - fact: [beta, b]
  - name: p.renamed_b
    params: [{b: Block}]
    where:
      all:
        - fact: [beta, b]
        - fact: [alpha, b]
rules:
  - id: R_INLINE
    title: Inline
    scope: unit
    severity: low
    claim: admits
    select:
      from: program.blocks
      as: b
      where:
        all:
          - fact: [alpha, b]
          - fact: [beta, b]
    witness: trace
    risk: Risk.
    advice: Advice.
  - id: R_PRED_A
    title: Named A
    scope: unit
    severity: low
    claim: admits
    select:
      from: program.blocks
      as: b
      where:
        call: [p.named_a, b]
    witness: trace
    risk: Risk.
    advice: Advice.
  - id: R_PRED_B
    title: Renamed B
    scope: unit
    severity: low
    claim: admits
    select:
      from: program.blocks
      as: b
      where:
        call: [p.renamed_b, b]
    witness: trace
    risk: Risk.
    advice: Advice.
  - id: R_ALPHA_ONLY
    title: Alpha only
    scope: unit
    severity: low
    claim: admits
    select:
      from: program.blocks
      as: b
      where:
        fact: [alpha, b]
    witness: trace
    risk: Risk.
    advice: Advice.
  - id: R_NEGATED
    title: Negated beta
    scope: unit
    severity: low
    claim: admits
    select:
      from: program.blocks
      as: b
      where:
        all:
          - fact: [alpha, b]
          - not:
              fact: [beta, b]
    witness: trace
    risk: Risk.
    advice: Advice.
  - id: R_ALT
    title: Alternative
    scope: unit
    severity: low
    claim: admits
    select:
      from: program.blocks
      as: b
      where:
        any:
          - call: [p.named_a, b]
          - fact: [gamma, b]
    witness: trace
    risk: Risk.
    advice: Advice.
`),
	}
	plan, err := Compile([]Source{src}, reg)
	if err != nil {
		t.Fatal(err)
	}
	all := []string{"go", "kt", "py", "rs"}
	factSurfs := map[string][]string{
		"alpha":      all,
		"beta":       all,
		"gamma":      all,
		"alpha+beta": {"go", "py"},
	}
	factReasons := map[string]map[string]string{
		"alpha+beta": {"kt": "no joint on kt", "rs": "no joint on rs"},
	}
	for _, id := range []string{"R_INLINE", "R_PRED_A", "R_PRED_B"} {
		sup, excl := plan.RuleSurfaceSupport(id, all, factSurfs, factReasons)
		if !slices.Equal(sup, []string{"go", "py"}) {
			t.Fatalf("%s supported = %v, want [go py]", id, sup)
		}
		if excl["kt"] != "no joint on kt" || excl["rs"] != "no joint on rs" {
			t.Fatalf("%s excluded = %v, want kt+rs reasons", id, excl)
		}
	}
	for _, id := range []string{"R_ALPHA_ONLY", "R_NEGATED", "R_ALT"} {
		sup, excl := plan.RuleSurfaceSupport(id, all, factSurfs, factReasons)
		if !slices.Equal(sup, all) || len(excl) != 0 {
			t.Fatalf("%s supported=%v excluded=%v, want all surfaces and no exclusions", id, sup, excl)
		}
	}
}

func TestExampleFilePathCollisions(t *testing.T) {
	yamlCollisionFiles := `schema: thinmint.rules/v1
rules:
  - id: R1
    title: Sample
    scope: unit
    severity: low
    claim: admits
    select:
      from: program.blocks
      as: block
      where: {fact: [same, block, block]}
    witness: trace
    risk: Risk.
    advice: Advice.
    examples:
      - name: clash
        surface: py
        expect: match
        files:
          test_x.py: "def test_a(): pass\n"
          ./test_x.py: "def test_b(): pass\n"
`
	if _, err := Compile([]Source{{"clash.yaml", []byte(yamlCollisionFiles)}}, toy); err == nil {
		t.Fatal("expected normalized path collision in YAML files to fail")
	} else if !strings.Contains(err.Error(), "clash.yaml:") || !strings.Contains(err.Error(), "test_x.py") {
		t.Fatalf("expected located collision error, got: %v", err)
	}

	jsonCollisionBefore := `{
  "schema": "thinmint.rules/v1",
  "rules": [{
    "id": "R1",
    "title": "Sample",
    "scope": "unit",
    "severity": "low",
    "claim": "admits",
    "select": {"from": "program.blocks", "as": "block", "where": {"fact": ["same", "block", "block"]}},
    "witness": "trace",
    "risk": "Risk.",
    "advice": "Advice.",
    "examples": [{
      "name": "clash_before",
      "surface": "py",
      "expect": "match",
      "before": {"test_x.py": "a", "./test_x.py": "b"},
      "files": {"test_x.py": "c"}
    }]
  }]
}`
	if _, err := Compile([]Source{{"clash.json", []byte(jsonCollisionBefore)}}, toy); err == nil {
		t.Fatal("expected normalized path collision in JSON before to fail")
	} else if !strings.Contains(err.Error(), "clash.json:") || !strings.Contains(err.Error(), "test_x.py") {
		t.Fatalf("expected located JSON collision error, got: %v", err)
	}

	validAcrossMaps := `schema: thinmint.rules/v1
rules:
  - id: R1
    title: Sample
    scope: unit
    severity: low
    claim: admits
    select:
      from: program.blocks
      as: block
      where: {fact: [same, block, block]}
    witness: trace
    risk: Risk.
    advice: Advice.
    examples:
      - name: across
        surface: py
        expect: match
        before:
          test_x.py: "def test_a(): assert 1 == 1\n"
        files:
          ./test_x.py: "def test_a(): assert 1 == 2\n"
`
	plan, err := Compile([]Source{{"ok.yaml", []byte(validAcrossMaps)}}, toy)
	if err != nil {
		t.Fatalf("same normalized path across before and files must succeed, got: %v", err)
	}
	ex := plan.Rules[0].Examples[0]
	if _, ok := ex.Before["test_x.py"]; !ok {
		t.Fatalf("expected normalized before key test_x.py, got %v", ex.Before)
	}
	if _, ok := ex.Files["test_x.py"]; !ok {
		t.Fatalf("expected normalized files key test_x.py, got %v", ex.Files)
	}
}
