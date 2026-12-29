package lifecycle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func TestImportedRegistration(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"js", "ts", "tsx"} {
		t.Run(lang, func(t *testing.T) {
			surf := st.Surface(t, lang)
			parse := func(name, source string) *syntax.Tree {
				t.Helper()
				tree, err := syntax.Parse(name+"."+lang, surf, []byte(source))
				if err != nil {
					t.Fatal(err)
				}
				if losses := tree.Losses(); len(losses) != 0 {
					t.Fatalf("parse losses in %s: %v", source, losses)
				}
				return tree
			}
			body := "{}"
			if lang == "tsx" {
				body = "<div />"
			}
			target := parse("a.test", "import { run as start } from './bridge'\nstart('renders', () => "+body+")")
			check := func(bridge, want string) {
				t.Helper()
				set := frameworks.Builtin()
				s := New(resolve.New([]*syntax.Tree{target, parse("bridge", bridge)}, nil, set, nil), set, nil)
				tests, open, err := s.Discover(target)
				if err != nil {
					t.Fatal(err)
				}
				if got := under(tests); got != want || want != "" && len(open) != 0 {
					t.Errorf("%s yielded %q, open %v, want %q", bridge, got, open, want)
				}
			}
			for _, runner := range []string{"vitest", "@playwright/test"} {
				check("import {test} from '"+runner+"'; export const run = test.extend({})", "renders runs")
			}
			check("import {test} from 'vitest'; export const run = test.skipIf(true).each([0])", "renders never")
			if lang != "js" {
				check("import {test} from 'vitest'; export const run = test.extend({}); function helper(x: typeof run) {}", "renders runs")
			}
			check("export function run(name, fn) {}", "")
			for _, runner := range []string{"vitest", "vite-plus/test", "@jest/globals"} {
				names := " {test as run} from '" + runner + "'"
				check("export"+names, "renders runs")
				if lang != "js" {
					check("export type"+names, "")
				}
			}
		})
	}
}

func TestChoiceOfRegistration(t *testing.T) {
	for _, lang := range []string{"js", "ts", "tsx"} {
		t.Run(lang, func(t *testing.T) {
			surf := st.Surface(t, lang)
			set := frameworks.Builtin()
			for _, runner := range []string{"", "vitest", "vite-plus/test", "@jest/globals"} {
				start := ""
				if runner != "" {
					start = "import {it, describe} from '" + runner + "';"
				}
				for _, c := range []struct{ head, callee, want string }{
					{"", "true ? describe.only : describe", "never"},
					{"", "false ? describe.only : describe", "runs"},
					{"", "process.env.FOCUS ? describe.only : describe", "unknown"},
					{"", "flag ? describe : describe.only", "unknown"},
					{"", "flag ? describe.only : external", "unknown"},
					{"", "flag ? describe.only : describe[key]", "unknown"},
					{"", "flag ? describe[key] : describe.only", "unknown"},
					{"", "flag ? describe : external", "runs"},
					{"const local = { only() {} };", "flag ? local.only : describe", "runs"},
					{"const describe = { only() {} };", "flag ? describe.only : describe", "runs"},
				} {
					src := start + "it('first', () => {}); {" + c.head + "(" + c.callee + ")('second', () => {it('inner', () => {})});}"
					tree, err := syntax.Parse("suite.test."+lang, surf, []byte(src))
					if err != nil || len(tree.Losses()) != 0 {
						t.Fatalf("parse %s: %v", src, err)
					}
					tests, _, err := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil).Discover(tree)
					if err != nil || len(tests) < 1 || tests[0].Name != "first" || state(tests[0].Runs) != c.want {
						t.Errorf("%s: %s %v, first should be %s", src, under(tests), err, c.want)
					}
				}
			}
		})
	}
}

func TestImportedHookOrder(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"js", "ts", "tsx"} {
		for runner, want := range map[string]string{"@jest/globals": "flush close", "vitest": "close flush", "vite-plus/test": "close flush"} {
			src := "import {test, beforeEach, afterEach} from '" + runner + "';" + `
beforeEach(() => { open() })
beforeEach(() => { fill() })
afterEach(() => { flush() })
afterEach(() => { close() })
test("read", () => { read() })`
			tests := read(t, map[string]string{"a.test." + lang: src})
			if len(tests) != 1 || order(tests[0].Before) != "open fill" || order(tests[0].After) != want {
				t.Errorf("%s %s: got %v, want setup open fill and cleanup %s", runner, lang, summary(tests), want)
			}
		}
	}
}

func TestSuiteModifierWrites(t *testing.T) {
	set := frameworks.Builtin()
	for _, lang := range []string{"js", "ts", "tsx"} {
		surf := st.Surface(t, lang)
		for _, head := range []string{"", "import {describe,it} from 'vitest';", "import {describe,it} from '@jest/globals';"} {
			for _, tc := range []struct{ before, member, want string }{
				{"", "skip", "never"},
				{"const other = {skip: describe}; other.skip = describe;", "skip", "never"},
				{"describe.skip = describe;", "skip", "unknown"},
				{"const suite = describe; suite.skip = describe;", "skip", "unknown"},
				{"", "only", "runs"},
				{"describe.only = describe;", "only", "unknown"},
			} {
				src := head + tc.before + "describe." + tc.member + "('s',()=>{it('a',()=>{})})"
				tree, err := syntax.Parse("suite.test."+lang, surf, []byte(src))
				if err != nil || len(tree.Losses()) != 0 {
					t.Fatalf("parse %s: %v", src, err)
				}
				tests, _, err := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil).Discover(tree)
				if err != nil || len(tests) != 1 || state(tests[0].Runs) != tc.want {
					t.Errorf("%s %s: %s %v, want %s", lang, src, under(tests), err, tc.want)
				}
			}
		}
	}
}

func TestRunnerImportPath(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			check := func(module, local, want string) {
				t.Helper()
				files := map[string]string{
					"example.test." + ext: "import {test} from '" + module + "'; test('reads', () => {})",
				}
				if local != "" {
					files["tsconfig.json"] = `{"compilerOptions":{"paths":{"vite-plus/test":["./bridge"]}}}`
					files["bridge."+ext] = local
				}
				if got := under(read(t, files)); got != want {
					t.Errorf("%s via %q: got %q, want %q", module, local, got, want)
				}
			}
			check("vite-plus/test", "", "reads runs")
			check("vite-plus/test/helpers", "", "")
			check("vite-plus/test", "export function test(name, fn) {}", "")
			check("vite-plus/test", "export {test} from 'vitest'", "reads runs")
		})
	}
}

func TestHeldRegistration(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"js", "ts", "tsx"} {
		t.Run(lang, func(t *testing.T) {
			surf := st.Surface(t, lang)
			set := frameworks.Builtin()
			for _, tc := range []struct {
				body, want string
				open       int
			}{
				{"const run = test.each([0]);", "", 0},
				{"const run = test.skipIf(false).each([0]);", "", 0},
				{"const run = test.each([0]); run('a', n=>{}); run('b', n=>{})", "a runs, b runs", 0},
				{"const run = test.skipIf(true); run('a', ()=>{})", "a never", 0},
				{"const run = test.skipIf(false); run('a', ()=>{})", "a runs", 0},
				{"const run = test.skipIf(true).each([0]); run('a', n=>{})", "a never", 0},
				{"let run = test.each([0]); run = other(); run('a', n=>{})", "", 1},
				{"const run = test.each([0]); run('a', n=>{}); handOff(run); run('b', n=>{})", "a runs, b runs", 0},
				{"const run = test.extend({}); run.only('a', ()=>{})", "a runs", 0},
				{"const run = test.extend({}); handOff(run); run.only('a', ()=>{})", "", 1},
				{"const run = test.extend({}); const alias = run; alias.only = other; run.only('a', ()=>{})", "", 1},
				{"const run = test.extend({}); const alias = run; alias.only = other; run('a', ()=>{})", "a runs", 0},
				{"const run = test.each([0]); handOff(run); run('a', n=>{})", "a runs", 0},
			} {
				tree, err := syntax.Parse("a.test."+lang, surf, []byte("import {test} from 'vitest'; "+tc.body))
				if err != nil {
					t.Fatal(err)
				}
				scan := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
				tests, open, err := scan.Discover(tree)
				calls := 0
				for _, gap := range open {
					if gap.Settled() || gap.Missing.Reason == "" {
						t.Errorf("%s: registration uncertainty lost", tc.body)
					}
					if gap.Declaration.Kind() == syntax.Call {
						calls++
					}
				}
				if err != nil || under(tests) != tc.want || calls != tc.open || tc.open == 0 && len(open) != 0 {
					t.Errorf("%s: got %q, %d open, error %v", tc.body, under(tests), len(open), err)
				}
			}
		})
	}
}

func TestHeldLostFocusSiblingAndAnchorOffsets(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"js", "ts", "tsx"} {
		t.Run(lang, func(t *testing.T) {
			t.Parallel()
			surf := st.Surface(t, lang)
			set := frameworks.Builtin()
			for _, tc := range []struct {
				name       string
				body       string
				want       string
				wantAnchor string
				expectOpen bool
			}{
				{
					name: "intact_only_excludes_sibling",
					body: "test('first', ()=>{}); const run = test.extend({}); run.only('a', ()=>{})",
					want: "first never, a runs",
				},
				{
					name:       "handoff_only_leaves_sibling_uncertain",
					body:       "test('first', ()=>{}); const run = test.extend({}); handOff(run); run.only('a', ()=>{})",
					want:       "first unknown",
					wantAnchor: "run.only('a', ()=>{})",
				},
				{
					name:       "alias_write_only_leaves_sibling_uncertain",
					body:       "test('first', ()=>{}); const run = test.extend({}); const alias = run; alias.only = other; run.only('a', ()=>{})",
					want:       "first unknown",
					wantAnchor: "run.only('a', ()=>{})",
				},
				{
					name:       "duplicate_text_anchors_final_call_offset",
					body:       "test('first', ()=>{}); const note = \"run.only('a', ()=>{})\"; const run = test.extend({}); handOff(run); run.only('a', ()=>{})",
					want:       "first unknown",
					wantAnchor: "run.only('a', ()=>{})",
				},
				{
					name: "handoff_plain_call_leaves_sibling_running",
					body: "test('first', ()=>{}); const run = test.extend({}); handOff(run); run('a', ()=>{})",
					want: "first runs, a runs",
				},
				{
					name:       "unrelated_local_only_leaves_sibling_running",
					body:       "test('first', ()=>{}); const local = makeObj(); local.only('a', ()=>{})",
					want:       "first runs",
					wantAnchor: "local.only('a', ()=>{})",
				},
				{
					name:       "conditional_handoff_only_arm_leaves_sibling_uncertain",
					body:       "test('first', ()=>{}); const run = test.extend({}); handOff(run); (cond ? run.only : run)('a', ()=>{})",
					want:       "first unknown",
					expectOpen: true,
				},
				{
					name: "conditional_unreachable_handoff_only_arm_leaves_sibling_running",
					body: "test('first', ()=>{}); const run = test.extend({}); handOff(run); (false ? run.only : run)('a', ()=>{})",
					want: "first runs, a runs",
				},
				{
					name:       "unreachable_handoff_only_leaves_sibling_running",
					body:       "test('first', ()=>{}); const run = test.extend({}); handOff(run); if (false) { run.only('a', ()=>{}) }",
					want:       "first runs",
					wantAnchor: "run.only('a', ()=>{})",
				},
			} {
				src := "import {test} from 'vitest'; " + tc.body
				tree, err := syntax.Parse("a.test."+lang, surf, []byte(src))
				if err != nil {
					t.Fatal(err)
				}
				scan := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
				tests, open, err := scan.Discover(tree)
				if err != nil {
					t.Fatalf("%s: %v", tc.name, err)
				}
				if got := under(tests); got != tc.want {
					t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
				}
				if tc.wantAnchor == "" {
					if tc.expectOpen {
						if len(open) == 0 {
							t.Errorf("%s: expected open registration gap", tc.name)
						}
					} else if len(open) != 0 {
						t.Errorf("%s: unexpected open gaps: %d", tc.name, len(open))
					}
					continue
				}
				wantStart := strings.LastIndex(src, tc.wantAnchor)
				wantEnd := wantStart + len(tc.wantAnchor)
				matched := 0
				for _, gap := range open {
					if gap.Declaration.Kind() != syntax.Call {
						continue
					}
					span := gap.Declaration.Span()
					if span.Start == wantStart && span.End == wantEnd {
						matched++
					} else {
						t.Errorf("%s: call gap span = [%d:%d] (%q), want [%d:%d]",
							tc.name, span.Start, span.End, tree.Source(span), wantStart, wantEnd)
					}
				}
				if matched != 1 {
					t.Errorf("%s: matched %d call gaps at [%d:%d], want 1", tc.name, matched, wantStart, wantEnd)
				}
			}
		})
	}
}

func TestDoneCallbackCompletionParameter(t *testing.T) {
	t.Parallel()
	const wantReason = "a callback may control test completion"
	hasGap := func(gaps []Gap, reason string) bool {
		for _, g := range gaps {
			if g.Reason == reason {
				return true
			}
		}
		return false
	}
	for _, mod := range []string{"mocha", "@jest/globals", "bun:test"} {
		for _, tc := range []struct {
			name string
			src  string
			want bool
		}{
			{"done-assert", "import {it} from '" + mod + "'; import assert from 'node:assert'; it('t', (done) => { assert.strictEqual(1, 1) })", true},
			{"done-empty", "import {it} from '" + mod + "'; it('t', (done) => {})", true},
			{"no-param-assert", "import {it} from '" + mod + "'; import assert from 'node:assert'; it('t', () => { assert.strictEqual(1, 1) })", false},
			{"no-param-empty", "import {it} from '" + mod + "'; it('t', () => {})", false},
		} {
			t.Run(mod+"/"+tc.name, func(t *testing.T) {
				tests := read(t, map[string]string{"a.test.js": tc.src})
				if len(tests) != 1 {
					t.Fatalf("got %d tests, want 1", len(tests))
				}
				if got := hasGap(tests[0].Gaps, wantReason); got != tc.want {
					t.Errorf("hasGap(%q)=%v, want %v (gaps: %v)", wantReason, got, tc.want, tests[0].Gaps)
				}
				if !tc.want && len(tests[0].Gaps) != 0 {
					t.Errorf("unexpected gaps: %v", tests[0].Gaps)
				}
			})
		}
	}
	t.Run("vitest-context", func(t *testing.T) {
		tests := read(t, map[string]string{"a.test.js": "import {it} from 'vitest'; import assert from 'node:assert'; it('t', (ctx) => { assert.strictEqual(1, 1) })"})
		if len(tests) != 1 || len(tests[0].Gaps) != 0 {
			t.Errorf("vitest context test: got %d tests, gaps %v", len(tests), tests[0].Gaps)
		}
	})
	for _, tc := range []struct {
		name string
		src  string
		want bool
	}{
		{"top-level-done", "import test from 'node:test'; test('t', (t, done) => {})", true},
		{"top-level-context", "import test from 'node:test'; test('t', (t) => {})", false},
	} {
		t.Run("node-test/"+tc.name, func(t *testing.T) {
			tests := read(t, map[string]string{"a.test.js": tc.src})
			if len(tests) != 1 {
				t.Fatalf("got %d tests (%s), want 1", len(tests), under(tests))
			}
			got := tests[0]
			if hasGap(got.Gaps, wantReason) != tc.want {
				t.Errorf("hasGap(%q)=%v, want %v (gaps: %v)", wantReason, hasGap(got.Gaps, wantReason), tc.want, got.Gaps)
			}
			if hasGap(got.Gaps, unsupplied) {
				t.Errorf("unexpected unsupplied gap: %v", got.Gaps)
			}
			if !tc.want && len(got.Gaps) != 0 {
				t.Errorf("unexpected gaps: %v", got.Gaps)
			}
		})
	}
	for _, mod := range []string{"@jest/globals", "bun:test"} {
		for _, tc := range []struct {
			name string
			src  string
			want bool
		}{
			{"each-two-params", "import {test} from '" + mod + "'; test.each([[1, 2]])('adds', (a, b) => {})", false},
			{"each-two-params-done", "import {test} from '" + mod + "'; test.each([[1, 2]])('adds', (a, b, done) => {})", true},
			{"each-one-param", "import {test} from '" + mod + "'; test.each([1])('one', (a) => {})", false},
			// Bun's docs do not specify fn.length; excluding default parameters there is our choice.
			{"each-one-row-default-second", "import {test} from '" + mod + "'; test.each([1])('def', (a, b = 2) => {})", false},
			{"each-one-row-done", "import {test} from '" + mod + "'; test.each([1])('done', (a, done) => {})", true},
			{"rest-params", "import {test} from '" + mod + "'; test('rest', (...args) => {})", false},
			{"default-before-done", "import {test} from '" + mod + "'; test('def', (a = 1, done) => {})", false},
			{"describe-each-no-param", "import {describe, test} from '" + mod + "'; describe.each([1])('s', (x) => { test('t', () => {}) })", false},
		} {
			t.Run(mod+"/"+tc.name, func(t *testing.T) {
				tests := read(t, map[string]string{"a.test.js": tc.src})
				if len(tests) != 1 {
					t.Fatalf("got %d tests (%s), want 1", len(tests), under(tests))
				}
				if got := hasGap(tests[0].Gaps, wantReason); got != tc.want {
					t.Errorf("hasGap(%q)=%v, want %v (gaps: %v)", wantReason, got, tc.want, tests[0].Gaps)
				}
				if !tc.want && tc.name != "default-before-done" && len(tests[0].Gaps) != 0 {
					t.Errorf("unexpected gaps: %v", tests[0].Gaps)
				}
			})
		}
	}
	for _, tc := range []struct {
		name string
		src  string
		want bool
	}{
		{"ts-this-only", "import {it} from 'mocha'; type Context = {}; it('t', function(this: Context) {})", false},
		{"ts-this-with-done", "import {it} from 'mocha'; type Context = {}; it('t', function(this: Context, done: () => void) {})", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tests := read(t, map[string]string{"a.test.ts": tc.src})
			if len(tests) != 1 {
				t.Fatalf("got %d tests (%s), want 1", len(tests), under(tests))
			}
			if got := hasGap(tests[0].Gaps, wantReason); got != tc.want {
				t.Errorf("hasGap(%q)=%v, want %v (gaps: %v)", wantReason, got, tc.want, tests[0].Gaps)
			}
			if !tc.want && len(tests[0].Gaps) != 0 {
				t.Errorf("unexpected gaps: %v", tests[0].Gaps)
			}
		})
	}
}

func TestCompletionParameterDisagreementKeepsGap(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, sub := range []string{"checks", "lifecycle"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	lifeDir := filepath.Join(dir, "lifecycle")
	tableA := `framework: alpha
surfaces: [js]
bind: [{import: shared}]
names:
  test: {registers: test, by: call, title: {argument: 0}, body: {argument: 1}, result: settles, completion_parameter: 0}
`
	tableB := `framework: beta
surfaces: [js]
bind: [{import: shared}]
names:
  test: {registers: test, by: call, title: {argument: 0}, body: {argument: 1}, result: settles, completion_parameter: 1}
`
	if err := os.WriteFile(filepath.Join(lifeDir, "alpha.yaml"), []byte(tableA), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lifeDir, "beta.yaml"), []byte(tableB), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := frameworks.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	const wantReason = "a callback may control test completion"
	hasGap := func(gaps []Gap, reason string) bool {
		for _, g := range gaps {
			if g.Reason == reason {
				return true
			}
		}
		return false
	}
	for name, tc := range map[string]struct {
		src  string
		want bool
	}{
		"with parameter keeps completion gap": {
			src:  "import {test} from 'shared'; test('t', (done) => {});\n",
			want: true,
		},
		"without parameter stays clean": {
			src:  "import {test} from 'shared'; test('t', () => {});\n",
			want: false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			scan, trees := scanOf(t, set, map[string]string{"a.test.js": tc.src})
			tests, open, err := scan.Discover(trees[0])
			if err != nil {
				t.Fatalf("Discover error: %v", err)
			}
			if len(tests) != 1 || len(open) != 0 {
				t.Fatalf("got %d tests (open %v), want 1", len(tests), open)
			}
			if tc.want {
				if !hasGap(tests[0].Gaps, wantReason) {
					t.Errorf("hasGap(%q)=false, want true (gaps: %v)", wantReason, tests[0].Gaps)
				}
			} else if len(tests[0].Gaps) != 0 {
				t.Errorf("got unexpected gaps %v, want none", tests[0].Gaps)
			}
		})
	}
}

func TestConflictingCompletionPositionsMustFitParameterCount(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	lifeDir := filepath.Join(dir, "lifecycle")
	if err := os.MkdirAll(lifeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "checks"), 0o755); err != nil {
		t.Fatal(err)
	}
	const tableA = `framework: alpha
surfaces: [js]
bind:
- {import: shared}
names:
  test: {registers: test, by: call, title: {argument: 0}, body: {argument: 1}, result: settles, completion_parameter: 1}
`
	const tableB = `framework: beta
surfaces: [js]
bind:
- {import: shared}
names:
  test: {registers: test, by: call, title: {argument: 0}, body: {argument: 1}, result: settles, completion_parameter: 2}
`
	if err := os.WriteFile(filepath.Join(lifeDir, "alpha.yaml"), []byte(tableA), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lifeDir, "beta.yaml"), []byte(tableB), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := frameworks.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		src     string
		wantGap bool
	}{
		"one parameter fits neither 1 nor 2": {
			src:     "import {test} from 'shared'; test('t', (a) => {});\n",
			wantGap: false,
		},
		"two parameters fits position 1": {
			src:     "import {test} from 'shared'; test('t', (a, b) => {});\n",
			wantGap: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			scan, trees := scanOf(t, set, map[string]string{"a.test.js": tc.src})
			tests, open, err := scan.Discover(trees[0])
			if err != nil {
				t.Fatalf("Discover error: %v", err)
			}
			if len(tests) != 1 || len(open) != 0 {
				t.Fatalf("got %d tests (open %v), want 1", len(tests), open)
			}
			const completionReason = "a callback may control test completion"
			gotCompletion := false
			for _, g := range tests[0].Gaps {
				if g.Reason == completionReason {
					gotCompletion = true
				}
			}
			if gotCompletion != tc.wantGap {
				t.Errorf("completion gap=%v, want %v (gaps=%v)", gotCompletion, tc.wantGap, tests[0].Gaps)
			}
		})
	}
}
