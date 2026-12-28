package resolve

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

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
		checkScalar("//3", "explicitNull", "null", "null")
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

func TestTSXGenericArrowKnownBody(t *testing.T) {
	t.Parallel()

	t.Run("closed generic arrow resolves to sole complete lambda", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"a.tsx": "const same = <T,>(x: T) => x\nsame(3) //1\n",
		})
		node := at(t, p, "a.tsx", "//1", "same")
		if losses := p.fileOf(node).tree.Losses(); len(losses) != 0 {
			t.Fatalf("unexpected parse losses: %d", len(losses))
		}
		fns, complete, _ := p.Functions(node)
		if !complete || len(fns) != 1 {
			t.Fatalf("Functions(same) = (%d fns, complete=%t), want (1, complete=true)", len(fns), complete)
		}
		if fns[0].Kind() != syntax.Lambda || fns[0].Line() != 1 {
			t.Errorf("resolved body = (%s at line %d), want (lambda at line 1)", fns[0].Kind(), fns[0].Line())
		}
	})

	t.Run("open parameter remains incomplete", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"a.tsx": "function apply(fn: <T,>(x: T) => T) {\n  fn(3) //1\n}\n",
		})
		node := at(t, p, "a.tsx", "//1", "fn")
		if losses := p.fileOf(node).tree.Losses(); len(losses) != 0 {
			t.Fatalf("unexpected parse losses: %d", len(losses))
		}
		fns, complete, _ := p.Functions(node)
		if complete || len(fns) != 0 {
			t.Fatalf("Functions(fn) = (%d fns, complete=%t), want (0, complete=false)", len(fns), complete)
		}
	})
}
