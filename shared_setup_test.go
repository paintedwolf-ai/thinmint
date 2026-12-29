package main

import (
	"fmt"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// A sibling can run after package setup and before the selected test. Keep
// both findings when its only access is a read.
func TestSharedSetup(t *testing.T) {
	t.Parallel()
	const selected = "target_test.go"
	opts := engine.Options{Paths: []string{selected}, Severity: "low", Workers: 2}
	check := func(t *testing.T, r *engine.Report, unreachable bool) {
		t.Helper()
		if r.Run.Tests != 1 || r.Run.Checks != 1 || len(r.Run.Errors) > 0 {
			t.Fatalf("expected only the selected test and its check: %+v", r.Run)
		}
		rules := rulesFor(r, "TestTarget")
		if slices.Contains(rules, "T409") != unreachable {
			t.Errorf("unreachable=%v, target findings %v", unreachable, rules)
		}
	}
	for _, tc := range []struct{ name, decl, seed, guard, read, write string }{
		{"flag", "var ready bool", "ready=true", "if ready {return}", "_ = ready", "ready=false"},
		{"length", "var jobs []int", "jobs=[]int{1}", "for range jobs {return}", "_ = jobs", "jobs=nil"},
		{"field", "type Config struct{ port int }; var cfg *Config", "cfg=&Config{}; cfg.port=1", "if cfg.port == 1 {return}", "_ = cfg.port", "cfg.port=2"},
		{"method", `var ready bool
func (Meter) inspect(){ _ = ready }
func (Meter) clear(){ ready = false }`, "ready=true", "if ready {return}", "m:=Meter{};m.inspect()", "m:=Meter{};m.clear()"},
		{"alias", "var ids []int", "ids=[]int{1}", "if ids[0] == 1 {return}", "other:=ids;_ = other[0]", "other:=ids;other[0]=2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := func(body string) map[string]string {
				out := map[string]string{
					"go.mod":        "module example.com/setup\n",
					"prod.go":       "package setup\ntype Meter struct{}\nfunc Price(n int) int{return n*2}\n",
					"start_test.go": "package setup\nimport \"testing\"\n" + tc.decl + "\nfunc TestMain(m *testing.M){" + tc.seed + "; m.Run()}\n",
					selected:        "package setup\nimport \"testing\"\nfunc TestTarget(t *testing.T){" + tc.guard + "; if Price(3)!=6 { t.Fatal() }}\n",
				}
				if body != "" {
					out["first_test.go"] = "package setup\nimport \"testing\"\nfunc TestFirst(t *testing.T){" + body + ";if Price(2)!=4 {t.Fatal()}}\nfunc reset(){" + tc.write + "}\n"
				}
				return out
			}
			read, write := files(tc.read), files(tc.write)
			check(t, scanRevisionExact(t, read, read, opts), true)
			check(t, scanRevisionExact(t, write, write, opts), false)
			if tc.name == "flag" {
				shadow := files("ready:=false;_ = ready")
				check(t, scanRevisionExact(t, shadow, shadow, opts), true)
				// An unresolved parameter type leaves registration open.
				for _, changed := range []bool{false, true} {
					sibling := files("")
					body := tc.read
					if changed {
						body = tc.write
					}
					sibling["first_test.go"] = "package setup\nfunc TestFirst(t *Missing){" + body + "}\n"
					check(t, scanRevisionExact(t, sibling, sibling, opts), !changed)
				}
				diff := opts
				diff.Base = "HEAD"
				absent, helper := files(""), files("reset()")
				check(t, scanRevisionExact(t, absent, helper, diff), false)
				check(t, scanRevisionExact(t, helper, absent, diff), true)
				check(t, scanRevisionExact(t, write, read, diff), true)
			}
		})
	}
}

func TestSharedFixtureContents(t *testing.T) {
	t.Parallel()
	for _, give := range []string{"return", "yield"} {
		for _, scope := range []string{"module", "function"} {
			t.Run(scope+"/"+give, func(t *testing.T) {
				t.Parallel()
				checkSharedContents(t, fmt.Sprintf(`import pytest
from calc import double

@pytest.fixture(scope="%s")
def rows():
    %s [1]

def test_before(rows):
    rows.clear()
    assert double(1) == 2

def test_target(rows):
    for row in rows:
        return
    assert double(2) == 4
`, scope, give), scope == "function")
			})
		}
	}
}

func TestSharedHookContents(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, setup, condition string
		idle                   bool
	}{
		{"shared", "pass", "for row in self.rows", false},
		{"nested", "pass", "for row in self.pair[0]", false},
		{"fresh", "self.rows = [3]", "for row in self.rows", true},
		{"scalar", "pass", "if self.count == 1", true},
		{"tuple", "pass", "for row in self.fixed", true},
		{"independent", "pass", "for row in [2]", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			checkSharedContents(t, fmt.Sprintf(`import unittest
from calc import double

class TestRows(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.rows = [1]
        cls.pair = ([2],)
        cls.count = 1
        cls.fixed = (4,)

    def setUp(self):
        %s

    def test_before(self):
        self.rows.clear()
        self.pair[0].clear()
        assert double(1) == 2

    def test_target(self):
        %s:
            return
        assert double(2) == 4
`, tc.setup, tc.condition), tc.idle)
		})
	}
}

func checkSharedContents(t *testing.T, src string, idle bool) {
	t.Helper()
	rep := scanAllRules(t, map[string]string{
		"calc.py":      "def double(x):\n    return x * 2\n",
		"test_calc.py": src,
	})
	checkSetupReach(t, rep, "test_target", idle)
}

func checkSetupReach(t *testing.T, r *engine.Report, target string, unreachable bool) {
	t.Helper()
	if d := requireDiagnostic(t, r, target); d.Checks != 1 || d.Skipped {
		t.Fatalf("target check was lost: %+v", d)
	}
	if rules := rulesFor(r, target); slices.Contains(rules, "T409") != unreachable {
		t.Errorf("%s: unreachable=%v, findings %v", target, unreachable, rules)
	}
}

// Independent modules in one scan use the same global name and different setups.
func TestModuleSetupWrites(t *testing.T) {
	t.Parallel()
	files := map[string]string{"calc.py": "def double(n): return n*2\n"}
	cases := []struct {
		name, hook, action string
		unreachable        bool
	}{
		{"reader", "setup_module", "_ = ready", true},
		{"writer", "setup_module", "global ready\n    ready = False", false},
		{"shadow", "setup_module", "ready = False", true},
		{"reset", "setup_function", "global ready\n    ready = False", true},
	}
	for _, tc := range cases {
		files["test_"+tc.name+".py"] = fmt.Sprintf(`from calc import double
ready = False

def %s():
    global ready
    ready = True

def test_change_%s():
    %s
    assert double(1) == 2

def test_target_%s():
    if ready:
        return
    assert double(2) == 4
`, tc.hook, tc.name, tc.action, tc.name)
	}
	r := scanAllRules(t, files)
	for _, tc := range cases {
		checkSetupReach(t, r, "test_target_"+tc.name, tc.unreachable)
	}
}

func TestSharedProviderGlobals(t *testing.T) {
	t.Parallel()
	const setup = `import pytest
import state
@pytest.fixture(scope="session", autouse=True)
def prepare():
    state.ready = True
`
	const (
		read  = "_ = state.ready"
		write = "state.ready = False"
	)
	for _, tc := range []struct {
		name, where, teardown, provider, class string
		unreachable                            bool
	}{
		{"read", "test_rows.py", read, read, read, true},
		{"teardown", "test_rows.py", write, read, read, false},
		{"provider", "test_rows.py", read, write, read, false},
		{"class", "test_rows.py", read, read, write, false},
		{"outside", "conftest.py", write, read, read, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{"calc.py": "def double(n): return n*2\n", "state.py": "ready = False\n", tc.where: setup}
			files["test_rows.py"] += fmt.Sprintf(`from calc import double
import state
import pytest

def teardown_function():
    %s

@pytest.fixture
def closing():
    yield 1
    %s

@pytest.fixture
def amount(closing):
    return closing

def test_first(amount):
    assert double(amount) == 2

class TestGroup:
    @classmethod
    def teardown_class(cls):
        %s

    def test_in_class(self):
        assert double(1) == 2

def test_target():
    if state.ready:
        return
    assert double(2) == 4
`, tc.teardown, tc.provider, tc.class)
			r := scanAllRules(t, files)
			if r.Run.Tests != 3 {
				t.Fatalf("tests: %+v", r.Run)
			}
			checkSetupReach(t, r, "test_target", tc.unreachable)
		})
	}
}

func TestProviderHandoffValues(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, guard, second string
		always              bool
	}{
		{"split", "flag", "False", false},
		{"same", "flag", "True", true},
		{"dead first", "False", "False", false},
		{"dead last", "True", "False", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{
				"calc.py":  "def double(n): return n*2\n",
				"state.py": "ready = False\n",
				"test_setup.py": fmt.Sprintf(`import pytest
import state
from vendor import flag
from calc import double

@pytest.fixture(autouse=True)
def ready():
    if %s:
        state.ready = True
        yield True
        return
    state.ready = %s
    yield %s

def test_state():
    if state.ready:
        return
    assert double(1) == 2

def test_value(ready):
    if ready:
        return
    assert double(1) == 2

def test_opposite(ready):
    if not ready:
        return
    assert double(1) == 2
`, tc.guard, tc.second, tc.second),
			}
			r := scanAllRules(t, files)
			checkSetupReach(t, r, "test_state", tc.always)
			checkSetupReach(t, r, "test_value", tc.always)
			checkSetupReach(t, r, "test_opposite", tc.guard == "False")
		})
	}
}

func TestProviderCleanupAfterTest(t *testing.T) {
	t.Parallel()
	for _, delivery := range []string{"return", "yield"} {
		for _, condition := range []string{"state.open", "not state.open"} {
			t.Run(delivery+"/"+condition, func(t *testing.T) {
				t.Parallel()
				files := map[string]string{
					"calc.py":  "def double(n): return n*2\n",
					"state.py": "open = False\n",
					"test_db.py": fmt.Sprintf(`import pytest
import state
from calc import double

@pytest.fixture
def connection():
    state.open = True
    yield 1
    state.open = False

@pytest.fixture
def db(connection):
    %s connection

def test_query(db):
    if %s:
        return
    assert double(db) == 2
`, delivery, condition),
				}
				checkSetupReach(t, scanAllRules(t, files), "test_query", condition == "state.open")
			})
		}
	}
}

func TestSharedSetupAlsoRequested(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"_ = state.ready", "state.ready = False"} {
		for _, target := range []string{"", "prepare"} {
			files := map[string]string{
				"calc.py":  "def double(n): return n*2\n",
				"state.py": "ready = False\n",
				"test_rows.py": fmt.Sprintf(`import pytest
import state
from calc import double

@pytest.fixture(scope="module", autouse=True)
def prepare():
    state.ready = True

def test_first(prepare):
    %s
    assert double(1) == 2

def test_target(%s):
    if state.ready:
        return
    assert double(2) == 4
`, action, target),
			}
			t.Run(action+"/"+target, func(t *testing.T) {
				t.Parallel()
				checkSetupReach(t, scanAllRules(t, files), "test_target", action == "_ = state.ready")
			})
		}
	}
}

func TestSharedParameterLifetime(t *testing.T) {
	t.Parallel()
	const source = `import pytest
import state
from calc import double

def setup_module():
    global seed
    seed = 1

@pytest.fixture(scope="%s", autouse=%s)
def prepare():
    state.ready = True
    return seed

@pytest.fixture
def relay(prepare):
    return prepare

@pytest.fixture(autouse=True)
def reset():
    %s

def test_first(prepare):
    assert double(prepare) == 2

def test_middle(%s):
    %s
    assert double(1) == 2

def test_target(%s):
    if %sstate.ready:
        return
    assert double(2) == 4
`
	const read, write = "_ = state.ready", "state.ready = False"
	const rebind = "global state; from settings import other; state = other"
	for _, tc := range []struct {
		name, scope, automatic, reset, middle, access, target string
		unreachable                                           bool
	}{
		{"shared reader", "module", "False", "pass", "prepare", read, "prepare", true},
		{"shared writer", "module", "False", "pass", "prepare", write, "prepare", false},
		{"intervening writer", "module", "False", "pass", "", write, "relay", false},
		{"intervening reader", "module", "False", "pass", "", read, "relay", true},
		{"reset after setup", "module", "False", write, "", read, "prepare", false},
		{"reset via alias", "module", "False", "alias = state; alias.ready = False", "", read, "prepare", false},
		{"reset after mutation", "module", "False", write, "", "from settings import mutate; mutate(state)", "prepare", false},
		{"reset after rebinding", "module", "False", write, "", rebind, "prepare", false},
		{"reset after dependency", "module", "False", write, "", read, "relay", false},
		{"reset after automatic setup", "module", "True", write, "", read, "prepare", false},
		{"reset before setup", "function", "False", write, "", read, "prepare", true},
		{"fresh setup", "function", "False", "pass", "prepare", write, "prepare", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{
				"state.py": "ready = False\n",
				"calc.py":  "def double(n): return n*2\n",
				"test_setup.py": fmt.Sprintf(source, tc.scope, tc.automatic, tc.reset,
					tc.middle, tc.access, tc.target, ""),
			}
			checkSetupReach(t, scanAllRules(t, files), "test_target", tc.unreachable)
			if tc.reset != "pass" {
				files["test_setup.py"] = fmt.Sprintf(source, tc.scope, tc.automatic, tc.reset,
					tc.middle, tc.access, tc.target, "not ")
				checkSetupReach(t, scanAllRules(t, files), "test_target", tc.access != rebind && !tc.unreachable)
			}
		})
	}
}

func TestProviderLiveContents(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, setup, params, body, read string
		idle                            bool
	}{
		{"direct", "box[0] = False", "box", "pass", "box", false},
		{"saved", "saved = box\n    saved[0] = False", "later", "pass", "later", false},
		{"rebound", "box = [False]", "later", "pass", "later", true},
		{"independent", "box[0] = False", "other", "pass", "other", true},
		{"after binding", "pass", "prepare, box", "prepare[0] = False", "box", false},
		{"conditional", "if flag: box[0] = False", "box", "pass", "box", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			const path = "test_rows.py"
			files := map[string]string{
				"calc.py": "def double(n): return n * 2\n",
				path: fmt.Sprintf(`import pytest
from calc import double
from options import flag

@pytest.fixture
def box():
    return [True]

@pytest.fixture
def other():
    return [True]

@pytest.fixture(autouse=True)
def prepare(box):
    %s
    yield box

@pytest.fixture
def later(prepare, box):
    return box

def test_target(%s):
    %s
    if %s[0]: return
    assert double(3) == 6
`, tc.setup, tc.params, tc.body, tc.read),
			}
			g := lowerForExits(t, path, files)
			var checked, bypass bool
			for _, p := range g.Paths {
				checked = checked || len(p.Checks) != 0
				bypass = bypass || len(p.Checks) == 0
			}
			if checked == tc.idle || bypass != (tc.idle || tc.name == "conditional") {
				t.Fatalf("checked path %t, bypass %t", checked, bypass)
			}
			checkSetupReach(t, scanAllRules(t, files), "test_target", tc.idle)
		})
	}
}

func TestProviderCleanupSeesSameContents(t *testing.T) {
	t.Parallel()
	const path = "test_rows.py"
	g := lowerForExits(t, path, map[string]string{path: `import pytest

@pytest.fixture
def box():
    saved = [True]
    yield saved
    if saved[0]: return
    assert saved == [False]

@pytest.fixture(autouse=True)
def prepare(box):
    box[0] = False

def test_target(box):
    if box[0]: return
    assert box == [False]
`})
	if len(g.Checks) != 2 || len(g.Paths) == 0 {
		t.Fatalf("checks %d, paths %d", len(g.Checks), len(g.Paths))
	}
	for _, p := range g.Paths {
		if len(p.Checks) != 2 || p.Checks[0].Line <= p.Checks[1].Line {
			t.Fatal("expected both the test check and then the provider cleanup check")
		}
	}
}
