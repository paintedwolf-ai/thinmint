package query

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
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
	return Source{Name: "rule.yaml", Data: []byte(`schema: thinmint.rules/v1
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
		nodes[i] = &Node{ID: strconvID(i), Data: s}
	}
	b := &Node{ID: "b", Fields: map[string]any{"visited": nodes, "limit": 2}}
	if incomplete {
		b.Mark(Partial, "visited")
	}
	return map[string]any{"program": &Node{ID: "p", Fields: map[string]any{"blocks": []*Node{b}, "entry": b}}}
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

func TestModuleNamesAcrossSources(t *testing.T) {
	pred := Source{Name: "helpers.yaml", Data: []byte(predYAML), Bundled: true}
	custom := rule("{call: [scope.some, block]}")
	plan := build(t, pred, custom)
	if outcome(plan.Eval("unit", graph(false, True), facts)) != True {
		t.Fatal("rule did not resolve bundled predicate")
	}
	custom.Name = pred.Name
	if _, err := Compile([]Source{pred, custom}, toy); err == nil || !strings.Contains(err.Error(), pred.Name) {
		t.Fatalf("expected a conflict naming %q, got %v", pred.Name, err)
	}
}

func TestModuleEquivalence(t *testing.T) {
	y := rule("{call: [scope.some, block]}")
	j := Source{Name: "unit.json", Data: []byte(`{"schema":"thinmint.rules/v1","rules":[{
 "id":"Sample","title":"Find an active item","scope":"unit","severity":"low","risk":"The block contains an active item.",
 "advice":"Inspect item state.","witness":"trace","claim":"cannot_fail",
 "select":{"from":"program.blocks","as":"block","where":{"call":["scope.some","block"]}}
 }]}`)}
	var digest string
	for _, pair := range [][]Source{{y, {Name: "p.yml", Data: []byte(predYAML)}}, {j, {Name: "p.yml", Data: []byte(predYAML)}}, {{Name: "p.json", Data: []byte(predJSON)}, y}, {{Name: "p.json", Data: []byte(predJSON)}, j}} {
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

func TestNegatedEvery(t *testing.T) {
	p := build(t, rule("{not: {every: {from: block.visited, as: item, where: {fact: [active, item]}}}}"))
	for _, tc := range []struct {
		items   []Truth
		partial bool
		want    Truth
	}{
		{nil, false, True},
		{nil, true, Unknown},
		{[]Truth{True}, false, False},
		{[]Truth{True}, true, Unknown},
		{[]Truth{False}, true, True},
	} {
		if got := outcome(p.Eval("unit", graph(tc.partial, tc.items...), facts)); got != tc.want {
			t.Errorf("%+v got %s", tc, got)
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
		bad(Source{Name: "bad.yml", Data: []byte(s)})
	}
	for _, s := range []string{
		predJSON + "{}", strings.Replace(predJSON, `"schema"`, `"schema":"x","sch\u0065ma"`, 1),
		strings.Replace(predJSON, "scope.some", `\ud800`, 1), strings.Replace(predJSON, "scope.some", `\udf00`, 1),
	} {
		bad(Source{Name: "bad.json", Data: []byte(s)})
	}
}
func TestLoad(t *testing.T) {
	d := t.TempDir()
	for name, v := range map[string][]byte{"a.JSON": []byte(predJSON), "b.yml": rule("{call: [scope.some, block]}").Data, "skip.md": nil} {
		if err := os.WriteFile(filepath.Join(d, name), v, 0600); err != nil {
			t.Fatal(err)
		}
	}
	sources, err := LoadModules(d)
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
	if _, err = LoadModules(d); err == nil {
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
	if outcome(r) != Unknown || len(r.Cuts) != 1 {
		t.Fatal(r)
	}
}
func BenchmarkPredicates(b *testing.B) {
	p := build(b, rule("{call: [scope.some, block]}"), Source{Name: "p.yml", Data: []byte(predYAML)})
	roots := graph(false, False, False, False, False)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.Eval("unit", roots, facts)
	}
}

func TestCacheIndependentProofs(t *testing.T) {
	selector := rule("{call: [scope.some, block]}")
	second := Source{Name: "second.yaml", Data: bytes.Replace(selector.Data, []byte("Sample"), []byte("Other"), 1)}
	p := build(t, Source{Name: "library.yml", Data: []byte(predYAML)}, selector, second)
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
				if len(r.Matches) != 2 || len(r.Cuts) > 0 {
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
	if _, err := Compile([]Source{{Name: "large.yml", Data: []byte(text.String())}}, toy); err == nil {
		t.Fatal("exponential expansion accepted")
	}
	for _, s := range []string{
		strings.Replace(predYAML, "fact: [active, value]", "not: {call: [scope.marked, value]}", 1),
		strings.Replace(predYAML, "value: Item", `"value:bad": Item`, 1),
	} {
		if _, err := Compile([]Source{{Name: "cycle.yml", Data: []byte(s)}}, toy); err == nil {
			t.Fatal(s)
		}
	}
}

func TestCountArgumentAndMembership(t *testing.T) {
	p := build(t, rule("{call: [checks.two, block.limit]}"), Source{Name: "count.yml", Data: []byte(`schema: thinmint.rules/v1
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
	program.Mark(Partial, "blocks")
	if outcome(p.Eval("unit", roots, facts)) != Unknown {
		t.Fatal("partial root set must remain incomplete")
	}
	program.Fields["entry"] = &Node{ID: "other"}
	if len(p.Eval("unit", roots, facts).Matches) != 0 {
		t.Fatal("absence from partial set established membership negation")
	}
	delete(program.Gaps, "blocks")
	if outcome(p.Eval("unit", roots, facts)) != True {
		t.Fatal("independent absent block")
	}
}

func TestSourceLocations(t *testing.T) {
	s := strings.Replace(predJSON, "active", "unregistered", 1)
	if _, err := Compile([]Source{{Name: "a.json", Data: []byte(s)}, {Name: "b.yaml", Data: rule("{fact: [wrong, block]}").Data}}, toy); err == nil || !strings.Contains(err.Error(), "a.json:4:") || !strings.Contains(err.Error(), "b.yaml:14:") {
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
	if _, err := Compile([]Source{{Name: "missing.yaml", Data: []byte(strings.ReplaceAll(base, "%s", "source_span"))}}, reg); err == nil {
		t.Fatal("expected missing claim to fail")
	}
	if _, err := Compile([]Source{{Name: "obs.yaml", Data: []byte("schema: thinmint.rules/v1\nrules:\n  - id: R1\n    title: Sample\n    scope: unit\n    severity: low\n    claim: cannot_fail\n    observation: true\n    select:\n      from: program.blocks\n      as: block\n      where: {fact: [same, block, block]}\n    witness: source_span\n    risk: Risk.\n    advice: Advice.\n")}}, reg); err == nil {
		t.Fatal("expected removed observation key to fail")
	}
	if _, err := Compile([]Source{{Name: "bad_admits.yaml", Data: []byte("schema: thinmint.rules/v1\nrules:\n  - id: R1\n    title: Sample\n    scope: unit\n    severity: low\n    claim: admits\n    select:\n      from: program.blocks\n      as: block\n      where: {fact: [same, block, block]}\n    witness: source_span\n    risk: Risk.\n    advice: Advice.\n")}}, reg); err == nil {
		t.Fatal("expected admits with source_span witness to fail")
	}
	if _, err := Compile([]Source{{Name: "ok_admits.yaml", Data: []byte("schema: thinmint.rules/v1\nrules:\n  - id: R1\n    title: Sample\n    scope: unit\n    severity: low\n    claim: admits\n    select:\n      from: program.blocks\n      as: block\n      where: {fact: [same, block, block]}\n    witness: trace\n    risk: Risk.\n    advice: Advice.\n")}}, reg); err != nil {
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
	if _, err := Compile([]Source{{Name: "clash.yaml", Data: []byte(yamlCollisionFiles)}}, toy); err == nil {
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
	if _, err := Compile([]Source{{Name: "clash.json", Data: []byte(jsonCollisionBefore)}}, toy); err == nil {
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
	plan, err := Compile([]Source{{Name: "ok.yaml", Data: []byte(validAcrossMaps)}}, toy)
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

func TestRuleSurfaceExclusions(t *testing.T) {
	reg := Registry{
		Fields: map[string]map[string]string{
			"Program": {"blocks": "[]Block", "patches": "[]Patch"},
			"Block":   {},
			"Patch":   {},
		},
		Scopes:    map[string]map[string]string{"unit": {"program": "Program"}},
		Facts:     map[string][]string{"alpha": {"Block"}, "beta": {"Block"}, "common": {"Block"}, "kind": {"Block", "Kind"}, "replaces": {"Patch", "Block"}},
		Choices:   map[string][]string{"Kind": {"handler", "body"}},
		Witnesses: map[string][]string{"trace": {"Block"}},
	}
	yamlPreds := Source{
		Name: "preds.yaml",
		Data: []byte(`schema: thinmint.rules/v1
predicates:
  - name: p.handler
    params: [{b: Block}]
    where:
      fact: [kind, b, handler]
`),
	}
	jsonRules := Source{
		Name: "rules.json",
		Data: []byte(`{
  "schema": "thinmint.rules/v1",
  "rules": [
    {
      "id": "R_ANY", "title": "Union", "scope": "unit", "severity": "low", "claim": "admits",
      "select": {"from": "program.blocks", "as": "b", "where": {"any": [{"fact": ["alpha", "b"]}, {"fact": ["beta", "b"]}]}},
      "witness": "trace", "risk": "Risk.", "advice": "Advice."
    },
    {
      "id": "R_ALL", "title": "Intersection", "scope": "unit", "severity": "low", "claim": "admits",
      "select": {"from": "program.blocks", "as": "b", "where": {"all": [{"fact": ["alpha", "b"]}, {"fact": ["beta", "b"]}]}},
      "witness": "trace", "risk": "Risk.", "advice": "Advice."
    },
    {
      "id": "R_NOT", "title": "Negated", "scope": "unit", "severity": "low", "claim": "admits",
      "select": {"from": "program.blocks", "as": "b", "where": {"all": [{"fact": ["common", "b"]}, {"not": {"fact": ["alpha", "b"]}}]}},
      "witness": "trace", "risk": "Risk.", "advice": "Advice."
    },
    {
      "id": "R_PRED", "title": "Predicate choice", "scope": "unit", "severity": "low", "claim": "admits",
      "select": {"from": "program.blocks", "as": "b", "where": {"call": ["p.handler", "b"]}},
      "witness": "trace", "risk": "Risk.", "advice": "Advice."
    },
    {
      "id": "R_FIELD", "title": "Field traversal", "scope": "unit", "severity": "low", "claim": "admits",
      "select": {"from": "program.blocks", "as": "b", "where": {"exists": {"from": "program.patches", "as": "p", "where": {"fact": ["replaces", "p", "b"]}}}},
      "witness": "trace", "risk": "Risk.", "advice": "Advice."
    }
  ]
}`),
	}
	plan, err := Compile([]Source{yamlPreds, jsonRules}, reg)
	if err != nil {
		t.Fatal(err)
	}
	all := []string{"go", "js", "py"}
	factSurfs := map[string][]string{
		"alpha":         {"go", "py"},
		"beta":          {"js", "py"},
		"common":        {"go", "js", "py"},
		"kind:handler":  {"js", "py"},
		"field:patches": {"py"},
	}
	factReasons := map[string]map[string]string{
		"alpha":         {"js": "no alpha on js"},
		"beta":          {"go": "no beta on go"},
		"kind:handler":  {"go": "no handler syntax"},
		"field:patches": {"go": "no patch operation", "js": "no patch operation"},
	}
	check := func(id string, got, want map[string]string) {
		t.Helper()
		if !maps.Equal(got, want) {
			t.Errorf("%s exclusions = %v, want %v", id, got, want)
		}
	}
	for id, want := range map[string]map[string]string{
		"R_ANY":   nil,
		"R_ALL":   {"go": "no beta on go", "js": "no alpha on js"},
		"R_NOT":   nil,
		"R_PRED":  {"go": "no handler syntax"},
		"R_FIELD": {"go": "no patch operation", "js": "no patch operation"},
	} {
		check(id, plan.RuleSurfaceExclusions(id, all, factSurfs, factReasons), want)
	}
	if got := plan.RuleSurfaceExclusions("absent", all, factSurfs, factReasons); got != nil {
		t.Errorf("unknown rule returned exclusions %v", got)
	}
	check("no surfaces", plan.RuleSurfaceExclusions("R_ALL", nil, factSurfs, factReasons), nil)

	// Reject any unsupported rule keyword (no public escape hatch).
	rejected := Source{
		Name: "escape.yaml",
		Data: []byte(`schema: thinmint.rules/v1
rules:
  - id: R_ESC
    title: Rejected
    scope: unit
    severity: low
    claim: admits
    select:
      from: program.blocks
      as: b
      where: {fact: [common, b]}
    witness: trace
    risk: Risk.
    advice: Advice.
    unsupported:
      go: not allowed
`),
	}
	if _, err := Compile([]Source{rejected}, reg); err == nil {
		t.Fatal("expected unknown rule key 'unsupported' to be rejected by Compile")
	}

	// Paired fact co-occurrence excludes only when both facts bind the same lexical variable:
	// sibling existentials with the same name (or renamed) must NOT combine, while a shared
	// outer binder referenced inside a nested existential (as in T624) DOES combine.
	pairSrc := Source{
		Name: "pair.yaml",
		Data: []byte(`schema: thinmint.rules/v1
rules:
  - id: R_PAIR_SHARED_NESTED
    title: Shared outer variable referenced inside nested existential (T624 shape)
    scope: unit
    severity: low
    claim: admits
    select:
      from: program.blocks
      as: ex
      where:
        all:
          - fact: [alpha, ex]
          - exists:
              from: program.patches
              as: c
              where:
                fact: [beta, ex]
    witness: trace
    risk: Risk.
    advice: Advice.
  - id: R_PAIR_SIBLING_SAME_NAME
    title: Two sibling existentials binding the same name ex independently
    scope: unit
    severity: low
    claim: admits
    select:
      from: program.blocks
      as: root
      where:
        all:
          - exists:
              from: program.blocks
              as: ex
              where:
                fact: [alpha, ex]
          - exists:
              from: program.blocks
              as: ex
              where:
                fact: [beta, ex]
    witness: trace
    risk: Risk.
    advice: Advice.
  - id: R_PAIR_SIBLING_RENAMED
    title: Two sibling existentials with distinct names ex1 and ex2
    scope: unit
    severity: low
    claim: admits
    select:
      from: program.blocks
      as: root
      where:
        all:
          - exists:
              from: program.blocks
              as: ex1
              where:
                fact: [alpha, ex1]
          - exists:
              from: program.blocks
              as: ex2
              where:
                fact: [beta, ex2]
    witness: trace
    risk: Risk.
    advice: Advice.
`),
	}
	pairPlan, err := Compile([]Source{pairSrc}, reg)
	if err != nil {
		t.Fatal(err)
	}
	pairSurfs := map[string][]string{"alpha+beta": {"py"}}
	pairReasons := map[string]map[string]string{"alpha+beta": {"go": "no alpha+beta", "js": "no alpha+beta"}}
	for id, want := range map[string]map[string]string{
		"R_PAIR_SHARED_NESTED":     {"go": "no alpha+beta", "js": "no alpha+beta"},
		"R_PAIR_SIBLING_SAME_NAME": nil,
		"R_PAIR_SIBLING_RENAMED":   nil,
	} {
		check(id, pairPlan.RuleSurfaceExclusions(id, all, pairSurfs, pairReasons), want)
	}

	// Memoization: a diamond predicate chain computes each shared predicate once.
	var diamond strings.Builder
	diamond.WriteString("schema: thinmint.rules/v1\npredicates:\n")
	diamond.WriteString("  - name: p.l0\n    params: [{b: Block}]\n    where: {fact: [alpha, b]}\n")
	for i := 1; i <= 8; i++ {
		fmt.Fprintf(&diamond, "  - name: p.l%d\n    params: [{b: Block}]\n    where:\n      all:\n        - call: [p.l%d, b]\n        - call: [p.l%d, b]\n", i, i-1, i-1)
	}
	diamond.WriteString("rules:\n  - id: R_DIAMOND\n    title: Diamond\n    scope: unit\n    severity: low\n    claim: admits\n    select:\n      from: program.blocks\n      as: b\n      where: {call: [p.l8, b]}\n    witness: trace\n    risk: Risk.\n    advice: Advice.\n")
	dPlan, err := Compile([]Source{{Name: "diamond.yaml", Data: []byte(diamond.String())}}, reg)
	if err != nil {
		t.Fatal(err)
	}
	check("R_DIAMOND", dPlan.RuleSurfaceExclusions("R_DIAMOND", all, factSurfs, factReasons), map[string]string{"js": "no alpha on js"})
}

func TestGroupedCount(t *testing.T) {
	const active = "{from: block.visited, as: item, where: {fact: [active, item]}}"
	const count = "{compare: [eq, 1, {count: " + active + "}]}"
	for _, tc := range []struct {
		where         string
		grouped, want Truth
	}{
		{count, True, Unknown},
		{"{not: " + count + "}", True, Unknown},
		{count, False, True},
		{"{every: " + active + "}", True, True},
		{"{every: " + active + "}", False, False},
		{"{none: " + active + "}", True, False},
	} {
		p := build(t, rule(tc.where))
		roots := graph(false, True, tc.grouped)
		items := roots["program"].(*Node).Fields["entry"].(*Node).Fields["visited"].([]*Node)
		items[1].MarkGrouped()
		r := p.Eval("unit", roots, facts)
		tr, err := p.TraceRule("Sample", "unit", roots, facts)
		if err != nil || outcome(r) != tc.want || len(tr.Bindings) != 1 || tr.Bindings[0].Truth != tc.want {
			t.Errorf("%s grouped %s: want %s, got %s trace %+v (%v)", tc.where, tc.grouped, tc.want, outcome(r), tr, err)
		}
	}
}

func TestOmittedEvidenceFollowsTheAnswer(t *testing.T) {
	const call = "{call: [scope.some, block]}"
	const yes = "{fact: [same, block, block]}"
	const no = "{not: " + yes + "}"
	for _, tc := range []struct {
		name, where  string
		gap          Omission
		item, answer Truth
		limited      bool
	}{
		{"ordinary", call, Partial, False, Unknown, false},
		{"consulted", call, SliceBound, False, Unknown, true},
		{"witness", call, SliceBound, True, True, false},
		{"masked", "{all: [" + call + ", " + no + "]}", SliceBound, False, False, false},
		{"memo", "{any: [{all: [" + call + ", " + no + "]}, " + call + "]}", SliceBound, False, Unknown, true},
		{"memo masked", "{any: [{all: [" + call + ", " + no + "]}, " + yes + "]}", SliceBound, False, True, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := build(t, rule(tc.where), Source{Name: "policy.yaml", Data: []byte(predYAML)})
			roots := graph(false, tc.item)
			roots["program"].(*Node).Fields["entry"].(*Node).Mark(tc.gap, "visited")
			r := p.Eval("unit", roots, facts)
			if outcome(r) != tc.answer || (len(r.Cuts) > 0) != tc.limited {
				t.Fatalf("result %+v", r)
			}
			if tc.limited && (len(r.Cuts) != 1 || r.Cuts[0].Rule.ID != "Sample" || r.Cuts[0].Limit != SliceLimit) {
				t.Fatalf("cuts %+v", r.Cuts)
			}
			tr, err := p.TraceRule("Sample", "unit", roots, facts)
			if err != nil || len(tr.Bindings) != 1 || tr.Bindings[0].Truth != tc.answer {
				t.Fatalf("trace %+v err %v", tr, err)
			}
		})
	}
}

func TestLimitedSubjects(t *testing.T) {
	const ordinary = "{call: [scope.some, block]}"
	const capped = "{call: [scope.some, program.entry]}"
	const masked = "{all: [" + capped + ", {not: {fact: [same, block, block]}}]}"
	roots := graph(false, Unknown)
	root := roots["program"].(*Node)
	entry := &Node{ID: "entry", Fields: map[string]any{"visited": []*Node{}}}
	entry.Mark(SliceBound, "visited")
	root.Fields["entry"] = entry
	for _, tc := range []struct {
		expr    string
		limited bool
	}{
		{"{any: [" + ordinary + ", " + masked + "]}", false},
		{"{any: [" + masked + ", " + ordinary + ", " + capped + "]}", true},
	} {
		p := build(t, rule(tc.expr), Source{Name: "predicate.yaml", Data: []byte(predYAML)})
		r := p.Eval("unit", roots, facts)
		if r.Unknown != 1 || (len(r.Cuts) != 0) != tc.limited {
			t.Fatalf("%s: %+v", tc.expr, r)
		}
	}
	// Missing candidates cannot be ruled out by a filter on known subjects.
	p := build(t, rule(ordinary), Source{Name: "predicate.yaml", Data: []byte(predYAML)})
	root.Fields["blocks"] = []*Node{nil, entry}
	reject := func(*Node, Omission) bool { return false }
	for _, limit := range []bool{false, true} {
		if limit {
			root.Mark(SliceBound, "blocks")
		}
		r, err := p.EvalRule("Sample", "unit", roots, facts, reject)
		if err != nil || r.Unknown == 0 || (len(r.Cuts) > 0) != limit {
			t.Fatalf("selector cap %v: %+v %v", limit, r, err)
		}
	}
}
