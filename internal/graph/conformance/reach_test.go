package conformance_test

import "testing"

// A call that is not resolved reaches what it is given, in whatever way. That
// it does not reach a value needs a proof.
func TestWhatAnUnresolvedCallReaches(t *testing.T) {
	const goHead = "package a\n\nimport \"testing\"\n\ntype Box struct{ part, other *Box }\n\nfunc TestA(t *testing.T) {\n\ta := makeA()\n\tb := makeB()\n\tbox := &Box{}\n"
	for name, c := range map[string]struct {
		python, golang string
		want           bool
	}{
		"an argument":          {"send(a)", "send(a)", true},
		"in a list":            {"send([b, a])", "send([]any{b, a})", true},
		"in a list of lists":   {"send([[a]])", "send([][]any{{a}})", true},
		"the receiver":         {"a.send()", "a.send()", true},
		"a part of it":         {"send(a.part)", "send(a.part)", true},
		"a member":             {"box.part = a\n    send(box)", "box.part = a\n\tsend(box)", true},
		"a member of a member": {"box.part = make()\n    box.part.part = a\n    send(box)", "box.part = &Box{}\n\tbox.part.part = a\n\tsend(box)", true},
		"in a function":        {"send(lambda: a)", "send(func() any { return a })", true},
		"inside a function":    {"box.part = a\n    send(lambda: box)", "box.part = a\n\tsend(func() any { return box })", true},
		"another value":        {"send(b)", "send(b)", false},
		"a member of another":  {"box.part = a\n    send(b)", "box.part = a\n\tsend(b)", false},
		"another field":        {"box.other = a\n    box.part = b\n    send(box)", "box.other = a\n\tbox.part = b\n\tsend(box)", true},
		"saved field":          {"box.part = a\n    old = box.part\n    box.part = b\n    send(old)", "box.part = a\n\told := box.part\n\tbox.part = b\n\tsend(old)", true},
		"through alias":        {"box.part = a\n    alias = box\n    alias.part = b\n    send(box)", "box.part = a\n\talias := box\n\talias.part = b\n\tsend(box)", false},
		"live closure":         {"box.part = a\n    read = lambda: box.part\n    box.part = b\n    send(read)", "box.part = a\n\tread := func() *Box { return box.part }\n\tbox.part = b\n\tsend(read)", false},
		"no longer a member":   {"box.part = a\n    box.part = b\n    send(box)", "box.part = a\n\tbox.part = b\n\tsend(box)", false},
	} {
		for surface, files := range map[string]map[string]string{
			"py": {"test_a.py": "class Box:\n    pass\n\n\ndef test_a():\n    a = makeA()\n    b = makeB()\n    box = Box()\n    " + c.python + "\n"},
			"go": {"a_test.go": goHead + "\t" + c.golang + "\n}\n"},
		} {
			checkReach(t, surface+" "+name, files, c.want, false)
		}
	}
}

func TestRecordReach(t *testing.T) {
	const head = `import "testing"
type Box struct{ part, other *Box }
func makeA() *Box { return &Box{} }
func makeB() *Box { return &Box{} }
func TestBox(t *testing.T) {
	a, b := makeA(), makeB()
`
	for _, start := range []string{"&Box{}; box.part = a", "&Box{part:a}"} {
		for _, c := range []struct {
			body              string
			reached, possible bool
		}{
			{"send(box.part)", true, false},
			{"send(box.other)", false, false},
			{"send(box)", true, false},
			{"box.part = b; send(box)", false, false},
			{"box.other = b; send(box)", true, false},
			{"alias := box; alias.part = b; send(box)", false, false},
			{"box.other = a; if choose() { box.part = b }; send(box)", true, false},
		} {
			body := "box := " + start + "; " + c.body
			checkReach(t, body, golang(head+body+"}"), c.reached, c.possible)
		}
	}
	// Without separating the two copies, neither candidate is certain.
	for _, name := range []string{"original", "copy"} {
		body := "original := Box{part:a}; copy := original; original.part = b; send(" + name + ")"
		checkReach(t, body, golang(head+body+"}"), false, true)
		body = "original := Box{}; copy := original; original.part = a; send(" + name + ")"
		checkReach(t, body, golang(head+body+"}"), false, true)
	}
}

func checkReach(t *testing.T, name string, files map[string]string, reached, possible bool) {
	t.Helper()
	test := lowered(t, files)
	seen := false
	for _, u := range test.Unknowns {
		if u.Call == nil || u.Call.Name != "send" && u.Call.Name != "a.send" {
			continue
		}
		for _, v := range test.Values {
			if v.Kind == "call" && v.Name == "makeA" {
				seen = true
				if is, perhaps, bounded := u.ReachesDetail(v); is != reached || perhaps != possible || bounded {
					t.Errorf("%s: reached=%t uncertain=%t bounded=%t, want %t %t false", name, is, perhaps, bounded, reached, possible)
				}
			}
		}
	}
	if !seen {
		t.Errorf("%s: missing call or target", name)
	}
}

func TestHeldRowSoleTargetAndPositive(t *testing.T) {
	t.Parallel()
	plan := *pairPlan(t)
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			t.Parallel()
			for _, method := range []string{"each", "for"} {
				for _, head := range []string{"test." + method + "([0,1])", "const run = test." + method + "([0,1]); run"} {
					src := "import {test,expect} from 'vitest'; " + head + "('present', n => { expect(n).toBeTruthy() })"
					files := map[string]string{"rates.test." + ext: src}
					r, err := readCore(files)
					if err != nil {
						t.Fatal(err)
					}
					if len(r.all()) != 2 {
						t.Fatalf("%s: got %d rows, want 2", head, len(r.all()))
					}
					for i, g := range r.all() {
						cell := g.Parameters[0].Value
						if cell != g.Checks[0].Operands[0] || cell.Unknown || cell.Kind != "number" || cell.Raw != []string{"0", "1"}[i] {
							t.Errorf("%s: wrong input to check %d: %+v", head, i, cell)
						}
						target := "rates.test." + ext + "::" + g.Name
						rowGot, rowDetail, _ := answer(plan, pair{Surface: ext, Rule: "T405"}, &pairCase{Target: target, Expect: "clear", files: files})
						if rowGot != "clear" {
							t.Errorf("%s row %s: expected clear as sole target, got %s (%s)", head, g.Name, rowGot, rowDetail)
						}
					}
					posSrc := "import {test,expect} from 'vitest'; " + head + "('present', n => { expect(true).toBeTruthy() })"
					posFiles := map[string]string{"rates.test." + ext: posSrc}
					for _, name := range []string{"present[0]", "present[1]"} {
						target := "rates.test." + ext + "::" + name
						posGot, posDetail, _ := answer(plan, pair{Surface: ext, Rule: "T405"}, &pairCase{Target: target, Expect: "match", files: posFiles})
						if posGot != "match" {
							t.Errorf("%s positive %s: expected match, got %s (%s)", head, name, posGot, posDetail)
						}
					}
				}
			}
		})
	}
}

func TestHeldLostFocusSiblingMaySkip(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct {
				name        string
				body        string
				wantTests   int
				wantSkipped bool
				wantMaySkip bool
			}{
				{
					name:        "intact_only",
					body:        "test('first', () => { expect(1).toBe(1) }); const run = test.extend({}); run.only('a', () => { expect(2).toBe(2) })",
					wantTests:   2,
					wantSkipped: true,
					wantMaySkip: false,
				},
				{
					name:        "handoff_only",
					body:        "test('first', () => { expect(1).toBe(1) }); const run = test.extend({}); handOff(run); run.only('a', () => { expect(2).toBe(2) })",
					wantTests:   1,
					wantSkipped: false,
					wantMaySkip: true,
				},
				{
					name:        "conditional_handoff_only",
					body:        "test('first', () => { expect(1).toBe(1) }); const run = test.extend({}); handOff(run); (cond ? run.only : run)('a', () => { expect(2).toBe(2) })",
					wantTests:   1,
					wantSkipped: false,
					wantMaySkip: true,
				},
				{
					name:        "conditional_unreachable_handoff_only",
					body:        "test('first', () => { expect(1).toBe(1) }); const run = test.extend({}); handOff(run); (false ? run.only : run)('a', () => { expect(2).toBe(2) })",
					wantTests:   2,
					wantSkipped: false,
					wantMaySkip: false,
				},
				{
					name:        "handoff_plain",
					body:        "test('first', () => { expect(1).toBe(1) }); const run = test.extend({}); handOff(run); run('a', () => { expect(2).toBe(2) })",
					wantTests:   2,
					wantSkipped: false,
					wantMaySkip: false,
				},
				{
					name:        "unrelated_local_only",
					body:        "test('first', () => { expect(1).toBe(1) }); const local = makeObj(); local.only('a', () => { expect(2).toBe(2) })",
					wantTests:   1,
					wantSkipped: false,
					wantMaySkip: false,
				},
				{
					name:        "unreachable_handoff_only",
					body:        "test('first', () => { expect(1).toBe(1) }); const run = test.extend({}); handOff(run); if (false) { run.only('a', () => { expect(2).toBe(2) }) }",
					wantTests:   1,
					wantSkipped: false,
					wantMaySkip: false,
				},
			} {
				r, err := readCore(map[string]string{
					"focus.test." + ext: "import { test, expect } from 'vitest'; " + tc.body,
				})
				if err != nil {
					t.Fatalf("%s: %v", tc.name, err)
				}
				all := r.all()
				if len(all) != tc.wantTests {
					t.Fatalf("%s: got %d tests, want %d", tc.name, len(all), tc.wantTests)
				}
				first := all[0]
				if first.Name != "first" || first.Skipped != tc.wantSkipped || first.MaySkip != tc.wantMaySkip {
					t.Errorf("%s: first=(name=%q skipped=%t maySkip=%t), want (first, skipped=%t, maySkip=%t)",
						tc.name, first.Name, first.Skipped, first.MaySkip, tc.wantSkipped, tc.wantMaySkip)
				}
			}
		})
	}
}
