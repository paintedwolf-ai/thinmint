package lifecycle_test

import (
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
	discover := func(t *testing.T, src string) ([]*lifecycle.Test, []lifecycle.Gap) {
		t.Helper()
		surf, _ := language.ForPath("test_roles.py")
		tree, err := syntax.Parse("test_roles.py", surf, []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		fw := frameworks.Builtin()
		prog := resolve.New([]*syntax.Tree{tree}, nil, fw, nil)
		tests, gaps, err := lifecycle.New(prog, fw, nil).Discover(tree)
		if err != nil {
			t.Fatal(err)
		}
		return tests, gaps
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

	t.Run("unconditional replacement drops prior usefixtures", func(t *testing.T) {
		t.Parallel()
		tests, _ := discover(t, fixtures+`
pytestmark = [pytest.mark.usefixtures("db")]
pytestmark = []

def test_a():
    assert True
`)
		if len(tests) != 1 || len(tests[0].Before) != 0 || !tests[0].Runs.Runs {
			t.Fatalf("got tests=%d before=%d runs=%+v, want 1 test with 0 before hooks and Runs=true",
				len(tests), len(tests[0].Before), tests[0].Runs)
		}
	})

	t.Run("conditional replacement avoids stale unconditional usefixtures and marks uncertain", func(t *testing.T) {
		t.Parallel()
		tests, gaps := discover(t, fixtures+`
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
			t.Errorf("stale unconditional fixture leaked after conditional replacement: before=%d", len(tests[0].Before))
		}
		if tests[0].Runs.Runs || tests[0].Runs.Never || len(gaps) == 0 {
			t.Errorf("expected uncertain verdict and gap, got runs=%+v gaps=%d", tests[0].Runs, len(gaps))
		}
	})

	t.Run("conditional append retains prior fixture and marks uncertain instead of dropping appended role", func(t *testing.T) {
		t.Parallel()
		tests, gaps := discover(t, fixtures+`
pytestmark = [pytest.mark.usefixtures("db")]
if os.environ.get("EXTRA"):
    pytestmark += [pytest.mark.usefixtures("extra")]

def test_a():
    assert True
`)
		if len(tests) != 1 {
			t.Fatalf("expected 1 test, got %d", len(tests))
		}
		if len(tests[0].Before) != 1 {
			t.Errorf("expected prior unconditional db fixture retained, got before=%d", len(tests[0].Before))
		}
		if tests[0].Runs.Runs || tests[0].Runs.Never || len(gaps) == 0 {
			t.Errorf("expected uncertain verdict and gap for conditional append role, got runs=%+v gaps=%d", tests[0].Runs, len(gaps))
		}
	})

	t.Run("unrelated decorator usefixtures preserved alongside field mark replacement", func(t *testing.T) {
		t.Parallel()
		tests, _ := discover(t, fixtures+`
pytestmark = [pytest.mark.usefixtures("db")]
pytestmark = []

@pytest.mark.usefixtures("direct")
def test_a():
    assert True
`)
		if len(tests) != 1 || len(tests[0].Before) != 1 || !tests[0].Runs.Runs {
			t.Fatalf("expected 1 direct fixture hook and Runs=true, got tests=%d before=%d runs=%+v",
				len(tests), len(tests[0].Before), tests[0].Runs)
		}
	})
}
