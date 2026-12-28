package conformance_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestProviderActivationPerRow(t *testing.T) {
	for _, tc := range []struct{ name, automatic, mark string }{
		{"automatic", "True", ""},
		{"named", "False", "@pytest.mark.usefixtures('db')"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := readCore(python(fmt.Sprintf(`import pytest

@pytest.fixture(autouse=True)
def relay(db):
    assert db.ready
    return db

@pytest.fixture(autouse=%s)
def db():
    handle = connect()
    assert handle.connected
    yield handle
    assert handle.closed

%s
@pytest.mark.parametrize("n", [1, 2])
def test_query(n, db, relay):
    assert db == relay
`, tc.automatic, tc.mark)))
			if err != nil {
				t.Fatal(err)
			}
			if got := len(r.all()); got != 2 {
				t.Fatalf("got %d tests, want both rows", got)
			}
			for _, x := range r.all() {
				if len(x.Checks) != 4 {
					t.Fatalf("%s: want one setup, relay, check and cleanup, got %d checks", x.Name, len(x.Checks))
				}
				for i, line := range []int{11, 5, 18, 13} {
					if got := x.Checks[i].Line; got != line {
						t.Errorf("%s: check %d at line %d, want %d", x.Name, i, got, line)
					}
				}
				if args := x.Checks[2].Operands; len(args) != 2 || args[0] == nil || args[0] != args[1] {
					t.Errorf("%s: relay and parameter should supply the same handle", x.Name)
				}
			}
		})
	}
}

func TestProviderOverrideUsesOuterDeclaration(t *testing.T) {
	x := lowered(t, map[string]string{
		"conftest.py": `import pytest

@pytest.fixture
def token():
    value = make()
    assert value.valid
    return value
`,
		"test_auth.py": `import pytest

@pytest.fixture(autouse=True)
def token(token):
    assert token.current
    return token

def test_token(token):
    assert token.enabled
`,
	})
	if len(x.Checks) != 3 || x.Checks[0].Path != "conftest.py" || x.Checks[1].Line != 5 || x.Checks[2].Line != 9 {
		t.Errorf("expected one outer check, then the override and the test: %v", x.Checks)
	}
}

func TestProviderNamedAfterAutomaticDependency(t *testing.T) {
	x := lowered(t, python(`import pytest

@pytest.fixture
def db():
    handle = connect()
    assert handle.ready
    yield handle
    assert handle.closed

@pytest.fixture(autouse=True)
def prepare(db):
    assert db.visible

@pytest.mark.usefixtures("db")
def test_read():
    assert read()
`))
	if len(x.Checks) != 4 || x.Checks[0].Line != 6 || x.Checks[1].Line != 12 || x.Checks[2].Line != 16 || x.Checks[3].Line != 8 {
		t.Errorf("want one setup and one cleanup around the automatic consumer and test: %v", x.Checks)
	}
}

func TestProviderWithConditionalCleanup(t *testing.T) {
	for _, cleanup := range []string{"", "        assert closed()\n"} {
		x := lowered(t, python(`import pytest
from vendor import flag

@pytest.fixture
def size():
    if flag:
        yield 1
`+cleanup+`        return
    yield 2

@pytest.mark.usefixtures("size")
def test_size(size):
    assert size == 1
`))
		open := slices.ContainsFunc(x.Unknowns, func(u *graph.Unknown) bool { return u.Extent == graph.DeclarationExtent })
		if cleanup == "" {
			if open || len(x.Checks) != 1 {
				t.Fatalf("expected one test check after the handoffs joined: %v, %v", x.Checks, x.Reasons)
			}
		} else if !open || len(x.Checks) != 2 || x.Checks[0].Line <= x.Checks[1].Line {
			t.Fatalf("expected an unsettled handoff with cleanup after the test: %v, %v", x.Checks, x.Reasons)
		}
	}
}

func TestProviderHandoffRequiresReachableSite(t *testing.T) {
	for _, body := range []string{"    yield 1", "    if flag:\n        yield 1\n        return\n    yield 2"} {
		for _, stop := range []string{"False", "True"} {
			x := lowered(t, python(fmt.Sprintf(`import pytest
from vendor import flag

@pytest.fixture
def size():
    if %s:
        raise ValueError()
%s

def test_size(size):
    assert size
`, stop, body)))
			// The setup guard can itself be a check. Follow only the test assertion.
			at := slices.IndexFunc(x.Checks, func(c *graph.Check) bool { return c.Line == x.Line+1 })
			if at < 0 {
				t.Fatalf("missing test assertion at line %d", x.Line+1)
			}
			reached := slices.ContainsFunc(x.Paths, func(p *graph.Path) bool { return slices.Contains(p.Checks, x.Checks[at]) })
			if reached != (stop == "False") {
				t.Errorf("stop %s, body %q, reached check %t", stop, body, reached)
			}
		}
	}
}

func TestProviderActivationBindsDistinctRowValues(t *testing.T) {
	t.Parallel()
	r, err := readCore(python(`import pytest

@pytest.fixture
def db():
    handle = connect()
    assert handle.connected
    return handle

@pytest.mark.parametrize("n", [1, 2])
def test_query(n, db):
    assert db.ready
    assert n > 0
`))
	if err != nil {
		t.Fatal(err)
	}
	all := r.all()
	if len(all) != 2 {
		t.Fatalf("got %d rows, want 2", len(all))
	}
	seen := map[string]bool{}
	for _, x := range all {
		if len(x.Checks) != 3 {
			t.Fatalf("%s: got %d checks, want 3", x.Name, len(x.Checks))
		}
		paramVal := x.Checks[2].Operands[0]
		if paramVal == nil || paramVal.Unknown || paramVal.Raw == "" {
			t.Fatalf("%s: missing bound row parameter value: %+v", x.Name, paramVal)
		}
		seen[paramVal.Raw] = true
	}
	if !seen["1"] || !seen["2"] || len(seen) != 2 {
		t.Fatalf("bound row values = %v, want {1, 2}", seen)
	}
}
