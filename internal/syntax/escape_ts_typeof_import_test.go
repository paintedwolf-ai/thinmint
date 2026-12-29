package syntax

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

func TestTypeScriptTypeofImportTypeArgs(t *testing.T) {
	t.Parallel()
	forms := []struct {
		name string
		src  string
		ref  string
	}{
		{"double_quote", `const a = importOriginal<typeof import("./api")>();`, `const a = importOriginal<Api>();`},
		{"single_quote", `const a = importOriginal<typeof import('./api')>();`, `const a = importOriginal<Api>();`},
		{"default_member", `const a = importOriginal<typeof import("./api").default>();`, `const a = importOriginal<Api>();`},
		{"nested_partial", `const a = importOriginal<Partial<typeof import("./api")>>();`, `const a = importOriginal<Partial<Api>>();`},
		{"two_type_args", `const a = f<typeof import("./api"), string>("x");`, `const a = f<Api, string>("x");`},
	}

	for _, langName := range []string{"ts", "tsx"} {
		surf, ok := language.ForPath("x." + langName)
		if !ok {
			t.Fatalf("missing surface for %s", langName)
		}
		for _, tc := range forms {
			t.Run(langName+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				got, err := Parse("x."+langName, surf, []byte(tc.src))
				if err != nil {
					t.Fatalf("Parse error: %v", err)
				}
				if got.HasLoss() {
					t.Fatalf("unexpected parse loss on %q: %v", tc.src, got.Losses())
				}
				want, err := Parse("x."+langName, surf, []byte(tc.ref))
				if err != nil {
					t.Fatalf("Parse ref error: %v", err)
				}
				if want.HasLoss() {
					t.Fatalf("unexpected ref loss on %q: %v", tc.ref, want.Losses())
				}
				if !sameShape(got.Root(), want.Root()) {
					t.Fatalf("tree shape mismatch for %q vs %q", tc.src, tc.ref)
				}
			})
		}

		// Regex, nested template, and (in TSX) JSX text before the construct.
		t.Run(langName+"/after_regex", func(t *testing.T) {
			t.Parallel()
			src := `const r = /"/; const a = importOriginal<typeof import("./api")>();`
			got, err := Parse("x."+langName, surf, []byte(src))
			if err != nil || got.HasLoss() {
				t.Fatalf("after regex: err=%v losses=%v", err, got.Losses())
			}
		})
		t.Run(langName+"/after_nested_template", func(t *testing.T) {
			t.Parallel()
			src := "const s = `a ${`b`} c`; const a = importOriginal<typeof import(\"./api\")>();"
			got, err := Parse("x."+langName, surf, []byte(src))
			if err != nil || got.HasLoss() {
				t.Fatalf("after nested template: err=%v losses=%v", err, got.Losses())
			}
		})
		if langName == "tsx" {
			t.Run("tsx/after_jsx_apostrophe", func(t *testing.T) {
				t.Parallel()
				src := `const el = <p>don't</p>; const a = importOriginal<typeof import("./api")>();`
				got, err := Parse("x.tsx", surf, []byte(src))
				if err != nil || got.HasLoss() {
					t.Fatalf("after JSX apostrophe: err=%v losses=%v", err, got.Losses())
				}
			})
		}

		// Same construct inside a string literal and comment alongside a real one:
		// string value must stay verbatim.
		t.Run(langName+"/string_and_comment_preserved", func(t *testing.T) {
			t.Parallel()
			litVal := `importOriginal<typeof import("./fake")>()`
			src := "// " + litVal + "\nconst s = `" + litVal + "`;\nconst a = importOriginal<typeof import(\"./api\")>();\n"
			got, err := Parse("x."+langName, surf, []byte(src))
			if err != nil || got.HasLoss() {
				t.Fatalf("string+comment: err=%v losses=%v", err, got.Losses())
			}
			found := false
			var walk func(Node)
			walk = func(n Node) {
				if n.Kind() == Literal && strings.Contains(n.Literal().Value, litVal) {
					found = true
				}
				for _, ch := range n.Children() {
					walk(ch)
				}
			}
			walk(got.Root())
			if !found {
				t.Fatalf("string literal value was not preserved verbatim")
			}
		})

		// Unrelated syntax error in the same file stays unread.
		t.Run(langName+"/unrelated_error_kept", func(t *testing.T) {
			t.Parallel()
			src := `const a = importOriginal<typeof import("./api")>(); const bad = (1 + ;`
			got, err := Parse("x."+langName, surf, []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if !got.HasLoss() {
				t.Fatalf("unrelated syntax error must remain unread")
			}
		})
	}

	// JS must stay unread.
	jsSurf, _ := language.ForPath("x.js")
	jsTree, err := Parse("x.js", jsSurf, []byte(`const a = importOriginal<typeof import("./api")>();`))
	if err != nil {
		t.Fatal(err)
	}
	if !jsTree.HasLoss() {
		t.Fatalf("JS must keep typeof import type arg as parse loss")
	}

	// Near controls in TS: comparison stays a comparison, broken syntax stays unread.
	tsSurf, _ := language.ForPath("x.ts")
	cmpTree, err := Parse("x.ts", tsSurf, []byte(`const a = x < typeof y;`))
	if err != nil || cmpTree.HasLoss() {
		t.Fatalf("comparison x < typeof y failed: err=%v losses=%v", err, cmpTree.Losses())
	}
	brokenTree, err := Parse("x.ts", tsSurf, []byte(`const a = f<typeof import(>("x");`))
	if err != nil {
		t.Fatal(err)
	}
	if !brokenTree.HasLoss() {
		t.Fatalf("broken <typeof import(> must remain unread")
	}
}

// sameShape compares node kinds, forms, and child counts recursively,
// ignoring spans and the internal contents of type argument lists.
func sameShape(a, b Node) bool {
	if a.Kind() != b.Kind() || a.Attr(AttrForm) != b.Attr(AttrForm) {
		return false
	}
	if a.Kind() == Call {
		if !sameShape(a.One(PartCallee), b.One(PartCallee)) {
			return false
		}
		aa, ba := a.All(PartArguments), b.All(PartArguments)
		if len(aa) != len(ba) {
			return false
		}
		for i := range aa {
			if !sameShape(aa[i], ba[i]) {
				return false
			}
		}
		return len(a.All(PartTypeArguments)) == len(b.All(PartTypeArguments))
	}
	ac, bc := a.Children(), b.Children()
	if len(ac) != len(bc) {
		return false
	}
	for i := range ac {
		if !sameShape(ac[i], bc[i]) {
			return false
		}
	}
	return true
}
