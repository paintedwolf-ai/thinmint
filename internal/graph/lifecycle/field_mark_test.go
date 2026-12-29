package lifecycle_test

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func discoverPythonVerdicts(t *testing.T, src string) map[string]lifecycle.Verdict {
	t.Helper()
	surf, ok := language.ForPath("test_marks.py")
	if !ok {
		t.Fatal("python surface not found")
	}
	tree, err := syntax.Parse("test_marks.py", surf, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	fw := frameworks.Builtin()
	prog := resolve.New([]*syntax.Tree{tree}, nil, fw, nil)
	tests, _, err := lifecycle.New(prog, fw, nil).Discover(tree)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]lifecycle.Verdict, len(tests))
	for _, tc := range tests {
		out[tc.Name] = tc.Runs
	}
	return out
}

func TestPythonFieldMarkReplacementAppendAndScope(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
		want map[string][2]bool // test name -> [Runs, Never]
	}{
		{
			name: "skip replaced by skipif false runs",
			src: `import pytest
pytestmark = [pytest.mark.skip(reason='x')]
pytestmark = [pytest.mark.skipif(False, reason='y')]
def test_a():
    assert True
`,
			want: map[string][2]bool{"test_a": {true, false}},
		},
		{
			name: "skip replaced by empty list runs",
			src: `import pytest
pytestmark = [pytest.mark.skip(reason='x')]
pytestmark = []
def test_a():
    assert True
`,
			want: map[string][2]bool{"test_a": {true, false}},
		},
		{
			name: "skip then append skipif false stays skipped",
			src: `import pytest
pytestmark = [pytest.mark.skip(reason='x')]
pytestmark += [pytest.mark.skipif(False, reason='y')]
def test_a():
    assert True
`,
			want: map[string][2]bool{"test_a": {false, true}},
		},
		{
			name: "conditional replacement after skip is uncertain",
			src: `import os
import pytest
pytestmark = [pytest.mark.skip(reason='x')]
if os.environ.get('RUN'):
    pytestmark = [pytest.mark.skipif(False, reason='y')]
def test_a():
    assert True
`,
			want: map[string][2]bool{"test_a": {false, false}},
		},
		{
			name: "conditional append after skip cannot remove guaranteed skip",
			src: `import os
import pytest
pytestmark = [pytest.mark.skip(reason='x')]
if os.environ.get('RUN'):
    pytestmark += [pytest.mark.skipif(False, reason='y')]
def test_a():
    assert True
`,
			want: map[string][2]bool{"test_a": {false, true}},
		},
		{
			name: "later unconditional replacement resolves prior conditional uncertainty",
			src: `import os
import pytest
if os.environ.get('SKIP'):
    pytestmark = [pytest.mark.skip(reason='x')]
pytestmark = [pytest.mark.skipif(False, reason='y')]
def test_a():
    assert True
`,
			want: map[string][2]bool{"test_a": {true, false}},
		},
		{
			name: "unreachable branch assignment is skipped",
			src: `import pytest
if False:
    pytestmark = [pytest.mark.skip(reason='x')]
def test_a():
    assert True
`,
			want: map[string][2]bool{"test_a": {true, false}},
		},
		{
			name: "final assignment applies even when test declaration precedes it",
			src: `import pytest
pytestmark = [pytest.mark.skip(reason='x')]
def test_a():
    assert True
pytestmark = [pytest.mark.skipif(False, reason='y')]
`,
			want: map[string][2]bool{"test_a": {true, false}},
		},
		{
			name: "nested class pytestmark stays isolated from module scope",
			src: `import pytest
class TestInner:
    pytestmark = [pytest.mark.skip(reason='x')]
    def test_inner(self):
        assert True

def test_outer():
    assert True
`,
			want: map[string][2]bool{
				"test_inner": {false, true},
				"test_outer": {true, false},
			},
		},
		{
			name: "independent test decorator preserved alongside field mark replacement",
			src: `import pytest
pytestmark = [pytest.mark.skip(reason='x')]
pytestmark = [pytest.mark.skipif(False, reason='y')]

@pytest.mark.skip(reason='direct')
def test_direct_skip():
    assert True

def test_runs():
    assert True
`,
			want: map[string][2]bool{
				"test_direct_skip": {false, true},
				"test_runs":        {true, false},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := discoverPythonVerdicts(t, tc.src)
			for testName, wantPair := range tc.want {
				v, ok := got[testName]
				if !ok {
					t.Fatalf("missing test %q in %v", testName, got)
				}
				if v.Runs != wantPair[0] || v.Never != wantPair[1] {
					t.Errorf("%s: got Runs=%v Never=%v, want Runs=%v Never=%v",
						testName, v.Runs, v.Never, wantPair[0], wantPair[1])
				}
			}
		})
	}
}

func TestPythonFieldMarkRoleEffects(t *testing.T) {
	t.Parallel()
	discover := func(t *testing.T, src string) []*lifecycle.Test {
		t.Helper()
		surf, _ := language.ForPath("test_roles.py")
		tree, err := syntax.Parse("test_roles.py", surf, []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		fw := frameworks.Builtin()
		prog := resolve.New([]*syntax.Tree{tree}, nil, fw, nil)
		tests, _, err := lifecycle.New(prog, fw, nil).Discover(tree)
		if err != nil {
			t.Fatal(err)
		}
		return tests
	}

	const fixtures = `import os
import pytest

@pytest.fixture
def db():
    return "db"

@pytest.fixture
def extra():
    return "extra"

@pytest.fixture
def direct():
    return "direct"
`

	hookNames := func(hooks []lifecycle.Hook) []string {
		out := make([]string, 0, len(hooks))
		for _, h := range hooks {
			out = append(out, h.Provider.Name())
		}
		return out
	}

	t.Run("unconditional replacement drops prior usefixtures", func(t *testing.T) {
		t.Parallel()
		tests := discover(t, fixtures+`
pytestmark = [pytest.mark.usefixtures("db")]
pytestmark = []

def test_a():
    assert True
`)
		if len(tests) != 1 {
			t.Fatalf("expected 1 test, got %d", len(tests))
		}
		if len(tests[0].Before) != 0 || !tests[0].Runs.Runs {
			t.Fatalf("got before=%v runs=%+v, want 0 before hooks and Runs=true",
				hookNames(tests[0].Before), tests[0].Runs)
		}
	})

	t.Run("conditional replacement avoids stale unconditional usefixtures and marks uncertain", func(t *testing.T) {
		t.Parallel()
		tests := discover(t, fixtures+`
pytestmark = [pytest.mark.usefixtures("db")]
if os.environ.get("CLEAR"):
    pytestmark = []

def test_a():
    assert True
`)
		if len(tests) != 1 {
			t.Fatalf("expected 1 test, got %d", len(tests))
		}
		if len(tests[0].Before) != 0 {
			t.Errorf("stale unconditional fixture leaked after conditional replacement: before=%v", hookNames(tests[0].Before))
		}
		if tests[0].Runs.Runs || tests[0].Runs.Never || len(tests[0].Gaps) == 0 {
			t.Errorf("expected uncertain verdict and gap, got runs=%+v gaps=%d", tests[0].Runs, len(tests[0].Gaps))
		}
	})

	t.Run("conditional append retains prior fixture and marks uncertain instead of dropping appended role", func(t *testing.T) {
		t.Parallel()
		tests := discover(t, fixtures+`
pytestmark = [pytest.mark.usefixtures("db")]
if os.environ.get("EXTRA"):
    pytestmark += [pytest.mark.usefixtures("extra")]

def test_a():
    assert True
`)
		if len(tests) != 1 {
			t.Fatalf("expected 1 test, got %d", len(tests))
		}
		if got := hookNames(tests[0].Before); len(got) != 1 || got[0] != "db" {
			t.Errorf("expected prior unconditional db fixture retained, got before=%v", got)
		}
		if tests[0].Runs.Runs || tests[0].Runs.Never || len(tests[0].Gaps) == 0 {
			t.Errorf("expected uncertain verdict and gap for conditional append role, got runs=%+v gaps=%d", tests[0].Runs, len(tests[0].Gaps))
		}
	})

	t.Run("unrelated decorator usefixtures preserved alongside field mark replacement", func(t *testing.T) {
		t.Parallel()
		tests := discover(t, fixtures+`
pytestmark = [pytest.mark.usefixtures("db")]
pytestmark = []

@pytest.mark.usefixtures("direct")
def test_a():
    assert True
`)
		if len(tests) != 1 {
			t.Fatalf("expected 1 test, got %d", len(tests))
		}
		if got := hookNames(tests[0].Before); len(got) != 1 || got[0] != "direct" || !tests[0].Runs.Runs {
			t.Fatalf("expected 1 direct fixture hook and Runs=true, got before=%v runs=%+v",
				got, tests[0].Runs)
		}
	})
}

func TestPythonConditionalFieldMarkLenience(t *testing.T) {
	t.Parallel()
	discover := func(t *testing.T, src string) []*lifecycle.Test {
		t.Helper()
		surf, ok := language.ForPath("test_marks.py")
		if !ok {
			t.Fatal("python surface not found")
		}
		tree, err := syntax.Parse("test_marks.py", surf, []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		fw := frameworks.Builtin()
		prog := resolve.New([]*syntax.Tree{tree}, nil, fw, nil)
		tests, _, err := lifecycle.New(prog, fw, nil).Discover(tree)
		if err != nil {
			t.Fatal(err)
		}
		return tests
	}

	cases := []struct {
		name        string
		src         string
		wantRuns    [2]bool // [Runs, Never]
		wantLenient *lifecycle.Verdict
		wantExpects int
	}{
		{
			name: "unconditional xfail",
			src: `import pytest
pytestmark = [pytest.mark.xfail(reason="x")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: true},
		},
		{
			name: "unreachable append xfail stays non-lenient",
			src: `import pytest
pytestmark = []
if False:
    pytestmark += [pytest.mark.xfail(reason="x")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: nil,
		},
		{
			name: "conditional append xfail marks uncertain lenience while keeping Runs true",
			src: `import pytest
pytestmark = []
if dynamic:
    pytestmark += [pytest.mark.xfail(reason="x")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: false, Never: false},
		},
		{
			name: "conditional replace xfail over empty marks uncertain lenience while keeping Runs true",
			src: `import pytest
pytestmark = []
if dynamic:
    pytestmark = [pytest.mark.xfail(reason="x")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: false, Never: false},
		},
		{
			name: "conditional replace empty over xfail clears unconditional lenience to uncertain",
			src: `import pytest
pytestmark = [pytest.mark.xfail(reason="x")]
if dynamic:
    pytestmark = []
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: false, Never: false},
		},
		{
			name: "unconditional clear after conditional append removes lenience",
			src: `import pytest
pytestmark = []
if dynamic:
    pytestmark += [pytest.mark.xfail(reason="x")]
pytestmark = []
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: nil,
		},
		{
			name: "unconditional strict xfail retains expectation",
			src: `import pytest
pytestmark = [pytest.mark.xfail(strict=True, reason="x")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: nil,
			wantExpects: 1,
		},
		{
			name: "conditional append of unrelated mark preserves preexisting strict xfail",
			src: `import os
import pytest
pytestmark = [pytest.mark.xfail(strict=True, reason="x")]
if os.environ.get("TAG"):
    pytestmark += [pytest.mark.slow]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: nil,
			wantExpects: 1,
		},
		{
			name: "conditional append of strict xfail marks uncertain lenience while keeping Runs true",
			src: `import os
import pytest
pytestmark = []
if os.environ.get("STRICT"):
    pytestmark += [pytest.mark.xfail(strict=True, reason="x")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: false, Never: false},
			wantExpects: 0,
		},
		{
			name: "conditional append of differing strict xfail marks uncertain failure behavior",
			src: `import os
import pytest
pytestmark = [pytest.mark.xfail(strict=True, raises=ValueError)]
if os.environ.get("STRICT"):
    pytestmark += [pytest.mark.xfail(strict=True, raises=KeyError)]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: false, Never: false},
			wantExpects: 0,
		},
		{
			name: "conditional replace empty to strict xfail marks uncertain lenience while keeping Runs true",
			src: `import os
import pytest
pytestmark = []
if os.environ.get("STRICT"):
    pytestmark = [pytest.mark.xfail(strict=True, reason="x")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: false, Never: false},
			wantExpects: 0,
		},
		{
			name: "conditional replace strict xfail to empty marks uncertain lenience while keeping Runs true",
			src: `import os
import pytest
pytestmark = [pytest.mark.xfail(strict=True, reason="x")]
if os.environ.get("CLEAR"):
    pytestmark = []
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: false, Never: false},
			wantExpects: 0,
		},
		{
			name: "conditional replace strict xfail to strict xfail marks uncertain failure behavior",
			src: `import os
import pytest
pytestmark = [pytest.mark.xfail(strict=True, raises=ValueError)]
if os.environ.get("ALT"):
    pytestmark = [pytest.mark.xfail(strict=True, raises=KeyError)]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: false, Never: false},
			wantExpects: 0,
		},
		{
			name: "unreachable false branch append of strict xfail stays non-lenient and non-expecting",
			src: `import pytest
pytestmark = []
if False:
    pytestmark += [pytest.mark.xfail(strict=True, reason="x")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: nil,
			wantExpects: 0,
		},
		{
			name: "final clear after conditional strict xfail clears lenience and expectations",
			src: `import os
import pytest
pytestmark = []
if os.environ.get("STRICT"):
    pytestmark += [pytest.mark.xfail(strict=True, reason="x")]
pytestmark = []
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: nil,
			wantExpects: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tests := discover(t, tc.src)
			if len(tests) != 1 || tests[0].Name != "test_a" {
				t.Fatalf("got %d tests, want [test_a]", len(tests))
			}
			got := tests[0]
			if [2]bool{got.Runs.Runs, got.Runs.Never} != tc.wantRuns {
				t.Errorf("Runs=%+v, want [Runs=%t Never=%t]", got.Runs, tc.wantRuns[0], tc.wantRuns[1])
			}
			if len(got.Expects) != tc.wantExpects {
				t.Errorf("Expects=%d, want %d", len(got.Expects), tc.wantExpects)
			}
			if tc.wantLenient == nil {
				if got.Lenient != nil {
					t.Errorf("Lenient=%+v, want nil", got.Lenient)
				}
			} else if got.Lenient == nil || got.Lenient.Runs != tc.wantLenient.Runs || got.Lenient.Never != tc.wantLenient.Never {
				t.Errorf("Lenient=%+v, want %+v", got.Lenient, tc.wantLenient)
			}
		})
	}
}

func TestPythonAdditiveFieldMarkLenienceAndIdentity(t *testing.T) {
	t.Parallel()
	discover := func(t *testing.T, src string) []*lifecycle.Test {
		t.Helper()
		surf, ok := language.ForPath("test_marks.py")
		if !ok {
			t.Fatal("python surface not found")
		}
		tree, err := syntax.Parse("test_marks.py", surf, []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		fw := frameworks.Builtin()
		prog := resolve.New([]*syntax.Tree{tree}, nil, fw, nil)
		tests, _, err := lifecycle.New(prog, fw, nil).Discover(tree)
		if err != nil {
			t.Fatal(err)
		}
		return tests
	}

	cases := []struct {
		name                string
		src                 string
		wantRuns            [2]bool
		wantLenient         *lifecycle.Verdict
		wantLenientWhen     int
		wantLenientWhenLine int
		wantLenientWhenIs   bool
		wantExpects         int
		wantExpectLine      int
	}{
		{
			name: "conditional strict append then unconditional inactive xfail preserves uncertainty",
			src: `import os, pytest
pytestmark = []
if os.environ.get("STRICT"):
    pytestmark += [pytest.mark.xfail(strict=True)]
pytestmark += [pytest.mark.xfail(False, reason="off")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: false, Never: false},
			wantExpects: 0,
		},
		{
			name: "conditional strict append then conditional inactive xfail preserves uncertainty",
			src: `import os, pytest
pytestmark = []
if os.environ.get("STRICT"):
    pytestmark += [pytest.mark.xfail(strict=True)]
if os.environ.get("OFF"):
    pytestmark += [pytest.mark.xfail(False, reason="off")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: false, Never: false},
			wantExpects: 0,
		},
		{
			name: "unconditional inactive xfail then conditional strict append preserves uncertainty",
			src: `import os, pytest
pytestmark = []
pytestmark += [pytest.mark.xfail(False, reason="off")]
if os.environ.get("STRICT"):
    pytestmark += [pytest.mark.xfail(strict=True)]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: false, Never: false},
			wantExpects: 0,
		},
		{
			name: "conditional strict append then unconditional unrelated tag preserves uncertainty",
			src: `import os, pytest
pytestmark = []
if os.environ.get("STRICT"):
    pytestmark += [pytest.mark.xfail(strict=True)]
pytestmark += [pytest.mark.slow]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: false, Never: false},
			wantExpects: 0,
		},
		{
			name: "conditional strict append then unconditional active xfail becomes active lenient",
			src: `import os, pytest
pytestmark = []
if os.environ.get("STRICT"):
    pytestmark += [pytest.mark.xfail(strict=True)]
pytestmark += [pytest.mark.xfail(True, reason="on")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: true, Never: false},
			wantExpects: 0,
		},
		{
			name: "active xfail then unconditional append of inactive xfail stays active",
			src: `import pytest
pytestmark = [pytest.mark.xfail(True, reason="on")]
pytestmark += [pytest.mark.xfail(False, reason="off")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: true, Never: false},
			wantExpects: 0,
		},
		{
			name: "active xfail then conditional append of inactive xfail stays active",
			src: `import os, pytest
pytestmark = [pytest.mark.xfail(True, reason="on")]
if os.environ.get("OFF"):
    pytestmark += [pytest.mark.xfail(False, reason="off")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: true, Never: false},
			wantExpects: 0,
		},
		{
			name: "active xfail then conditional replacement with inactive xfail becomes uncertain",
			src: `import os, pytest
pytestmark = [pytest.mark.xfail(True, reason="on")]
if os.environ.get("OFF"):
    pytestmark = [pytest.mark.xfail(False, reason="off")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: false, Never: false},
			wantExpects: 0,
		},
		{
			name: "inactive xfail then conditional append of active xfail stays uncertain",
			src: `import os, pytest
pytestmark = [pytest.mark.xfail(False, reason="off")]
if os.environ.get("ON"):
    pytestmark += [pytest.mark.xfail(True, reason="on")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: false, Never: false},
			wantExpects: 0,
		},
		{
			name: "inactive xfail then unconditional append of active xfail becomes active",
			src: `import pytest
pytestmark = [pytest.mark.xfail(False, reason="off")]
pytestmark += [pytest.mark.xfail(True, reason="on")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: true, Never: false},
			wantExpects: 0,
		},
		{
			name: "same list active then inactive xfail stays active",
			src: `import pytest
pytestmark = [pytest.mark.xfail(True, reason="on"), pytest.mark.xfail(False, reason="off")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: true, Never: false},
			wantExpects: 0,
		},
		{
			name: "same list inactive then active xfail stays active",
			src: `import pytest
pytestmark = [pytest.mark.xfail(False, reason="off"), pytest.mark.xfail(True, reason="on")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: true, Never: false},
			wantExpects: 0,
		},
		{
			name: "conditional active xfail then inactive sibling preserves condition site and polarity",
			src: `import os, pytest
COND = bool(os.environ.get("X"))
pytestmark = [pytest.mark.xfail(COND, reason="cond")]
pytestmark += [pytest.mark.xfail(False, reason="off")]
def test_a():
    assert True
`,
			wantRuns:            [2]bool{true, false},
			wantLenient:         &lifecycle.Verdict{Runs: false, Never: false},
			wantLenientWhen:     1,
			wantLenientWhenLine: 3,
			wantLenientWhenIs:   true,
			wantExpects:         0,
		},
		{
			name: "conditional active xfail then conditional append of inactive sibling preserves condition",
			src: `import os, pytest
COND = bool(os.environ.get("X"))
pytestmark = [pytest.mark.xfail(COND, reason="cond")]
if os.environ.get("OFF"):
    pytestmark += [pytest.mark.xfail(False, reason="off")]
def test_a():
    assert True
`,
			wantRuns:            [2]bool{true, false},
			wantLenient:         &lifecycle.Verdict{Runs: false, Never: false},
			wantLenientWhen:     1,
			wantLenientWhenLine: 3,
			wantLenientWhenIs:   true,
			wantExpects:         0,
		},
		{
			name: "conditional active xfail replaced conditionally by different condition site becomes uncertain",
			src: `import os, pytest
COND = bool(os.environ.get("X"))
pytestmark = [pytest.mark.xfail(COND, reason="cond1")]
if os.environ.get("ALT"):
    pytestmark = [pytest.mark.xfail(COND, reason="cond2")]
def test_a():
    assert True
`,
			wantRuns:        [2]bool{true, false},
			wantLenient:     &lifecycle.Verdict{Runs: false, Never: false},
			wantLenientWhen: 0,
			wantExpects:     0,
		},
		{
			name: "inactive sibling then conditional active xfail preserves condition site and polarity",
			src: `import os, pytest
COND = bool(os.environ.get("X"))
pytestmark = [pytest.mark.xfail(False, reason="off")]
pytestmark += [pytest.mark.xfail(COND, reason="cond")]
def test_a():
    assert True
`,
			wantRuns:            [2]bool{true, false},
			wantLenient:         &lifecycle.Verdict{Runs: false, Never: false},
			wantLenientWhen:     1,
			wantLenientWhenLine: 4,
			wantLenientWhenIs:   true,
			wantExpects:         0,
		},
		{
			name: "conditional strict append then unconditional replace with inactive xfail records never",
			src: `import os, pytest
pytestmark = []
if os.environ.get("STRICT"):
    pytestmark += [pytest.mark.xfail(strict=True)]
pytestmark = [pytest.mark.xfail(False, reason="off")]
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: &lifecycle.Verdict{Runs: false, Never: true},
			wantExpects: 0,
		},
		{
			name: "conditional strict append then unconditional clear resets lenient to nil",
			src: `import os, pytest
pytestmark = []
if os.environ.get("STRICT"):
    pytestmark += [pytest.mark.xfail(strict=True)]
pytestmark = []
def test_a():
    assert True
`,
			wantRuns:    [2]bool{true, false},
			wantLenient: nil,
			wantExpects: 0,
		},
		{
			name: "bare strict xfail with conditional unrelated tag retains must_fail site identity",
			src: `import os, pytest
pytestmark = [pytest.mark.xfail(strict=True)]
if os.environ.get("TAG"):
    pytestmark += [pytest.mark.slow]
def test_a():
    assert True
`,
			wantRuns:       [2]bool{true, false},
			wantLenient:    nil,
			wantExpects:    1,
			wantExpectLine: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tests := discover(t, tc.src)
			if len(tests) != 1 || tests[0].Name != "test_a" {
				t.Fatalf("got %d tests, want [test_a]", len(tests))
			}
			got := tests[0]
			if [2]bool{got.Runs.Runs, got.Runs.Never} != tc.wantRuns {
				t.Errorf("Runs=%+v, want [Runs=%t Never=%t]", got.Runs, tc.wantRuns[0], tc.wantRuns[1])
			}
			if len(got.Expects) != tc.wantExpects {
				t.Errorf("Expects=%d, want %d", len(got.Expects), tc.wantExpects)
			}
			if tc.wantExpectLine > 0 && len(got.Expects) == 1 {
				exp := got.Expects[0]
				if exp.Kind != "throws" || exp.Row == nil || exp.Row.Use != "must_fail" {
					t.Errorf("Expects[0]=%+v, want Kind=throws Row.Use=must_fail", exp)
				}
				if !exp.At.Valid() || exp.At.Span().Line != tc.wantExpectLine {
					t.Errorf("Expects[0] line=%d, want %d", exp.At.Span().Line, tc.wantExpectLine)
				}
			}
			if tc.wantLenient == nil {
				if got.Lenient != nil {
					t.Errorf("Lenient=%+v, want nil", got.Lenient)
				}
			} else {
				if got.Lenient == nil {
					t.Fatalf("Lenient=nil, want %+v", tc.wantLenient)
				}
				if got.Lenient.Runs != tc.wantLenient.Runs || got.Lenient.Never != tc.wantLenient.Never {
					t.Errorf("Lenient=%+v, want %+v", got.Lenient, tc.wantLenient)
				}
				if len(got.Lenient.When) != tc.wantLenientWhen {
					t.Errorf("Lenient.When=%d, want %d", len(got.Lenient.When), tc.wantLenientWhen)
				}
				if tc.wantLenientWhen > 0 && len(got.Lenient.When) == tc.wantLenientWhen {
					cond := got.Lenient.When[0]
					if !cond.At.Valid() || cond.At.Span().Line != tc.wantLenientWhenLine || cond.Is != tc.wantLenientWhenIs {
						t.Errorf("Lenient.When[0]={Line:%d Is:%t}, want {Line:%d Is:%t}",
							cond.At.Span().Line, cond.Is, tc.wantLenientWhenLine, tc.wantLenientWhenIs)
					}
				}
			}
		})
	}
}

func TestPythonLenientPredicateReliancePropagation(t *testing.T) {
	t.Parallel()
	discoverFiles := func(t *testing.T, files map[string]string, target string) []*lifecycle.Test {
		t.Helper()
		var trees []*syntax.Tree
		var targetTree *syntax.Tree
		for path, src := range files {
			surf, ok := language.ForPath(path)
			if !ok {
				t.Fatalf("surface not found for %s", path)
			}
			tree, err := syntax.Parse(path, surf, []byte(src))
			if err != nil {
				t.Fatalf("parse %s: %v", path, err)
			}
			trees = append(trees, tree)
			if path == target {
				targetTree = tree
			}
		}
		fw := frameworks.Builtin()
		prog := resolve.New(trees, nil, fw, nil)
		tests, _, err := lifecycle.New(prog, fw, nil).Discover(targetTree)
		if err != nil {
			t.Fatal(err)
		}
		return tests
	}

	hasReason := func(assumed []resolve.Assumption, reason resolve.Assumes) bool {
		return slices.ContainsFunc(assumed, func(a resolve.Assumption) bool {
			return a.Reason == reason
		})
	}

	// Constant imported via directory search carries resolve.DirectorySearched when evaluated by xfail.
	assumedTests := discoverFiles(t, map[string]string{
		"third_party/flags/__init__.py": "FLAG = False\n",
		"test_marks.py": `import pytest
from flags import FLAG
pytestmark = [pytest.mark.xfail(FLAG, reason="flag")]
def test_a():
    assert True
`,
	}, "test_marks.py")
	if len(assumedTests) != 1 || assumedTests[0].Name != "test_a" {
		t.Fatalf("got %d tests, want [test_a]", len(assumedTests))
	}
	if assumedTests[0].Lenient == nil || !assumedTests[0].Lenient.Never {
		t.Fatalf("Lenient=%+v, want Never=true", assumedTests[0].Lenient)
	}
	if !hasReason(assumedTests[0].Assumed, resolve.DirectorySearched) {
		t.Errorf("assumed xfail condition lost DirectorySearched reliance: Assumed=%+v", assumedTests[0].Assumed)
	}

	// Literal False control must not carry DirectorySearched reliance.
	literalTests := discoverFiles(t, map[string]string{
		"third_party/flags/__init__.py": "FLAG = False\n",
		"test_marks.py": `import pytest
pytestmark = [pytest.mark.xfail(False, reason="literal")]
def test_a():
    assert True
`,
	}, "test_marks.py")
	if len(literalTests) != 1 {
		t.Fatalf("literal control: got %d tests, want 1", len(literalTests))
	}
	if hasReason(literalTests[0].Assumed, resolve.DirectorySearched) {
		t.Errorf("literal control unexpectedly carried DirectorySearched: Assumed=%+v", literalTests[0].Assumed)
	}

	// Repeated conditional appends must keep reliance unique and bounded (no exponential blowup).
	var repeated string
	repeated = "import os, pytest\nfrom flags import FLAG\npytestmark = [pytest.mark.xfail(True, reason=\"on\")]\n"
	for range 16 {
		repeated += "if os.environ.get(\"OFF\"):\n    pytestmark += [pytest.mark.xfail(FLAG, reason=\"flag\")]\n"
	}
	repeated += "def test_a():\n    assert True\n"
	repeatedTests := discoverFiles(t, map[string]string{
		"third_party/flags/__init__.py": "FLAG = False\n",
		"test_marks.py":                 repeated,
	}, "test_marks.py")
	if len(repeatedTests) != 1 {
		t.Fatalf("repeated conditional append: got %d tests, want 1", len(repeatedTests))
	}
	if repeatedTests[0].Lenient == nil || !repeatedTests[0].Lenient.Runs {
		t.Fatalf("repeated conditional append Lenient=%+v, want Runs=true", repeatedTests[0].Lenient)
	}
	dirSearchedCount := 0
	for _, a := range repeatedTests[0].Assumed {
		if a.Reason == resolve.DirectorySearched {
			dirSearchedCount++
		}
	}
	if dirSearchedCount != 1 {
		t.Errorf("repeated conditional appends DirectorySearched count=%d, want 1 (Assumed=%+v)", dirSearchedCount, repeatedTests[0].Assumed)
	}

	// Two imported predicates with distinct directory evidence through conditional replacement
	// must retain both distinct origins rather than collapsing by reason alone.
	distinctTests := discoverFiles(t, map[string]string{
		"third_party/flags_a/__init__.py": "FLAG_A = False\n",
		"third_party/flags_b/__init__.py": "FLAG_B = False\n",
		"test_marks.py": `import os, pytest
from flags_a import FLAG_A
from flags_b import FLAG_B
pytestmark = [pytest.mark.xfail(FLAG_A, reason="a")]
if os.environ.get("ALT"):
    pytestmark = [pytest.mark.xfail(FLAG_B, reason="b")]
def test_a():
    assert True
`,
	}, "test_marks.py")
	if len(distinctTests) != 1 {
		t.Fatalf("distinct origins conditional replacement: got %d tests, want 1", len(distinctTests))
	}
	if distinctTests[0].Lenient == nil || !distinctTests[0].Lenient.Never {
		t.Fatalf("distinct origins conditional replacement Lenient=%+v, want Never=true", distinctTests[0].Lenient)
	}
	var distinctDirOrigins []resolve.Assumption
	for _, a := range distinctTests[0].Assumed {
		if a.Reason == resolve.DirectorySearched {
			distinctDirOrigins = append(distinctDirOrigins, a)
		}
	}
	if len(distinctDirOrigins) != 2 || distinctDirOrigins[0].At == distinctDirOrigins[1].At {
		t.Fatalf("distinct origins conditional replacement DirectorySearched=%+v, want 2 distinct origin nodes", distinctDirOrigins)
	}
	originPaths := make([]string, 0, len(distinctDirOrigins))
	for _, a := range distinctDirOrigins {
		if !a.At.Valid() {
			t.Fatalf("expected valid origin node on assumption %+v", a)
		}
		originPaths = append(originPaths, a.At.Tree().Path())
	}
	if !slices.Contains(originPaths, "third_party/flags_a/__init__.py") ||
		!slices.Contains(originPaths, "third_party/flags_b/__init__.py") {
		t.Errorf("distinct origins conditional replacement paths=%q, want both flags_a and flags_b", originPaths)
	}

	// Unconditional replacement discarding prior assumption-bearing xfail must not leak stale reliance.
	discardedTests := discoverFiles(t, map[string]string{
		"third_party/flags/__init__.py": "FLAG = False\n",
		"test_marks.py": `import pytest
from flags import FLAG
pytestmark = [pytest.mark.xfail(FLAG, reason="flag")]
pytestmark = []
def test_a():
    assert True
`,
	}, "test_marks.py")
	if len(discardedTests) != 1 {
		t.Fatalf("discarded unconditional replacement: got %d tests, want 1", len(discardedTests))
	}
	if discardedTests[0].Lenient != nil || hasReason(discardedTests[0].Assumed, resolve.DirectorySearched) {
		t.Errorf("discarded unconditional replacement leaked stale state: Lenient=%+v Assumed=%+v", discardedTests[0].Lenient, discardedTests[0].Assumed)
	}
}

func TestPythonEnclosingGuardFieldMarkReliance(t *testing.T) {
	t.Parallel()
	discoverFiles := func(t *testing.T, files map[string]string, target string) []*lifecycle.Test {
		t.Helper()
		var trees []*syntax.Tree
		var targetTree *syntax.Tree
		for path, src := range files {
			surf, ok := language.ForPath(path)
			if !ok {
				t.Fatalf("surface not found for %s", path)
			}
			tree, err := syntax.Parse(path, surf, []byte(src))
			if err != nil {
				t.Fatalf("parse %s: %v", path, err)
			}
			trees = append(trees, tree)
			if path == target {
				targetTree = tree
			}
		}
		fw := frameworks.Builtin()
		prog := resolve.New(trees, nil, fw, nil)
		tests, _, err := lifecycle.New(prog, fw, nil).Discover(targetTree)
		if err != nil {
			t.Fatal(err)
		}
		return tests
	}

	dirAssumptions := func(assumed []resolve.Assumption) []resolve.Assumption {
		var out []resolve.Assumption
		for _, a := range assumed {
			if a.Reason == resolve.DirectorySearched {
				out = append(out, a)
			}
		}
		return out
	}

	originPath := func(t *testing.T, a resolve.Assumption) string {
		t.Helper()
		if !a.At.Valid() {
			t.Fatalf("expected valid syntax node on assumption %+v", a)
		}
		return a.At.Tree().Path()
	}

	// 1. Enclosing imported constant guard = True carries reliance to pytestmark replace.
	trueTests := discoverFiles(t, map[string]string{
		"third_party/flags/__init__.py": "FLAG = True\n",
		"test_marks.py": `import pytest
from flags import FLAG
if FLAG:
    pytestmark = [pytest.mark.skip(reason="flag")]
def test_a():
    assert True
`,
	}, "test_marks.py")
	if len(trueTests) != 1 || !trueTests[0].Runs.Never {
		t.Fatalf("enclosing true guard: got %+v, want single test with Runs.Never=true", trueTests)
	}
	if origins := dirAssumptions(trueTests[0].Assumed); len(origins) != 1 || originPath(t, origins[0]) != "third_party/flags/__init__.py" {
		t.Errorf("enclosing true guard DirectorySearched=%+v, want 1 origin at third_party/flags/__init__.py", origins)
	}

	// 2. Enclosing imported constant guard = False preserves reliance without
	// evaluating the unreachable RHS or introducing any new effective mark/gap.
	falseTests := discoverFiles(t, map[string]string{
		"third_party/flags/__init__.py": "FLAG = False\n",
		"test_marks.py": `import pytest
from flags import FLAG
if FLAG:
    pytestmark = [pytest.mark.skip(reason="flag"), unreachable_unknown_mark]
def test_a():
    assert True
`,
	}, "test_marks.py")
	if len(falseTests) != 1 || !falseTests[0].Runs.Runs || falseTests[0].Lenient != nil || len(falseTests[0].Gaps) != 0 {
		t.Fatalf("enclosing false guard: got Runs=%+v Lenient=%+v Gaps=%+v, want Runs=true Lenient=nil Gaps=0",
			falseTests[0].Runs, falseTests[0].Lenient, falseTests[0].Gaps)
	}
	if origins := dirAssumptions(falseTests[0].Assumed); len(origins) != 1 || originPath(t, origins[0]) != "third_party/flags/__init__.py" {
		t.Errorf("enclosing false guard DirectorySearched=%+v, want 1 origin at third_party/flags/__init__.py", origins)
	}

	// 3. Appending after that empty false-arm effect on an initialized list
	// preserves both the false-arm reliance and the subsequent append without
	// leaking unreachable RHS marks.
	appendAfterFalse := discoverFiles(t, map[string]string{
		"third_party/flags/__init__.py": "FLAG = False\n",
		"test_marks.py": `import pytest
from flags import FLAG
pytestmark = []
if FLAG:
    pytestmark = [pytest.mark.skip(reason="flag"), unreachable_unknown_mark]
pytestmark += [pytest.mark.xfail(True, reason="after")]
def test_a():
    assert True
`,
	}, "test_marks.py")
	if len(appendAfterFalse) != 1 || !appendAfterFalse[0].Runs.Runs ||
		appendAfterFalse[0].Lenient == nil || !appendAfterFalse[0].Lenient.Runs || len(appendAfterFalse[0].Gaps) != 0 {
		t.Fatalf("append after false guard: got Runs=%+v Lenient=%+v Gaps=%+v, want Runs=true Lenient.Runs=true Gaps=0",
			appendAfterFalse[0].Runs, appendAfterFalse[0].Lenient, appendAfterFalse[0].Gaps)
	}
	if origins := dirAssumptions(appendAfterFalse[0].Assumed); len(origins) != 1 || originPath(t, origins[0]) != "third_party/flags/__init__.py" {
		t.Errorf("append after false guard DirectorySearched=%+v, want 1 origin at third_party/flags/__init__.py", origins)
	}

	// 3b. An initialized list with an imported true guard around += and a
	// literal mark isolates the enclosing guard as the sole origin on the
	// settled append path.
	appendUnderTrue := discoverFiles(t, map[string]string{
		"third_party/flags/__init__.py": "FLAG = True\n",
		"test_marks.py": `import pytest
from flags import FLAG
pytestmark = []
if FLAG:
    pytestmark += [pytest.mark.xfail(True, reason="guarded")]
def test_a():
    assert True
`,
	}, "test_marks.py")
	if len(appendUnderTrue) != 1 || !appendUnderTrue[0].Runs.Runs ||
		appendUnderTrue[0].Lenient == nil || !appendUnderTrue[0].Lenient.Runs || len(appendUnderTrue[0].Gaps) != 0 {
		t.Fatalf("append under true guard: got Runs=%+v Lenient=%+v Gaps=%+v, want Runs=true Lenient.Runs=true Gaps=0",
			appendUnderTrue[0].Runs, appendUnderTrue[0].Lenient, appendUnderTrue[0].Gaps)
	}
	if origins := dirAssumptions(appendUnderTrue[0].Assumed); len(origins) != 1 || originPath(t, origins[0]) != "third_party/flags/__init__.py" {
		t.Errorf("append under true guard DirectorySearched=%+v, want 1 origin at third_party/flags/__init__.py", origins)
	}

	// 3c. An initialized list with an imported true guard plus a runtime
	// condition around += and a literal mark isolates the enclosing guard as
	// the sole origin on the conditional append path.
	appendUnderConditional := discoverFiles(t, map[string]string{
		"third_party/flags/__init__.py": "FLAG = True\n",
		"test_marks.py": `import os, pytest
from flags import FLAG
pytestmark = []
if FLAG:
    if os.environ.get("EXTRA"):
        pytestmark += [pytest.mark.xfail(True, reason="conditional-guarded")]
def test_a():
    assert True
`,
	}, "test_marks.py")
	if len(appendUnderConditional) != 1 || !appendUnderConditional[0].Runs.Runs ||
		appendUnderConditional[0].Lenient == nil || appendUnderConditional[0].Lenient.Runs || appendUnderConditional[0].Lenient.Never ||
		len(appendUnderConditional[0].Gaps) != 0 {
		t.Fatalf("append under conditional guard: got Runs=%+v Lenient=%+v Gaps=%+v, want Runs=true Lenient=unsure Gaps=0",
			appendUnderConditional[0].Runs, appendUnderConditional[0].Lenient, appendUnderConditional[0].Gaps)
	}
	if origins := dirAssumptions(appendUnderConditional[0].Assumed); len(origins) != 1 || originPath(t, origins[0]) != "third_party/flags/__init__.py" {
		t.Errorf("append under conditional guard DirectorySearched=%+v, want 1 origin at third_party/flags/__init__.py", origins)
	}

	// 4. Nested guards with distinct imported origins retain both origin nodes
	// (distinguished by At) across both true and false inner arms and conditional appends.
	nestedTests := discoverFiles(t, map[string]string{
		"third_party/flags_a/__init__.py": "FLAG_A = True\n",
		"third_party/flags_b/__init__.py": "FLAG_B = False\n",
		"test_marks.py": `import os, pytest
from flags_a import FLAG_A
from flags_b import FLAG_B
pytestmark = [pytest.mark.xfail(False, reason="base")]
if FLAG_A:
    if FLAG_B:
        pytestmark = [pytest.mark.skip(reason="nested")]
    if os.environ.get("EXTRA"):
        pytestmark += [pytest.mark.xfail(True, reason="extra")]
def test_a():
    assert True
`,
	}, "test_marks.py")
	if len(nestedTests) != 1 || !nestedTests[0].Runs.Runs || nestedTests[0].Lenient == nil || nestedTests[0].Lenient.Runs || nestedTests[0].Lenient.Never {
		t.Fatalf("nested guards: got Runs=%+v Lenient=%+v, want Runs=true Lenient=unsure", nestedTests[0].Runs, nestedTests[0].Lenient)
	}
	nestedOrigins := dirAssumptions(nestedTests[0].Assumed)
	if len(nestedOrigins) != 2 || nestedOrigins[0].At == nestedOrigins[1].At {
		t.Fatalf("nested guards DirectorySearched=%+v, want 2 distinct origin nodes", nestedOrigins)
	}
	nestedPaths := []string{originPath(t, nestedOrigins[0]), originPath(t, nestedOrigins[1])}
	if !slices.Contains(nestedPaths, "third_party/flags_a/__init__.py") ||
		!slices.Contains(nestedPaths, "third_party/flags_b/__init__.py") {
		t.Errorf("nested guards origin paths=%q, want both flags_a and flags_b", nestedPaths)
	}

	// 5. Unconditional replacement resets prior enclosing-guard reliance across
	// both Runs (skip) and Lenient (xfail) assignments.
	for _, tc := range []struct {
		name string
		mark string
	}{
		{name: "runs_skip_reset", mark: `pytest.mark.skip(reason="flag")`},
		{name: "lenient_xfail_reset", mark: `pytest.mark.xfail(True, reason="flag")`},
	} {
		resetTests := discoverFiles(t, map[string]string{
			"third_party/flags/__init__.py": "FLAG = True\n",
			"test_marks.py":                 "import pytest\nfrom flags import FLAG\nif FLAG:\n    pytestmark = [" + tc.mark + "]\npytestmark = []\ndef test_a():\n    assert True\n",
		}, "test_marks.py")
		if len(resetTests) != 1 || !resetTests[0].Runs.Runs || resetTests[0].Lenient != nil || len(dirAssumptions(resetTests[0].Assumed)) != 0 {
			t.Errorf("%s: leaked state after unconditional replacement: Runs=%+v Lenient=%+v Assumed=%+v",
				tc.name, resetTests[0].Runs, resetTests[0].Lenient, resetTests[0].Assumed)
		}
	}

	// 6. Unrelated guard control must not propagate branch assumptions to tests.
	unrelatedTests := discoverFiles(t, map[string]string{
		"third_party/flags/__init__.py": "FLAG = True\n",
		"test_marks.py": `import pytest
from flags import FLAG
if FLAG:
    OTHER = 1
def test_a():
    assert True
`,
	}, "test_marks.py")
	if len(unrelatedTests) != 1 || !unrelatedTests[0].Runs.Runs || len(dirAssumptions(unrelatedTests[0].Assumed)) != 0 {
		t.Errorf("unrelated guard control leaked reliance: Runs=%+v Assumed=%+v", unrelatedTests[0].Runs, unrelatedTests[0].Assumed)
	}
}
