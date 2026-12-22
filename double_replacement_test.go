package main

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// probeRule writes a test-scope rule. Paired with its negation, silence from
// both distinguishes unknown from false in scan output.
func probeRule(id, from, where string) string {
	return "- id: " + id + "\n  title: " + id + "\n  scope: test\n  severity: low\n  claim: cannot_fail\n" +
		"  select:\n    from: " + from + "\n    as: x\n    where: " + where + "\n" +
		"  witness: source_span\n  risk: Probe.\n  advice: None.\n"
}

// scanProbes returns the probe IDs reported for each test.
func scanProbes(t *testing.T, files map[string]string, rules ...string) map[string][]string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "probes.yaml")
	if err := os.WriteFile(path, []byte("schema: thinmint.rules/v1\nrules:\n"+strings.Join(rules, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := compile(path, false)
	if err != nil {
		t.Fatal(err)
	}
	initFactTestRepo(t, files)
	rep, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Run.Truncated != 0 {
		t.Fatalf("truncated: %v", rep.Run.Warnings)
	}
	got := map[string][]string{}
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if !slices.Contains(got[g.Test], f.Rule.ID) {
				got[g.Test] = append(got[g.Test], f.Rule.ID)
			}
		}
	}
	return got
}

// truthOf reads a probe, its negation and a presence probe back as one value.
func truthOf(ids []string) string {
	holds, denied := slices.Contains(ids, "HOLDS"), slices.Contains(ids, "DENIED")
	switch {
	case !slices.Contains(ids, "PRESENT"):
		return "absent"
	case holds && denied:
		return "both"
	case holds:
		return "true"
	case denied:
		return "false"
	}
	return "unknown"
}

// The subject is the call whose argument is 5.
const subjectCall = "{fact: [production, x]}, {not: {fact: [within_production, x]}}"

var replacementProbes = []string{
	probeRule("PRESENT", "test.operations", "{all: ["+subjectCall+"]}"),
	probeRule("HOLDS", "test.operations", "{all: ["+subjectCall+", {exists: {from: test.patches, as: p, where: {fact: [replaces, p, x]}}}]}"),
	probeRule("DENIED", "test.operations", "{all: ["+subjectCall+", {exists: {from: test.patches, as: p, where: {not: {fact: [replaces, p, x]}}}}]}"),
}

type replacementCase struct{ name, want, src string }

func checkReplacements(t *testing.T, support map[string]string, cases []replacementCase, file func(replacementCase) (path, src string)) {
	t.Helper()
	files := maps.Clone(support)
	for _, c := range cases {
		path, src := file(c)
		files[path] = src
	}
	got := scanProbes(t, files, replacementProbes...)
	for _, c := range cases {
		if truth := truthOf(got[c.name]); truth != c.want {
			t.Errorf("%s: replaces = %s, want %s\n%s", c.name, truth, c.want, c.src)
		}
	}
	// The bundled rule reports exactly the proven replacements. With two
	// patches, one can replace the subject while the other does not.
	rep := lossScan(t, nil, files)
	flagged := map[string]bool{}
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			flagged[g.Test] = flagged[g.Test] || f.Rule.ID == "T609"
		}
	}
	for _, c := range cases {
		if flagged[c.name] != (c.want == "true" || c.want == "both") {
			t.Errorf("%s: T609 = %v with replaces %s", c.name, flagged[c.name], c.want)
		}
	}
}

func TestWebSpyReplacesOnlyWhenConfigured(t *testing.T) {
	const call = "expect(shop.price(5)).toBe(10);"
	cases := []replacementCase{
		{"bare spy", "false", `vi.spyOn(shop, "price"); ` + call},
		{"bare jest spy", "false", `jest.spyOn(shop, "price"); ` + call},
		{"observed spy", "false", `const s = vi.spyOn(shop, "price"); ` + call + ` expect(s).toHaveBeenCalled();`},
		{"return value", "true", `vi.spyOn(shop, "price").mockReturnValue(10); ` + call},
		{"jest return value", "true", `jest.spyOn(shop, "price").mockReturnValue(10); ` + call},
		{"resolved value", "true", `vi.spyOn(shop, "price").mockResolvedValue(10); ` + call},
		{"implementation", "true", `vi.spyOn(shop, "price").mockImplementation(() => 10); ` + call},
		{"named spy", "true", `const s = vi.spyOn(shop, "price"); s.mockReturnValue(10); ` + call},
		{"through member", "true", `vi.spyOn(shop, "price"); shop.price.mockReturnValue(10); ` + call},
		{"other member", "false", `vi.spyOn(shop, "tax").mockReturnValue(10); ` + call},
		{"after call", "false", call + ` vi.spyOn(shop, "price").mockReturnValue(10);`},
		{"restored", "false", `const s = vi.spyOn(shop, "price").mockReturnValue(1); s.mockRestore(); ` + call},
		{"all restored", "false", `vi.spyOn(shop, "price").mockReturnValue(1); vi.restoreAllMocks(); ` + call},
		{"once", "true", `vi.spyOn(shop, "price").mockReturnValueOnce(10); ` + call},
		{"reset", "unknown", `const s = vi.spyOn(shop, "price").mockReturnValue(1); s.mockReset(); ` + call},
		{"delegates", "unknown", `const real = shop.price; vi.spyOn(shop, "price").mockImplementation((x) => real(x)); ` + call},
		{"dynamic member", "unknown", `vi.spyOn(shop, pick()).mockReturnValue(10); ` + call},
		{"one branch", "unknown", `if (process.env.X) { vi.spyOn(shop, "price").mockReturnValue(10); } ` + call},
		{"spy escapes", "unknown", `const s = vi.spyOn(shop, "price").mockReturnValue(1); settle(s); ` + call},
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			support := map[string]string{"shop." + ext: "export function price(x) { return x * 2; }\nexport function tax(x) { return x * 0.1; }\n"}
			checkReplacements(t, support, cases, func(c replacementCase) (string, string) {
				return strings.ReplaceAll(c.name, " ", "_") + ".test." + ext,
					"import * as shop from \"./shop\";\ntest(\"" + c.name + "\", () => { " + c.src + " });\n"
			})
		})
	}
}

// A sinon stub replaces its target, but no table models its lifetime.
func TestUnmodeledStubStaysUnknown(t *testing.T) {
	got := scanProbes(t, map[string]string{
		"shop.js":      "export function price(x) { return x * 2; }\n",
		"shop.test.js": "import * as shop from \"./shop\";\ntest(\"stubbed\", () => { sinon.stub(shop, \"price\").returns(10); expect(shop.price(5)).toBe(10); });\n",
	}, replacementProbes...)
	if truth := truthOf(got["stubbed"]); truth != "unknown" {
		t.Fatalf("replaces under sinon.stub = %s, want unknown", truth)
	}
}

func TestPythonPatchReplacesTheCallingBinding(t *testing.T) {
	const module, named = "import shop", "from shop import price"
	cases := []struct {
		replacementCase
		imports string
	}{
		{replacementCase{"test_with", "true", "def test_with():\n    with patch('shop.price', return_value=10):\n        assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_decorated", "true", "@patch('shop.price', return_value=10)\ndef test_decorated(fake):\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_injected", "true", "@patch('shop.price')\ndef test_injected(fake):\n    fake.return_value = 10\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_injected_wraps", "unknown", "@patch('shop.price')\ndef test_injected_wraps(fake):\n    fake.side_effect = ORIGINAL\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_second_param", "both", "@patch('shop.tax')\n@patch('shop.price')\ndef test_second_param(price, tax):\n    tax.side_effect = ORIGINAL\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_object", "true", "def test_object():\n    with patch.object(shop, 'price', return_value=10):\n        assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_started", "true", "def test_started():\n    p = patch('shop.price', return_value=10)\n    p.start()\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_setattr", "true", "def test_setattr(monkeypatch):\n    monkeypatch.setattr(shop, 'price', lambda x: 10)\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_setattr_path", "true", "def test_setattr_path(monkeypatch):\n    monkeypatch.setattr('shop.price', lambda x: 10)\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_own_binding", "true", "def test_own_binding():\n    with patch('test_own_binding.price', return_value=10):\n        assert price(5) == 10\n"}, named},

		{replacementCase{"test_other_binding", "false", "def test_other_binding():\n    with patch('shop.price', return_value=1):\n        assert price(5) == 10\n"}, named},
		{replacementCase{"test_other_name", "false", "def test_other_name():\n    with patch('shop.tax', return_value=1):\n        assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_after_block", "false", "def test_after_block():\n    with patch('shop.price', return_value=1):\n        pass\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_before_block", "false", "def test_before_block():\n    got = shop.price(5)\n    with patch('shop.price', return_value=1):\n        pass\n    assert got == 10\n"}, module},
		{replacementCase{"test_not_started", "false", "def test_not_started():\n    p = patch('shop.price', return_value=1)\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_stopped", "false", "def test_stopped():\n    p = patch('shop.price', return_value=1)\n    p.start()\n    p.stop()\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_undone", "false", "def test_undone(monkeypatch):\n    monkeypatch.setattr(shop, 'price', lambda x: 1)\n    monkeypatch.undo()\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_context_over", "false", "def test_context_over(monkeypatch):\n    with monkeypatch.context() as m:\n        m.setattr(shop, 'price', lambda x: 1)\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_raise_leaves_block", "false", "def test_raise_leaves_block():\n    with pytest.raises(ValueError):\n        with patch('shop.price', return_value=1):\n            raise ValueError()\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_caught_raise", "false", "def test_caught_raise():\n    try:\n        with patch('shop.price', return_value=1):\n            raise ValueError()\n    except ValueError:\n        pass\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_finally_discards", "false", "def test_finally_discards():\n    for _ in [1]:\n        try:\n            with patch('shop.price', return_value=1):\n                raise ValueError()\n        finally:\n            break\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_helper_returns", "false", "def helper():\n    with patch('shop.price', return_value=1):\n        return 1\n\ndef test_helper_returns():\n    helper()\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_until_finally", "true", "def test_until_finally():\n    p = patch('shop.price', return_value=10)\n    p.start()\n    try:\n        assert shop.price(5) == 10\n    finally:\n        p.stop()\n"}, module},

		{replacementCase{"test_raise_before_start", "unknown", "def test_raise_before_start():\n    p = patch('shop.price', return_value=1)\n    with pytest.raises(ValueError):\n        boom()\n        p.start()\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_raise_before_stop", "unknown", "def test_raise_before_stop():\n    p = patch('shop.price', return_value=10)\n    p.start()\n    with pytest.raises(ValueError):\n        boom()\n        p.stop()\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_unknown_manager", "unknown", "def test_unknown_manager():\n    p = patch('shop.price', return_value=1)\n    with quiet():\n        boom()\n        p.start()\n    assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_in_handler", "unknown", "def test_in_handler():\n    p = patch('shop.price', return_value=1)\n    try:\n        boom()\n        p.start()\n        raise ValueError()\n    except ValueError:\n        assert shop.price(5) == 10\n"}, module},

		{replacementCase{"test_wraps", "unknown", "def test_wraps():\n    with patch('shop.price', wraps=shop.price):\n        assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_side_effect", "unknown", "def test_side_effect():\n    with patch('shop.price', side_effect=shop.price):\n        assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_new_original", "unknown", "def test_new_original():\n    with patch('shop.price', new=shop.price):\n        assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_dynamic", "unknown", "def test_dynamic():\n    with patch(TARGET, return_value=10):\n        assert shop.price(5) == 10\n"}, module},
		{replacementCase{"test_branch", "unknown", "def test_branch():\n    p = patch('shop.price', return_value=10)\n    if FLAG:\n        p.start()\n    assert shop.price(5) == 10\n"}, module},
	}
	files := map[string]string{}
	var plain []replacementCase
	for _, c := range cases {
		files[c.name] = "from unittest.mock import patch\nimport pytest\n" + c.imports + "\nORIGINAL = shop_original\n\n" + c.src
		plain = append(plain, c.replacementCase)
	}
	support := map[string]string{"shop.py": "def price(x):\n    return x * 2\n\ndef tax(x):\n    return x * 0.1\n"}
	checkReplacements(t, support, plain, func(c replacementCase) (string, string) { return c.name + ".py", files[c.name] })
}

// Two modules share a path suffix. Only the one the test imports is patched.
func TestPythonPatchDoesNotGuessTheModule(t *testing.T) {
	body := func(name, target string) string {
		return "from unittest.mock import patch\nimport shop\n\ndef " + name + "():\n    with patch('" + target + "', return_value=10):\n        assert shop.price(5) == 10\n"
	}
	support := map[string]string{
		"shop.py":            "def price(x):\n    return x * 2\n",
		"legacy/__init__.py": "",
		"legacy/shop.py":     "def price(x):\n    return x * 3\n",
	}
	cases := []replacementCase{
		{"test_same", "true", body("test_same", "shop.price")},
		{"test_legacy", "false", body("test_legacy", "legacy.shop.price")},
		{"test_absent", "unknown", body("test_absent", "missing.shop.price")},
	}
	checkReplacements(t, support, cases, func(c replacementCase) (string, string) { return c.name + ".py", c.src })
}

// Production may call its own collaborator. A patch on that collaborator
// leaves the subject real.
func TestPatchedCollaboratorInsideProduction(t *testing.T) {
	rep := lossScan(t, nil, map[string]string{
		"shop.py":      "def tax(x):\n    return x * 2\n\ndef total(x):\n    return x + tax(x)\n",
		"test_shop.py": "from unittest.mock import patch\nimport shop\n\ndef test_total():\n    with patch('shop.tax', return_value=1):\n        assert shop.total(5) == 6\n\ndef test_tax():\n    with patch('shop.tax', return_value=1):\n        assert shop.tax(5) == 1\n",
	})
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T609" && g.Test == "test_total" {
				t.Fatalf("collaborator patch reported as a replaced subject: %+v", f)
			}
		}
	}
	if !hasRuleForTest(*rep, "T609", "test_tax") {
		t.Fatal("direct call to the patched function was not reported")
	}
}

func TestComplementaryGuardTruth(t *testing.T) {
	guards := func(where string) string { return "{exists: {from: x.controls, as: g, where: " + where + "}}" }
	probes := []string{
		probeRule("PRESENT", "test.checks", guards("{any: [{fact: [literal, g]}, {not: {fact: [literal, g]}}]}")),
		probeRule("HOLDS", "test.checks", guards("{fact: [complementary, x, g]}")),
		probeRule("DENIED", "test.checks", guards("{not: {fact: [complementary, x, g]}}")),
	}
	cases := []struct{ name, want, guard, check string }{
		{"test_same_order", "true", "r != 2", "r == 2"},
		{"test_swapped", "true", "2 != r", "r == 2"},
		{"test_negated", "true", "not r == 2", "r == 2"},
		{"test_disjunction", "true", "r != 2 or n > 3", "r == 2"},
		{"test_truthiness", "true", "r", "not r"},
		{"test_entailed", "true", "r != 3", "r != 2"},
		{"test_same_relation", "false", "r == 2", "r == 2"},
		{"test_other_literal", "false", "r != 3", "r == 2"},
		{"test_same_truthiness", "false", "r", "r"},
		{"test_unresolved", "unknown", "ghost()", "r == 2"},
		{"test_named_guard", "false", "ready", "r == 2"},
		{"test_ordering", "unknown", "r > 2", "r == 2"},
	}
	src := "from shop import price\n"
	for _, c := range cases {
		src += "\ndef " + c.name + "():\n    r = price(1)\n    n = 1\n    if " + c.guard + ":\n        assert " + c.check + "\n"
	}
	got := scanProbes(t, map[string]string{"shop.py": "def price(x):\n    return x * 2\n", "test_guard.py": src}, probes...)
	for _, c := range cases {
		if truth := truthOf(got[c.name]); truth != c.want {
			t.Errorf("if %s: assert %s: complementary = %s, want %s", c.guard, c.check, truth, c.want)
		}
	}
}

func TestFlowThroughUnresolvedCallIsUnknown(t *testing.T) {
	const subject = "{fact: [production, x]}, "
	flow := func(where string) string {
		return "{all: [" + subject + "{exists: {from: test.operations, as: s, where: {all: [{fact: [production, s]}, {not: {fact: [same, s, x]}}, {exists: {from: s.results, as: a, where: {exists: {from: x.arguments, as: b, where: " + where + "}}}}]}}}]}"
	}
	probes := []string{
		probeRule("PRESENT", "test.operations", "{all: ["+subject+"{exists: {from: x.arguments, as: b, where: {fact: [call_value, b]}}}]}"),
		probeRule("HOLDS", "test.operations", flow("{fact: [flows_to, a, b]}")),
		probeRule("DENIED", "test.operations", "{all: ["+subject+"{exists: {from: x.arguments, as: b, where: {fact: [call_value, b]}}}, {exists: {from: test.operations, as: s, where: {all: [{fact: [production, s]}, {not: {fact: [same, s, x]}}, {exists: {from: s.results, as: a, where: {exists: {from: x.arguments, as: b, where: {not: {fact: [flows_to, a, b]}}}}}}]}}}]}"),
	}
	cases := []struct{ name, want, step string }{
		{"test_direct", "true", "b = a"},
		{"test_resolved", "true", "b = shift(a)"},
		{"test_ghost", "unknown", "b = ghost(a)"},
		{"test_unrelated", "false", "b = shift(1)"},
	}
	src := "from shop import first, last\n\ndef shift(v):\n    return v + 1\n"
	for _, c := range cases {
		src += "\ndef " + c.name + "():\n    a = first(1)\n    " + c.step + "\n    assert last(b) == 3\n"
	}
	got := scanProbes(t, map[string]string{"shop.py": "def first(x):\n    return x * 2\n\ndef last(x):\n    return x * 3\n", "test_flow.py": src}, probes...)
	for _, c := range cases {
		if truth := truthOf(got[c.name]); truth != c.want {
			t.Errorf("%s: flows_to = %s, want %s", c.step, truth, c.want)
		}
	}
}
