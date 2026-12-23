package lifecycle

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
)

// TestAnonymousClassMemberSignatureDoesNotPanic verifies that an anonymous
// bodyless function member inside a class/interface (such as a TypeScript call
// or construct signature) does not nil-deref during walkClass, while a paired
// anonymous member with a body (such as a static initializer block) is still
// walked.
func TestAnonymousClassMemberSignatureDoesNotPanic(t *testing.T) {
	t.Parallel()
	const importVitest = "import { test } from 'vitest'\n\n"
	for name, c := range map[string]struct {
		source string
		want   string
	}{
		"call and construct signatures without body": {
			importVitest +
				"export interface Formatter {\n" +
				"  (input: string): string\n" +
				"  new (input: string): Formatter\n" +
				"}\n" +
				"test('after signatures', () => {})\n",
			"after signatures runs",
		},
		"paired control with static initializer body": {
			importVitest +
				"export class SuiteBox {\n" +
				"  static {\n" +
				"    test('inside static block', () => {})\n" +
				"  }\n" +
				"}\n",
			"inside static block runs",
		},
	} {
		tests, _, err := discoverIn(t, frameworks.Builtin(), "a.test.ts", map[string]string{"a.test.ts": c.source})
		if err != nil {
			t.Fatalf("%s: unexpected discover error: %v", name, err)
		}
		if got := under(tests); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}
