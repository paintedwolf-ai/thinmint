package conformance_test

import (
	"fmt"
	"testing"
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
