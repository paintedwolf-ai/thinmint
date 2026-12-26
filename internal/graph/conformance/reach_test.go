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
