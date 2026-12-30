package core

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

func scanReadingFile(t *testing.T, name, src string) FileResult {
	t.Helper()
	surf, ok := language.ForPath(name)
	if !ok {
		t.Fatalf("missing surface for %s", name)
	}
	return ScanBytes(name, surf, []byte(src))
}

func TestT410RaiseThrowAfterEarlyExit(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		file string
		src  string
		want int
	}{
		{
			name: "python_raise_after_return_reports",
			file: "test_a.py",
			src: `import pytest
def test_x():
    try:
        ext()
    except ValueError as e:
        assert "bad" in str(e)
        if permitted:
            return
        raise
`,
			want: 1,
		},
		{
			name: "python_only_raise_quiet",
			file: "test_a.py",
			src: `import pytest
def test_x():
    try:
        ext()
    except ValueError as e:
        assert "bad" in str(e)
        raise
`,
			want: 0,
		},
		{
			name: "js_throw_after_return_reports",
			file: "a.test.js",
			src: `import { expect, test } from "vitest";
test("x", () => {
    try {
        ext();
    } catch (e) {
        expect(e.message).toMatch(/bad/);
        if (permitted) return;
        throw e;
    }
});
`,
			want: 1,
		},
		{
			name: "js_only_throw_quiet",
			file: "a.test.js",
			src: `import { expect, test } from "vitest";
test("x", () => {
    try {
        ext();
    } catch (e) {
        expect(e.message).toMatch(/bad/);
        throw e;
    }
});
`,
			want: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res := scanReadingFile(t, tc.file, tc.src)
			got := 0
			for _, f := range res.Findings {
				if f.RuleID == "T410" {
					got++
				}
			}
			if got != tc.want {
				t.Fatalf("T410 count=%d, want %d (findings=%+v)", got, tc.want, res.Findings)
			}
		})
	}
}

func TestT410GoMemberErrorNotProof(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
		want int
	}{
		{
			name: "testify_error_is_member_quiet",
			src: `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestX(t *testing.T) {
	p := get()
	if p != nil {
		assert.ErrorIs(t, p.Err, target)
	}
}
`,
			want: 0,
		},
		{
			name: "testify_error_is_operand_reports",
			src: `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestX(t *testing.T) {
	p := get()
	if p != nil {
		assert.ErrorIs(t, p, target)
	}
}
`,
			want: 1,
		},
		{
			name: "errors_is_member_quiet",
			src: `package p
import (
	"errors"
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestX(t *testing.T) {
	p := get()
	if p != nil {
		assert.True(t, errors.Is(p.Err, target))
	}
}
`,
			want: 0,
		},
		{
			name: "errors_is_operand_reports",
			src: `package p
import (
	"errors"
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestX(t *testing.T) {
	p := get()
	if p != nil {
		assert.True(t, errors.Is(p, target))
	}
}
`,
			want: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res := scanReadingFile(t, "a_test.go", tc.src)
			got := 0
			for _, f := range res.Findings {
				if f.RuleID == "T410" {
					got++
				}
			}
			if got != tc.want {
				t.Fatalf("T410 count=%d, want %d (findings=%+v)", got, tc.want, res.Findings)
			}
		})
	}
}

func TestT405PythonLenShadowedInBlock(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
		want int
	}{
		{
			name: "if_else_binds_len_quiet",
			src: `def test_x(a, xs):
    if a:
        len = f
    else:
        len = g
    assert len(xs) >= 0
`,
			want: 0,
		},
		{
			name: "for_body_binds_len_quiet",
			src: `def test_x(xs):
    for item in xs:
        len = f
    assert len(xs) >= 0
`,
			want: 0,
		},
		{
			name: "while_binds_len_quiet",
			src: `def test_x(cond, xs):
    while cond:
        len = f
    assert len(xs) >= 0
`,
			want: 0,
		},
		{
			name: "try_binds_len_quiet",
			src: `def test_x(xs):
    try:
        len = f
    except Exception:
        pass
    assert len(xs) >= 0
`,
			want: 0,
		},
		{
			name: "except_binds_len_quiet",
			src: `def test_x(xs):
    try:
        pass
    except Exception:
        len = f
    assert len(xs) >= 0
`,
			want: 0,
		},
		{
			name: "with_body_binds_len_quiet",
			src: `def test_x(ctx, xs):
    with ctx:
        len = f
    assert len(xs) >= 0
`,
			want: 0,
		},
		{
			name: "match_binds_len_quiet",
			src: `def test_x(v, xs):
    match v:
        case len:
            pass
    assert len(xs) >= 0
`,
			want: 0,
		},
		{
			name: "other_function_binds_len_reports",
			src: `def helper():
    len = f

def test_x(xs):
    assert len(xs) >= 0
`,
			want: 1,
		},
		{
			name: "nested_function_binds_len_reports",
			src: `def test_x(xs):
    def inner():
        len = f
    assert len(xs) >= 0
`,
			want: 1,
		},
		{
			name: "nested_function_inside_if_binds_len_reports",
			src: `def test_x(a, xs):
    if a:
        def inner():
            len = f
    assert len(xs) >= 0
`,
			want: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res := scanReadingFile(t, "test_len.py", tc.src)
			got := 0
			for _, f := range res.Findings {
				if f.RuleID == "T405" {
					got++
				}
			}
			if got != tc.want {
				t.Fatalf("T405 count=%d, want %d (findings=%+v)", got, tc.want, res.Findings)
			}
		})
	}
}

func TestAllowCommentWithoutRecognizedCheck(t *testing.T) {
	t.Parallel()
	res := scanReadingFile(t, "test_empty.py", `# thinmint: allow T405 nothing here
# thinmint: allow T999 bad id
def test_x():
    return 1
`)
	if len(res.Checks) != 0 {
		t.Fatalf("expected 0 checks, got %d", len(res.Checks))
	}
	if !hasAllowNotice(res.Notices, "covers no finding") {
		t.Fatalf("expected covers no finding notice, got %+v", res.Notices)
	}
	if !hasAllowNotice(res.Notices, "unknown rule ID T999") {
		t.Fatalf("expected unknown rule ID notice, got %+v", res.Notices)
	}
}

func TestT405PythonLenShadowedAtModuleAndExpectedError(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
		want int
	}{
		{
			name: "module_if_binds_len_quiet",
			src: `def f(x):
    return 1
if X:
    len = f
def test_x(xs):
    assert len(xs) >= 0
`,
			want: 0,
		},
		{
			name: "module_other_fn_binds_len_reports",
			src: `def f(x):
    len = x
def test_x(xs):
    assert len(xs) >= 0
`,
			want: 1,
		},
		{
			name: "expected_error_inner_if_binds_len_quiet",
			src: `import pytest
def test_x(a, xs):
    with pytest.raises(ValueError) as e:
        if a:
            len = f
        assert len(xs) >= 0
`,
			want: 0,
		},
		{
			name: "expected_error_no_len_bind_reports",
			src: `import pytest
def test_x(a, xs):
    with pytest.raises(ValueError) as e:
        if a:
            other = f
        assert len(xs) >= 0
`,
			want: 1,
		},
		{
			name: "try_import_pytest_stays_known",
			src: `try:
    import pytest
except ImportError:
    pytest = None

def test_x():
    with pytest.raises(ValueError) as e:
        assert len([1]) >= 0
`,
			want: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res := scanReadingFile(t, "test_mod_len.py", tc.src)
			got := 0
			for _, f := range res.Findings {
				if f.RuleID == "T405" {
					got++
				}
			}
			if got != tc.want {
				t.Fatalf("T405 count=%d, want %d (checks=%d findings=%+v)", got, tc.want, len(res.Checks), res.Findings)
			}
			if tc.name == "try_import_pytest_stays_known" && len(res.Checks) == 0 {
				t.Fatalf("expected pytest.raises check to stay recognized")
			}
		})
	}
}
