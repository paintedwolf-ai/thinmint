package conformance_test

import "testing"

func TestFailureOnCheckFunction(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			name, body            string
			fails, caught, guards bool
		}{
			{"explicit", "expect.fail()", true, false, false},
			{"message", "expect.fail('unexpected')", true, false, false},
			{"caught", "try { expect.fail() } catch (err) {}", false, true, false},
			{"guard", "if (compute(2) !== 2) expect.fail('unexpected')", true, false, true},
			{"shadow", "const expect = {fail() {return 0}}; expect.fail()", false, false, false},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				g := lowered(t, map[string]string{
					"prod." + ext: "export function compute(n) { return n + 1 }",
					"test.test." + ext: `import { test, expect } from 'vitest'
import { compute } from './prod'
test('guard', () => { ` + tc.body + ` })`,
				})
				var failed, caught, passed bool
				for _, p := range g.Paths {
					passed = passed || g.IsPathSuccessful(p)
					for _, e := range p.Exits {
						if e.Kind == "throw" || e.Kind == "fail" {
							failed = failed || !e.Caught
							caught = caught || e.Caught
						}
					}
				}
				if tc.guards {
					// Lowering turns a guarded failure into a check on the
					// continuing path. Its conditional exit stays on the test.
					if len(g.Checks) != 1 || !g.Checks[0].Fatal || g.Checks[0].Kind != "identity" || !passed ||
						len(g.Exits) != 1 || g.Exits[0].Kind != "fail" || g.Exits[0].Unconditional {
						t.Error("expected a fatal identity check on the guarded result")
					}
				} else if failed != tc.fails || caught != tc.caught || passed == tc.fails || len(g.Checks) != 0 {
					t.Errorf("failed=%t caught=%t passed=%t checks=%d", failed, caught, passed, len(g.Checks))
				}
			})
		}
	}
}

func TestCompletionRequiresRunnerIdentity(t *testing.T) {
	plan := *pairPlan(t)
	for _, tc := range []struct{ rule, body string }{
		{"check_reachable", "if (compute(1) !== 2) done(new Error('x')); else done()"},
		{"check_reachable", "if (compute(1) !== 2) done(); else done()"},
		{"T624", "try { expect(compute(1)).toBe(2); done() } catch (e) { done() }"},
		{"T624", "try { expect(compute(1)).toBe(2); done() } catch (e) { done(e) }"},
	} {
		files := map[string]string{
			"prod.js":   "export function compute(x) { return x + 1 }",
			"a.test.js": "import { compute } from './prod'; test('a', (done) => { " + tc.body + " });",
		}
		got, detail, _ := answer(plan, pair{Surface: "js", Rule: tc.rule}, &pairCase{Expect: "unknown", files: files})
		if got != "unknown" {
			t.Errorf("%s: got %s %s", tc.body, got, detail)
		}
	}
}

func TestGuardedCompletion(t *testing.T) {
	plan := *pairPlan(t)
	// completion_parameter marks callback-completed tests incomplete until
	// finish()/done() calls themselves are modeled.
	for _, tc := range []struct{ mismatch, want string }{
		{"throw new Error('x')", "unknown"},
		{"finish()", "unknown"},
	} {
		files := map[string]string{
			"prod.js": "export function compute(x) { return x + 1 }",
			"a.test.js": `import { test } from '@jest/globals'
import { compute } from './prod'
test('guard', (finish) => {
  if (compute(2) !== 2) { ` + tc.mismatch + ` } else { finish() }
})`,
		}
		got, detail, _ := answer(plan, pair{Surface: "js", Rule: "check_reachable"}, &pairCase{Expect: tc.want, files: files})
		if got != tc.want {
			t.Errorf("%s: got %s %s, want %s", tc.mismatch, got, detail, tc.want)
		}
	}
}

func TestNodeAssertStrictAndLegacyFailCatchRoute(t *testing.T) {
	t.Parallel()
	for _, mod := range []string{"node:assert", "node:assert/strict"} {
		for _, tc := range []struct {
			name, body             string
			fails, caught, hasPost bool
		}{
			{
				name:   "uncaught-one-arg",
				body:   `assert.fail('boom'); assert.ok(true)`,
				fails:  true,
				caught: false,
			},
			{
				name:   "uncaught-four-arg",
				body:   `assert.fail(1, 2, 'boom', '!='); assert.ok(true)`,
				fails:  true,
				caught: false,
			},
			{
				name:    "caught-one-arg",
				body:    `try { assert.fail('boom') } catch (err) { assert.ok(true) }`,
				fails:   false,
				caught:  true,
				hasPost: true,
			},
			{
				name:    "caught-three-arg",
				body:    `try { assert.fail(1, 2, 'boom') } catch (err) { assert.ok(true) }`,
				fails:   false,
				caught:  true,
				hasPost: true,
			},
			{
				name:    "caught-four-arg",
				body:    `try { assert.fail(1, 2, 'boom', '!=') } catch (err) { assert.ok(true) }`,
				fails:   false,
				caught:  true,
				hasPost: true,
			},
			{
				name:    "caught-five-arg",
				body:    `try { assert.fail(1, 2, 'boom', '===', helper) } catch (err) { assert.ok(true) }`,
				fails:   false,
				caught:  true,
				hasPost: true,
			},
		} {
			t.Run(mod+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				g := lowered(t, map[string]string{
					"test.test.ts": `import { test } from 'vitest'
import assert from '` + mod + `'
function helper() {}
test('fail route', () => { ` + tc.body + ` })`,
				})
				var failed, caught, passed bool
				var reachableChecks int
				for _, p := range g.Paths {
					passed = passed || g.IsPathSuccessful(p)
					reachableChecks += len(p.Checks)
					for _, e := range p.Exits {
						if e.Kind == "throw" || e.Kind == "fail" {
							failed = failed || !e.Caught
							caught = caught || e.Caught
						}
					}
				}
				wantChecks := 0
				if tc.hasPost {
					wantChecks = 1
				}
				if failed != tc.fails || caught != tc.caught || passed == tc.fails || reachableChecks != wantChecks {
					t.Errorf("%s %s: failed=%t caught=%t passed=%t reachableChecks=%d (want failed=%t caught=%t passed=%t reachableChecks=%d)",
						mod, tc.name, failed, caught, passed, reachableChecks, tc.fails, tc.caught, !tc.fails, wantChecks)
				}
			})
		}
	}
}
