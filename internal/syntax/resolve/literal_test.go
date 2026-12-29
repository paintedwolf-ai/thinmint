package resolve

import "testing"

func TestLiteralReceiverTypes(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"lib.rs": `fn compare(owned: String) {
    let text = "a";
    let raw = r#"a"#;
    let bytes = b"a";
    let cstr = cr#"a"#;
    text.starts_with(""); //1
    raw.ends_with(""); //2
    bytes.starts_with(b""); //3
    cstr.to_bytes(); //4
    owned.contains(""); //5
    let count = 4u32;
    count.count_ones(); //6
    let amount = 4;
    amount; //7
}`,
	})
	for _, c := range []struct{ file, mark, name, want string }{
		{"lib.rs", "//1", "text", "external std::primitive::str"},
		{"lib.rs", "//2", "raw", "external std::primitive::str"},
		{"lib.rs", "//3", "bytes", "unknown"},
		{"lib.rs", "//4", "cstr", "unknown"},
		{"lib.rs", "//5", "owned", "external std::string::String"},
		{"lib.rs", "//6", "count", "external std::primitive::u32"},
		{"lib.rs", "//7", "amount", "unknown"},
	} {
		if got := said(p.Type(at(t, p, c.file, c.mark, c.name))); got != c.want {
			t.Errorf("type of %s = %s, want %s", c.name, got, c.want)
		}
	}
}

func TestAmbientNullPreservesTypedForm(t *testing.T) {
	t.Parallel()
	const source = `
const missing = undefined
const explicitNull = null
const textUndefined = "undefined"
function local() {
  const undefined = "present"
  const holes = [, undefined]
  inspect(holes) //1
}
function fetch() {
  return missing //2
}
function fetchNull() {
  return explicitNull //3
}
function fetchText() {
  return textUndefined //4
}
`
	for _, name := range []string{"x.js", "x.ts", "x.tsx"} {
		p := project(t, nil, map[string]string{name: source})

		checkScalar := func(mark, ident, wantForm, wantValue string) {
			t.Helper()
			k, ok := p.Constant(at(t, p, name, mark, ident))
			if !ok {
				t.Fatalf("%s %s: expected constant, got !ok", name, ident)
			}
			if !k.Literal.Complete || k.Literal.Form != wantForm || k.Literal.Value != wantValue {
				t.Errorf("%s %s: got literal {Complete:%t Form:%q Value:%q}, want {Complete:true Form:%q Value:%q}",
					name, ident, k.Literal.Complete, k.Literal.Form, k.Literal.Value, wantForm, wantValue)
			}
		}

		checkScalar("//2", "missing", "null", "undefined")
		checkScalar("//3", "explicitNull", "null", "")
		checkScalar("//4", "textUndefined", "text", "undefined")

		holes, ok := p.Constant(at(t, p, name, "//1", "holes"))
		if !ok || len(holes.Items) != 2 {
			t.Fatalf("%s holes: ok=%t items=%d, want ok=true items=2", name, ok, len(holes.Items))
		}
		if got := holes.Items[0].Literal; !got.Complete || got.Form != "null" || got.Value != "undefined" {
			t.Errorf("%s holes[0]: got {Complete:%t Form:%q Value:%q}, want null/undefined", name, got.Complete, got.Form, got.Value)
		}
		if got := holes.Items[1].Literal; !got.Complete || got.Form != "text" || got.Value != "present" {
			t.Errorf("%s holes[1]: got {Complete:%t Form:%q Value:%q}, want text/present", name, got.Complete, got.Form, got.Value)
		}
	}
}

func TestPythonEqualZeroDictKeys(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		expr      string
		wantKeys  int
		wantLast  string
	}{
		"zero and negative zero":       {`{0: "old", -0: "new"}`, 1, "new"},
		"negative zero and zero":       {`{-0: "old", 0: "new"}`, 1, "new"},
		"float zero and negative zero": {`{0.0: "old", -0.0: "new"}`, 1, "new"},
		"distinct integer keys":        {`{0: "old", 1: "new"}`, 2, "new"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := project(t, nil, map[string]string{"t.py": "d = " + tc.expr + "\nd  #1\n"})
			c, ok := p.Constant(at(t, p, "t.py", "#1", "d"))
			if !ok {
				t.Fatalf("%s: expected constant dict, got !ok", tc.expr)
			}
			if len(c.Keys) != tc.wantKeys || len(c.Items) != tc.wantKeys {
				t.Fatalf("%s: got %d keys / %d items, want %d", tc.expr, len(c.Keys), len(c.Items), tc.wantKeys)
			}
			if got := c.Items[len(c.Items)-1].Literal.Value; got != tc.wantLast {
				t.Errorf("%s: last item = %q, want %q", tc.expr, got, tc.wantLast)
			}
		})
	}
}
