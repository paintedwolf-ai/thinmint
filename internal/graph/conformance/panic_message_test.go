package conformance_test

import "testing"

func TestPanicMessage(t *testing.T) {
	for _, tc := range []struct {
		mark, variant string
		operands      int
	}{
		{"should_panic", "any", 0},
		{`should_panic(expected="item")`, "", 1},
		{`should_panic = "item"`, "", 1},
		{`should_panic=r#"item"#`, "", 1},
		{`should_panic(expected = r#"item"#)`, "", 1},
		{"should_panic(expected = \"\\\n   item\")", "", 1},
		{`should_panic = ""`, "unknown_failure", 0},
		{`should_panic = ITEM`, "unknown_failure", 0},
		{`should_panic(expected = "")`, "unknown_failure", 0},
		{`should_panic(expected = r#""#)`, "unknown_failure", 0},
		{"should_panic(expected = \"\\\n   \")", "unknown_failure", 0},
		{`should_panic(expected = ITEM)`, "unknown_failure", 0},
		{`should_panic(expected = concat!("it", "em"))`, "unknown_failure", 0},
		{`should_panic(other = "item")`, "unknown_failure", 0},
		{`should_panic("item")`, "unknown_failure", 0},
		{`should_panic(expected="x", expected="item")`, "unknown_failure", 0},
	} {
		t.Run(tc.mark, func(t *testing.T) {
			g := lowered(t, map[string]string{"tests/stock.rs": "#[test]\n#[" + tc.mark + "]\nfn empty(){panic!(\"missing item\");}"})
			if len(g.Checks) != 1 {
				t.Fatalf("got %d checks, want the test expectation", len(g.Checks))
			}
			c := g.Checks[0]
			if c.Kind != "throws" || c.Variant != tc.variant || len(c.Operands) != tc.operands {
				t.Errorf("got %s/%s and %d operands, want throws/%s and %d", c.Kind, c.Variant, len(c.Operands), tc.variant, tc.operands)
			}
			if len(c.Operands) == 1 {
				if message, known := c.Operands[0].StringValue(); !known || message != "item" {
					t.Errorf("expected message = %q, known = %t", message, known)
				}
			}
		})
	}
	g := lowered(t, map[string]string{"tests/stock.rs": `#[test] fn empty(){ should_panic!(expected = "item"); }`})
	if len(g.Checks) != 0 || len(g.Unknowns) == 0 {
		t.Error("a macro call does not establish a test annotation")
	}
}
