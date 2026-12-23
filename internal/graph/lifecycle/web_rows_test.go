package lifecycle

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// TestWebRows reads source by the rows that come with thinmint. pw, v, b, n, j
// and tape stand for the modules of the runners.
func TestWebRows(t *testing.T) {
	t.Parallel()
	const (
		extended = `const test = pw.test.extend({}); `
		body     = `, () => {})`
	)
	for source, want := range map[string]string{
		extended + `test("a"` + body:                                                "a runs",
		extended + `test.skip("a"` + body:                                           "a never",
		extended + `test.describe("s", () => { test("a"` + body + ` })`:             "s/a runs",
		extended + `test.describe.skip("s", () => { test("a"` + body + ` })`:        "s/a never",
		extended + `test.describe.serial.only("s", () => { test("a"` + body + ` })`: "s/a runs",
		extended + `test("a", () => { test.skip(x, "why") })`:                       "a runs",
		`pw.test.describe.only("s", () => { pw.test("a", {tag: "x"}` + body + ` })`: "s/a runs",
		`const test = v.test.extend({}).extend({}); test("a"` + body:                "a runs",
		`v.test("a", async () => {})`:                                               "a runs", // the body starts with the call
		`v.test("a")`:                                                               "a never",
		`v.test("a", {skip: true}` + body:                                           "a never",
		`v.test("a", {skip: "why"}` + body:                                          "a never",
		`v.test("a", {skip: false}` + body:                                          "a runs",
		`v.test("a", {skip: x}` + body:                                              "a unknown",
		`v.test("a", {skip: null}` + body:                                           "a runs",
		`v.test("a", {skip: 0}` + body:                                              "a runs",
		`n.test("a", {skip: false}` + body:                                          "a runs",
		`n.test("a", {skip: 0}` + body:                                              "a never",
		`v.test("a", {timeout: 5}` + body:                                           "a runs",
		`v.test.skipIf(x)("a"` + body:                                               "a when",
		`v.test.each([[1, 2], [3, 4]])("a", (x, y) => {})`:                          "a runs",
		`v.it.todo("a")`:                                                            "a never",
		`v.describe("s", () => { v.beforeEach(() => {}); v.it("a"` + body + ` })`:   "s/a runs",
		`const test = b.test.extend({}); test.if(x)("a"` + body:                     "a when",
		`test.each([1])("a", (x) => {})`:                                            "a runs",
		`describe("s", () => { it("a"` + body + `; it.only("b"` + body + ` })`:      "s/a never, s/b runs",
		`xit("a"` + body:                                                            "a never",
		`n.test("a", {skip: "why"}` + body:                                          "a never",
		`n.describe("s", () => { n.it("a"` + body + ` })`:                           "s/a runs",
		`tape.test("a", (t) => { t.end() })`:                                        "a runs",
		`tape.skip("a", (t) => { t.end() })`:                                        "a never",
	} {
		tree, err := syntax.Parse("a.test.ts", st.Surface(t, "ts"), []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		d := &double{
			imports: map[string]string{"pw": "@playwright/test", "v": "vitest", "b": "bun:test", "n": "node:test", "tape": "tape"},
			ambient: []string{"test", "it", "describe", "xit"},
			trees:   map[string]*syntax.Tree{"a.test.ts": tree},
		}
		tests, _ := discover(d, frameworks.Builtin(), nil, tree)
		var got []string
		for _, one := range tests {
			got = append(got, summary([]*Test{one}))
		}
		slices.Sort(got)
		if s := strings.Join(got, ", "); s != want {
			t.Errorf("%s:\ngot  %s\nwant %s", source, s, want)
		}
	}
}

// Markup in a test names elements and fragments, which call nothing.
func TestATestWithMarkup(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"elements":   "const Page = () => <div><h1>{x}</h1></div>; render(<Page a={x}><Page /></Page>)",
		"a fragment": "render(<><Page /></>)",
		"none":       "render(Page)",
	} {
		tree, err := syntax.Parse("a.test.tsx", st.Surface(t, "tsx"), []byte("v.it('a', () => { "+body+" })\n"))
		if err != nil {
			t.Fatal(err)
		}
		d := &double{imports: map[string]string{"v": "vitest"}, trees: map[string]*syntax.Tree{"a.test.tsx": tree}}
		tests, _ := discover(d, frameworks.Builtin(), nil, tree)
		if got := summary(tests); got != "a runs" {
			t.Errorf("%s: got %q", name, got)
		}
	}
}
