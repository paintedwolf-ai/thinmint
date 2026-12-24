package engine

import (
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	graphlower "github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func TestProductionAssertionBoundary(t *testing.T) {
	var src []query.Source
	for _, path := range []string{"../../rules", "../../predicates"} {
		modules, err := query.LoadModules(filepath.FromSlash(path))
		if err != nil {
			t.Fatal(err)
		}
		src = append(src, modules...)
	}
	plan, err := query.Compile(src, Registry())
	if err != nil {
		t.Fatal(err)
	}

	runCase := func(t *testing.T, files map[string]string) (*graph.Test, []string) {
		t.Helper()
		var trees []*syntax.Tree
		selected := map[string]bool{}
		tracked := map[string]bool{}
		for _, path := range slices.Sorted(maps.Keys(files)) {
			selected[path] = true
			tracked[path] = true
			surface, ok := language.ForPath(path)
			if !ok {
				continue
			}
			tree, err := syntax.Parse(path, surface, []byte(files[path]))
			if err != nil {
				t.Fatal(err)
			}
			trees = append(trees, tree)
		}
		set := frameworks.Builtin()
		program := resolve.New(trees, nil, set, nil)
		l := graphlower.New(program, set, nil)
		var target *graph.Test
		r := &Report{
			baseFindingIDs: map[string]bool{},
			unprovenNew:    map[string]bool{},
			Run: Run{
				Schema:          "thinmint.report/v1",
				Version:         Version,
				OperatorVersion: "1",
				Catalog:         plan.Digest,
				Unknowns:        UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}},
				Before:          map[string]int{},
				After:           map[string]int{},
				Languages:       map[string]int{},
			},
			Groups: []*Group{},
		}
		current := &snapshot{selected: selected, tracked: tracked}
		for _, tree := range trees {
			tests, _, err := l.File(tree)
			if err != nil {
				t.Fatal(err)
			}
			if len(tests) == 0 {
				continue
			}
			if target == nil {
				target = tests[0]
			}
			r.analyze(plan, Options{Severity: "low"}, current, nil, tests, nil, nil, nil, false)
		}
		if target == nil {
			t.Fatal("expected a lowered test")
		}
		var ruleIDs []string
		for _, g := range r.Groups {
			for _, f := range g.Findings {
				ruleIDs = append(ruleIDs, f.Rule.ID)
			}
		}
		slices.Sort(ruleIDs)
		ruleIDs = slices.Compact(ruleIDs)
		return target, ruleIDs
	}

	cases := []struct {
		name           string
		files          map[string]string
		wantChecks     int
		wantRule       string
		forbidRule     string
		wantCheckPaths []string
	}{
		{
			name: "a1_explicit_false_guard_in_production_does_not_suppress_T702",
			files: map[string]string{
				"app.py":            "class Config:\n    def __init__(self, cert=None):\n        self.cert = cert\n    def load(self):\n        if False:\n            assert self.cert\n",
				"tests/test_app.py": "from app import Config\n\ndef test_cfg():\n    Config().load()\n",
			},
			wantChecks: 0,
			wantRule:   "T702",
			forbidRule: "T622",
		},
		{
			name: "a2_property_guard_in_production_reports_T702_not_T622",
			files: map[string]string{
				"app.py":            "class Config:\n    def __init__(self, cert=None):\n        self.cert = cert\n    @property\n    def is_ssl(self) -> bool:\n        return bool(self.cert)\n    def load(self):\n        if self.is_ssl:\n            assert self.cert\n",
				"tests/test_app.py": "from app import Config\n\ndef test_cfg():\n    Config().load()\n",
			},
			wantChecks: 0,
			wantRule:   "T702",
			forbidRule: "T622",
		},
		{
			name: "a3_property_guard_in_production_with_genuine_test_assert_clears",
			files: map[string]string{
				"app.py":            "class Config:\n    def __init__(self, cert=None):\n        self.cert = cert\n    @property\n    def is_ssl(self) -> bool:\n        return bool(self.cert)\n    def load(self):\n        if self.is_ssl:\n            assert self.cert\n",
				"tests/test_app.py": "from app import Config\n\ndef test_cfg():\n    c = Config()\n    c.load()\n    assert c.cert is None\n",
			},
			wantChecks:     1,
			forbidRule:     "T702",
			wantCheckPaths: []string{"tests/test_app.py"},
		},
		{
			name: "b1_unconditional_production_assert_does_not_suppress_T702",
			files: map[string]string{
				"app.py":            "class Config:\n    def __init__(self):\n        self.loaded = False\n    def load(self):\n        assert not self.loaded\n        self.loaded = True\n",
				"tests/test_app.py": "from app import Config\n\ndef test_load():\n    c = Config()\n    c.load()\n",
			},
			wantChecks: 0,
			wantRule:   "T702",
		},
		{
			name: "b2_no_production_assert_and_no_test_assert_reports_T702",
			files: map[string]string{
				"app.py":            "class Config:\n    def __init__(self):\n        self.loaded = False\n    def load(self):\n        self.loaded = True\n",
				"tests/test_app.py": "from app import Config\n\ndef test_load():\n    c = Config()\n    c.load()\n",
			},
			wantChecks: 0,
			wantRule:   "T702",
		},
		{
			name: "b3_genuine_test_assertion_clears",
			files: map[string]string{
				"app.py":            "class Config:\n    def __init__(self):\n        self.loaded = False\n    def load(self):\n        self.loaded = True\n",
				"tests/test_app.py": "from app import Config\n\ndef test_load():\n    c = Config()\n    c.load()\n    assert c.loaded\n",
			},
			wantChecks:     1,
			forbidRule:     "T702",
			wantCheckPaths: []string{"tests/test_app.py"},
		},
		{
			name: "c1_helper_in_test_file_clears",
			files: map[string]string{
				"app.py":            "class Config:\n    def __init__(self):\n        self.loaded = False\n    def load(self):\n        self.loaded = True\n",
				"tests/test_app.py": "from app import Config\n\ndef check_loaded(c):\n    assert c.loaded\n\ndef test_load():\n    c = Config()\n    c.load()\n    check_loaded(c)\n",
			},
			wantChecks:     1,
			forbidRule:     "T702",
			wantCheckPaths: []string{"tests/test_app.py"},
		},
		{
			name: "expected_failure_from_production_assert_preserves_failure_effect",
			files: map[string]string{
				"app.py":            "def must_be_positive(x):\n    assert x > 0\n",
				"tests/test_app.py": "import pytest\nfrom app import must_be_positive\n\ndef test_negative():\n    with pytest.raises(AssertionError):\n        must_be_positive(-1)\n",
			},
			wantChecks:     1,
			forbidRule:     "T702",
			wantCheckPaths: []string{"tests/test_app.py"},
		},
		{
			name: "production_with_assert_and_test_callback_preserves_callback_check_only",
			files: map[string]string{
				"app.py":            "class Runner:\n    def __init__(self):\n        self.ready = True\n    def run(self, cb):\n        assert self.ready\n        cb(self)\n",
				"tests/test_app.py": "from app import Runner\n\ndef verify(r):\n    assert r.ready\n\ndef test_callback():\n    Runner().run(verify)\n",
			},
			wantChecks:     1,
			forbidRule:     "T702",
			wantCheckPaths: []string{"tests/test_app.py"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tst, rules := runCase(t, tc.files)
			if len(tst.Checks) != tc.wantChecks {
				t.Fatalf("got %d checks (%+v), want %d; rules=%v", len(tst.Checks), tst.Checks, tc.wantChecks, rules)
			}
			for i, wantPath := range tc.wantCheckPaths {
				if tst.Checks[i].Span.Path != wantPath {
					t.Errorf("check[%d].Span.Path = %q, want %q", i, tst.Checks[i].Span.Path, wantPath)
				}
			}
			if tc.wantRule != "" && !slices.Contains(rules, tc.wantRule) {
				t.Errorf("rules = %v, want %s", rules, tc.wantRule)
			}
			if tc.forbidRule != "" && slices.Contains(rules, tc.forbidRule) {
				t.Errorf("rules = %v, must not contain %s", rules, tc.forbidRule)
			}
		})
	}

	t.Run("production_assert_false_before_test_callback_stops_control_flow", func(t *testing.T) {
		tst, _ := runCase(t, map[string]string{
			"app.py":            "def run(cb):\n    assert False\n    cb()\n",
			"tests/test_app.py": "import pytest\nfrom app import run\n\ndef verify():\n    assert 1 == 1\n\ndef test_blocked_callback():\n    with pytest.raises(AssertionError):\n        run(verify)\n",
		})
		// Production assert False must not be recorded as a check, and must kill
		// control flow so verify() never runs on a modeled path (staying unknown
		// because it was passed as an argument).
		var sawThrows, sawBlockedCallback bool
		for _, c := range tst.Checks {
			if c.Span.Path == "app.py" {
				t.Fatalf("unexpected production check recorded: %+v", c)
			}
			reached, known := tst.OnModeledPath(c)
			if c.Kind == "throws" && reached && known {
				sawThrows = true
			}
			if c.Span.Path == "tests/test_app.py" && c.Kind != "throws" && !reached && !known {
				sawBlockedCallback = true
			}
		}
		if !sawThrows || !sawBlockedCallback {
			t.Fatalf("expected reachable pytest.raises (%v) and unreached passed callback (%v); checks=%+v", sawThrows, sawBlockedCallback, tst.Checks)
		}
	})

	t.Run("production_assert_false_blocks_direct_followup_check", func(t *testing.T) {
		tst, _ := runCase(t, map[string]string{
			"app.py":            "def fail_fast():\n    assert False\n",
			"tests/test_app.py": "import pytest\nfrom app import fail_fast\n\ndef test_blocked_direct():\n    with pytest.raises(AssertionError):\n        fail_fast()\n        assert 2 == 2\n",
		})
		var sawThrows, sawUnreachableDirect bool
		for _, c := range tst.Checks {
			if c.Span.Path == "app.py" {
				t.Fatalf("unexpected production check recorded: %+v", c)
			}
			reached, known := tst.OnModeledPath(c)
			if c.Kind == "throws" && reached && known {
				sawThrows = true
			}
			if c.Span.Path == "tests/test_app.py" && c.Kind != "throws" && !reached && known {
				sawUnreachableDirect = true
			}
		}
		if !sawThrows || !sawUnreachableDirect {
			t.Fatalf("expected reachable pytest.raises (%v) and known-unreachable direct check (%v); checks=%+v", sawThrows, sawUnreachableDirect, tst.Checks)
		}
	})
}
