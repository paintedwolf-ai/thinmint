package main

import (
	"fmt"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func productionValuePlan(t *testing.T) *query.Plan {
	const subject = `schema: thinmint.rules/v1
rules:
- id: RESULT
  title: Selected value
  scope: test
  severity: high
  claim: cannot_fail
  gate: true
  select: {from: test.subjects, as: item, where: {fact: [production_value, item]}}
  witness: source_span
  risk: Review the value.
  advice: Check the result.
`
	custom, err := query.Compile([]query.Source{{Name: "subject.yaml", Data: []byte(subject)}}, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}
	return custom
}

func TestValueFindingInputs(t *testing.T) {
	t.Parallel()
	custom := productionValuePlan(t)
	for _, lang := range []struct{ file, lib, production, body, method, assign string }{
		{"test_render.py", "label.py", `def render(text): return str(text + "!")
class Label:
    def __init__(self, name): self.name = name
    def render(self): return self.name
`, "from label import render\ndef test_label():\n    %sassert 'a' in render(%s)\n", "from label import Label\ndef test_label():\n    label = Label(%s)\n    assert label.render() == 'ok'\n", "name = %s\n    "},
		{"label_test.go", "label.go", `package label
func render(text string) string {return text + "!"}
type Label string
func (l Label) Render() string { return string(l) }
`, "package label\nimport \"testing\"\nimport \"strings\"\nfunc TestLabel(t *testing.T){\n %sif !strings.Contains(render(%s), \"a\"){ t.Fatal() }\n}\n", "package label\nimport \"testing\"\nfunc TestLabel(t *testing.T){\n label := Label(%s)\n if label.Render()!=\"ok\" { t.Fatal() }\n}\n", "name := %s\n "},
	} {
		for _, kind := range []string{"direct", "alias", "receiver"} {
			t.Run(lang.file+"/"+kind, func(t *testing.T) {
				t.Parallel()
				files := func(raw string) map[string]string {
					var src string
					switch kind {
					case "receiver":
						src = fmt.Sprintf(lang.method, raw)
					case "alias":
						src = fmt.Sprintf(lang.body, fmt.Sprintf(lang.assign, raw), "name")
					default:
						src = fmt.Sprintf(lang.body, "", raw)
					}
					return map[string]string{lang.lib: lang.production, lang.file: src}
				}
				r := newIdentityRepo(t, files(`"a b"`))
				rule := "T307"
				r.plan = bundledPlanForTests(t)
				if kind == "receiver" {
					rule = "RESULT"
					r.plan = custom
				}
				ids := findingIDs(r.scan(engine.Options{}), rule)
				if len(ids) != 1 {
					t.Fatalf("expected one %s finding, got %v", rule, ids)
				}
				cases := []struct {
					name, raw string
					changed   bool
				}{
					{"formatting", `   "a b"  `, false},
					{"literal", `"a  b"`, true},
					{"wrapping", "\n    \"a b\",\n", false},
				}
				for _, tc := range cases {
					if kind == "alias" && tc.name == "wrapping" {
						continue // The initializer isn't a call argument.
					}
					r.replace(files(tc.raw))
					seen := r.scan(engine.Options{Acknowledgements: acknowledge(ids)})
					after := findingIDs(seen, rule)
					changed := r.scan(engine.Options{Base: "HEAD"})
					now := findingIDs(changed, rule)
					if !tc.changed {
						if len(now) > 0 && (len(now) != 1 || now[0] != ids[0] || changed.IsNewFinding(changed.Groups[0], now[0])) {
							t.Errorf("%s changed scan: %v", tc.name, now)
						}
						if len(after) != 0 || seen.Run.Acknowledged != 1 {
							t.Errorf("%s lost acknowledgement: %v", tc.name, after)
						}
						continue
					}
					if len(after) != 1 || after[0] == ids[0] || seen.Run.Acknowledged != 0 {
						t.Errorf("%s kept old acknowledgement: %v", tc.name, after)
					}
					if len(now) != 1 || len(after) != 1 || now[0] != after[0] || !changed.IsNewFinding(changed.Groups[0], now[0]) {
						t.Errorf("%s changed scan: %v", tc.name, now)
					}
				}
			})
		}
	}
}

func TestReplayedValueIdentity(t *testing.T) {
	t.Parallel()
	files := func(call, checks string) map[string]string {
		return map[string]string{
			"prod.py":        "def bump(n): return n + 1\n",
			"test_review.py": "from prod import bump\ndef test_change():\n    x = " + call + "\n    assert " + checks + "\n",
		}
	}
	const call = "bump(4)"
	for _, tc := range []struct{ name, before, reordered, after, different string }{
		{"bound", "x > 3", "x > 3", "x >= 3", "x >= 2"},
		// Reordering the same obligations may change which passing example is found first.
		{"equality", "x != 7\n    assert x == 5", "x == 5\n    assert x != 7", "x > 3", "x > 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newIdentityRepo(t, files(call, tc.before))
			r.plan = bundledPlanForTests(t)
			r.replace(files(call, tc.after))
			ids := findingIDs(r.scan(engine.Options{Base: "HEAD"}), "T501")
			if len(ids) != 1 {
				t.Fatalf("expected one T501 finding, got %v", ids)
			}
			if tc.reordered != tc.before {
				r.replace(files(call, tc.reordered))
				runGit(t, r.dir, "commit", "-qm", "reorder equivalent checks")
			}
			opts := engine.Options{Base: "HEAD", Acknowledgements: acknowledge(ids)}
			r.replace(files("bump(\n        4,\n    )", tc.after))
			ack := r.scan(opts)
			if got := findingIDs(ack, "T501"); len(got) != 0 || ack.Run.Acknowledged != 1 {
				t.Errorf("equivalent revision lost acknowledgement %v: %v", ids, got)
			}
			r.replace(files(call, tc.different))
			newEdit := r.scan(opts)
			if got := findingIDs(newEdit, "T501"); len(got) != 1 || got[0] == ids[0] || newEdit.Run.Acknowledged != 0 {
				t.Errorf("different revision kept acknowledgement %v: %v", ids, got)
			}
		})
	}
}

func TestDeclaredResultAcknowledgements(t *testing.T) {
	t.Parallel()
	files := func(names, argument, checked string) map[string]string {
		return map[string]string{
			"word.go": "package p\nfunc size(n int)(int,int){return n,n+1}\n",
			"word_test.go": fmt.Sprintf(`package p
import "testing"
func TestWord(t *testing.T) {
    %s := size(%s)
    _, _ = %s
    if %s != 4 { t.Fatal() }
}
`, names, argument, names, checked),
		}
	}
	plan := productionValuePlan(t)
	for _, tc := range []struct{ slot, renamed string }{{"a", "x"}, {"b", "b"}} {
		t.Run(tc.slot, func(t *testing.T) {
			t.Parallel()
			r := newIdentityRepo(t, files("a,b", "4", tc.slot))
			r.plan = plan
			ids := findingIDs(r.scan(engine.Options{}), "RESULT")
			if len(ids) != 1 {
				t.Fatalf("base result: %v", ids)
			}
			for _, edit := range []struct {
				name, names, argument, checked string
				same                           bool
			}{
				{"rename", "x,b", "4", tc.renamed, true},
				{"wrap", "a,b", "\n        4,\n    ", tc.slot, true},
				{"input", "a,b", "5", tc.slot, false},
				{"slot", "b,a", "4", tc.slot, false},
			} {
				r.replace(files(edit.names, edit.argument, edit.checked))
				seen := r.scan(engine.Options{Acknowledgements: acknowledge(ids)})
				got := findingIDs(seen, "RESULT")
				if edit.same {
					if seen.Run.Acknowledged != 1 || len(got) != 0 {
						t.Errorf("%s lost acknowledgement %v: %v", edit.name, ids, got)
					}
				} else if seen.Run.Acknowledged != 0 || len(got) != 1 || got[0] == ids[0] {
					t.Errorf("%s kept acknowledgement %v: %v", edit.name, ids, got)
				}
			}
		})
	}
}

func TestSlotBaseComparison(t *testing.T) {
	t.Parallel()
	const policy = `schema: thinmint.rules/v1
rules:
- id: KNOWN
  title: Known argument
  scope: test
  claim: cannot_fail
  gate: true
  severity: high
  select: {from: test.subjects, as: item, where: {exists: {from: item.arguments, as: arg, where: {fact: [text, arg]}}}}
  witness: source_span
  risk: review
  advice: inspect
`
	plan, err := query.Compile([]query.Source{{Name: "value.yaml", Data: []byte(policy)}}, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}
	files := func(extra string) map[string]string {
		return map[string]string{
			"store.go": `package store
func load(s string)(int,string){return 1,s+"x"}
func tag(s string)(int,string){return 1,s+"z"}
`, "store_test.go": `package store
import "testing"
import "strings"
func TestLabel(t *testing.T){
    _, note := load(external())
    if !strings.Contains(note, "x") {t.Fatal()}
    ` + extra + `
}
`}
	}

	for _, name := range []string{"load", "tag"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newIdentityRepo(t, files(""))
			r.plan = plan
			r.replace(files(`_, label := ` + name + `("ab")
    if !strings.Contains(label, "a") {t.Fatal()}`))
			found := r.scan(engine.Options{Base: "HEAD"})

			if len(found.Groups) != 1 || len(found.Groups[0].Findings) != 1 {
				t.Fatalf("want one known text argument, got %v", found.Groups)
			}
			g := found.Groups[0]
			id := g.Findings[0].ID
			unknown := name == "load"
			if found.BaseUnknown(g, id) != unknown || found.IsNewFinding(g, id) == unknown {
				t.Fatalf("new %t, base unknown %t", found.IsNewFinding(g, id), found.BaseUnknown(g, id))
			}
		})
	}
}
