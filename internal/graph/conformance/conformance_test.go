package conformance_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/conformance"
	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestConformanceAllSurfacesAndCapabilities(t *testing.T) {
	rep := conformance.Run(fw.Builtin())
	if len(rep.Surfaces) != 13 {
		t.Fatalf("expected 13 registered surfaces, got %d", len(rep.Surfaces))
	}
	if len(rep.Capabilities) < 20 {
		t.Fatalf("expected >= 20 shared capabilities, got %d", len(rep.Capabilities))
	}
	wantCells := len(rep.Surfaces) * len(rep.Capabilities)
	if len(rep.Results) != wantCells {
		t.Fatalf("expected %d conformance results, got %d", wantCells, len(rep.Results))
	}

	// Verify every surface agrees with conformance results and carries non-empty
	// reasons for every unsupported cell.
	byKey := make(map[graph.ConformanceKey]graph.CapabilityStatus, len(rep.Results))
	for _, r := range rep.Results {
		byKey[graph.ConformanceKey{Capability: r.Capability, Surface: r.Surface}] = r.Status
		if !r.Status.Supported && strings.TrimSpace(r.Status.Reason) == "" {
			t.Errorf("unsupported cell (%s, %s) has empty reason", r.Capability, r.Surface)
		}
	}
	for _, s := range rep.Surfaces {
		for _, c := range rep.Capabilities {
			got := s.Capabilities[c.ID]
			want := byKey[graph.ConformanceKey{Capability: c.ID, Surface: s.Name}]
			if got != want {
				t.Errorf("surface %s capability %s mismatch: SurfacesWith=%+v vs Conformance=%+v", s.Name, c.ID, got, want)
			}
		}
	}

	// Verify Rust attribute-form expected_failures is supported via conformance.
	if st := byKey[graph.ConformanceKey{Capability: "expected_failures", Surface: "rs"}]; !st.Supported {
		t.Errorf("expected Rust expected_failures (attribute form #[should_panic]) to pass conformance, got %+v", st)
	}

	// Verify nullable_lookups is supported only on surfaces with registered lookup
	// contracts (py, js, ts, tsx) and explicitly unsupported on the remaining 9.
	for _, surf := range []string{"py", "js", "ts", "tsx"} {
		if st := byKey[graph.ConformanceKey{Capability: "nullable_lookups", Surface: surf}]; !st.Supported {
			t.Errorf("expected nullable_lookups supported on %s, got %+v", surf, st)
		}
	}
	for _, surf := range []string{"go", "rs", "java", "kt", "cs", "rb", "php", "swift", "cpp"} {
		st := byKey[graph.ConformanceKey{Capability: "nullable_lookups", Surface: surf}]
		if st.Supported || strings.TrimSpace(st.Reason) == "" {
			t.Errorf("expected nullable_lookups explicitly unsupported with reason on %s, got %+v", surf, st)
		}
	}
}

func TestConformanceDetectsDroppedCapability(t *testing.T) {
	// Breaking a positive fixture (simulating an adapter losing region/exit lowering)
	// must flip the cell to unsupported with the failing fixture path as the reason.
	brokenPositive := graph.ConformanceCell{
		Path:     "regions_test.py",
		Positive: "def test_r():\n    assert f(1) == 3\n", // no branch/exit!
		Control:  "def test_r():\n    assert f(1) == 3\n",
	}
	st := graph.EvaluateConformanceCell("regions_and_exits", brokenPositive, fw.Builtin())
	if st.Supported {
		t.Fatalf("broken positive fixture must flip cell to unsupported")
	}
	if !strings.Contains(st.Reason, "regions_test.py") {
		t.Errorf("unsupported reason %q must cite failing fixture path", st.Reason)
	}

	// Letting the control falsely pass must also flip the cell to unsupported.
	brokenControl := graph.ConformanceCell{
		Path:     "regions_ctrl.py",
		Positive: "def test_r(flag):\n    if flag:\n        return\n    assert f(1) == 3\n",
		Control:  "def test_r(flag):\n    if flag:\n        return\n    assert f(1) == 3\n",
	}
	stCtrl := graph.EvaluateConformanceCell("regions_and_exits", brokenControl, fw.Builtin())
	if stCtrl.Supported {
		t.Fatalf("passing control fixture must flip cell to unsupported")
	}
	if !strings.Contains(stCtrl.Reason, "regions_ctrl.py") {
		t.Errorf("unsupported reason %q must cite failing control fixture path", stCtrl.Reason)
	}

	// A control fixture with a missing declaration (0 tests discovered) must NOT
	// pass merely because !verify(ctrl) holds.
	missingDeclCtrl := graph.ConformanceCell{
		Path:     "missing_decl.py",
		Positive: "def test_r(flag):\n    if flag:\n        return\n    assert f(1) == 3\n",
		Control:  "def helper_not_a_test():\n    return 1\n",
	}
	stMissing := graph.EvaluateConformanceCell("regions_and_exits", missingDeclCtrl, fw.Builtin())
	if stMissing.Supported {
		t.Fatalf("control with missing test declaration must NOT pass conformance")
	}
	if !strings.Contains(stMissing.Reason, "missing_decl.py") {
		t.Errorf("unsupported reason %q must cite missing-declaration control path", stMissing.Reason)
	}

	// A control fixture with a lost check (test discovered but check dropped)
	// must NOT pass size_projections conformance.
	lostCheckCtrl := graph.ConformanceCell{
		Path:     "lost_check.py",
		Positive: "def test_p():\n    xs = [1, 2]\n    assert len(xs) == 2\n",
		Control:  "def test_p():\n    xs = [1, 2]\n    custom(xs)\n",
	}
	stLost := graph.EvaluateConformanceCell("size_projections", lostCheckCtrl, fw.Builtin())
	if stLost.Supported {
		t.Fatalf("control with lost check must NOT pass conformance")
	}
	if !strings.Contains(stLost.Reason, "lost_check.py") {
		t.Errorf("unsupported reason %q must cite lost-check control path", stLost.Reason)
	}

	// Dropping the branch region (leaving only a straight-line return) must flip
	// regions_and_exits from supported to unsupported.
	droppedRegion := graph.ConformanceCell{
		Path:     "dropped_region.py",
		Positive: "def test_r():\n    return\n    assert f(1) == 3\n",
		Control:  "def test_r():\n    assert f(1) == 3\n",
	}
	stRegion := graph.EvaluateConformanceCell("regions_and_exits", droppedRegion, fw.Builtin())
	if stRegion.Supported {
		t.Fatalf("dropping branch region must flip regions_and_exits cell to unsupported")
	}

	// Dropping the f -> g result_consumer flow edge (y = g(0) instead of y = g(x))
	// while keeping g(...) == 3 must flip value_flow from supported to unsupported.
	droppedFlow := graph.ConformanceCell{
		Path:     "dropped_flow.py",
		Positive: "def test_flow():\n    x = f(1)\n    y = g(0)\n    assert y == 3\n",
		Control:  "def test_flow():\n    x = f(1)\n    y = g(x)\n    y = 3\n    assert y == 3\n",
	}
	stFlow := graph.EvaluateConformanceCell("value_flow", droppedFlow, fw.Builtin())
	if stFlow.Supported {
		t.Fatalf("dropping f->g result_consumer flow edge must flip value_flow cell to unsupported")
	}
}

func TestValueFlowAliasIdentitySeparateFromEdges(t *testing.T) {
	// Local alias identity (y = x) resolves the check operand directly to f(1)
	// without emitting a separate result_consumer edge between two calls.
	tests := lowerSingleFixture(t, "test_alias.py", "def test_alias():\n    x = f(1)\n    y = x\n    assert y == 3\n")
	if len(tests) != 1 || len(tests[0].Checks) != 1 {
		t.Fatalf("expected 1 test with 1 check, got tests=%d", len(tests))
	}
	c := tests[0].Checks[0]
	if c.Kind != "equal" || len(c.Operands) < 2 || c.Operands[0].Name != "f" || c.Operands[1].Raw != "3" {
		t.Fatalf("expected alias y=x to bind check operand directly to f(1) == 3, got %+v", c)
	}
	for _, e := range tests[0].Flows {
		if e.Kind == "result_consumer" && e.To == c.Operands[0] {
			t.Errorf("unexpected result_consumer edge into direct alias operand: %+v", e)
		}
	}
}

func TestNoHandDeclaredAdapterCapabilities(t *testing.T) {
	forbidden := map[string]bool{
		"capabilities":     true,
		"receiverMethods":  true,
		"expectedFailures": true,
		"settlement":       true,
	}
	matches, err := filepath.Glob(filepath.Join("..", "adapter_*.go"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) == 0 {
		t.Fatal("expected adapter_*.go files in internal/graph")
	}
	fset := token.NewFileSet()
	for _, path := range matches {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			kv, ok := n.(*ast.KeyValueExpr)
			if !ok {
				return true
			}
			if id, ok := kv.Key.(*ast.Ident); ok && forbidden[id.Name] {
				t.Errorf("%s: hand-declared adapter capability field %q is forbidden; derive from conformance suite", filepath.Base(path), id.Name)
			}
			return true
		})
	}
}

func scanProbe(t *testing.T, rulesYAML string, files map[string]string) *engine.Report {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
		{"add", "."},
		{"commit", "-q", "-m", "fixture"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	ruleFile := filepath.Join(t.TempDir(), "probe.yaml")
	if err := os.WriteFile(ruleFile, []byte(rulesYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	src, err := query.Load(ruleFile)
	if err != nil {
		t.Fatalf("load probe rules: %v", err)
	}
	plan, err := query.Compile(src, engine.Registry())
	if err != nil {
		t.Fatalf("compile probe rules: %v", err)
	}
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	rep, err := engine.Scan(plan, engine.Options{Diagnostics: true, Severity: "low", Workers: 1})
	if err != nil {
		t.Fatalf("scan probe: %v", err)
	}
	return rep
}

func hasProbeRule(rep *engine.Report, id string) bool {
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == id {
				return true
			}
		}
	}
	return false
}

func TestProjectionConformanceWithNegation(t *testing.T) {
	// Probe both positive and negated size(Value) on check subjects.
	sizeProbe := `schema: thinmint.rules/v1
rules:
- id: P_SIZE
  title: Positive size projection
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      fact: [size, c.subject]
  witness: paired_slice
  risk: Probe positive size.
  advice: Probe only.
- id: P_NOT_SIZE
  title: Negated size projection
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      not:
        fact: [size, c.subject]
  witness: paired_slice
  risk: Probe negated size.
  advice: Probe only.
`
	sizeCases := []struct {
		name    string
		files   map[string]string
		wantPos bool
		wantNeg bool
	}{
		{
			name:    "py standard len(xs) is size",
			files:   map[string]string{"test_size.py": "def test_s():\n    xs = [1, 2]\n    assert len(xs) == 2\n"},
			wantPos: true,
			wantNeg: false,
		},
		{
			name:    "py same-spelling user Box.len() is not size",
			files:   map[string]string{"test_size.py": "class Box:\n    def len(self):\n        return 2\ndef test_s():\n    b = Box()\n    assert b.len() == 2\n"},
			wantPos: false,
			wantNeg: true,
		},
		{
			name:    "go standard len(xs) is size",
			files:   map[string]string{"size_test.go": "package p\nimport \"testing\"\nfunc TestS(t *testing.T) {\n\txs := []int{1, 2}\n\tif len(xs) != 2 {\n\t\tt.Errorf(\"bad\")\n\t}\n}\n"},
			wantPos: true,
			wantNeg: false,
		},
		{
			name:    "go unrelated custom(xs) is not size",
			files:   map[string]string{"size_test.go": "package p\nimport \"testing\"\nfunc TestS(t *testing.T) {\n\txs := []int{1, 2}\n\tif custom(xs) != 2 {\n\t\tt.Errorf(\"bad\")\n\t}\n}\n"},
			wantPos: false,
			wantNeg: true,
		},
		{
			name:    "js proven array xs.length is size",
			files:   map[string]string{"size.test.js": "test(\"s\", () => { const xs = [1, 2]; expect(xs.length).toBe(2) })\n"},
			wantPos: true,
			wantNeg: false,
		},
		{
			name:    "js same-spelling user Box.length() call is not size",
			files:   map[string]string{"size.test.js": "class Box { length() { return 2 } }\ntest(\"s\", () => { const b = new Box(); expect(b.length()).toBe(2) })\n"},
			wantPos: false,
			wantNeg: true,
		},
		{
			name:    "rs proven vec xs.len() is size",
			files:   map[string]string{"size_test.rs": "#[test]\nfn test_s() {\n    let xs: Vec<i32> = load_cases();\n    assert_eq!(xs.len(), 2);\n}\n"},
			wantPos: true,
			wantNeg: false,
		},
	}
	for _, tc := range sizeCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := scanProbe(t, sizeProbe, tc.files)
			if got := hasProbeRule(rep, "P_SIZE"); got != tc.wantPos {
				t.Errorf("P_SIZE = %v, want %v", got, tc.wantPos)
			}
			if got := hasProbeRule(rep, "P_NOT_SIZE"); got != tc.wantNeg {
				t.Errorf("P_NOT_SIZE = %v, want %v", got, tc.wantNeg)
			}
		})
	}

	// Probe nullable_lookup positive vs unrelated method vs negated.
	lookupProbe := `schema: thinmint.rules/v1
rules:
- id: P_LOOKUP
  title: Positive nullable_lookup
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      fact: [nullable_lookup, c.subject]
  witness: paired_slice
  risk: Probe positive nullable_lookup.
  advice: Probe only.
- id: P_NOT_LOOKUP
  title: Negated nullable_lookup
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      not:
        fact: [nullable_lookup, c.subject]
  witness: paired_slice
  risk: Probe negated nullable_lookup.
  advice: Probe only.
`
	t.Run("py dict.get nullable_lookup vs same-spelling user Store.get", func(t *testing.T) {
		pos := scanProbe(t, lookupProbe, map[string]string{
			"test_lookup.py": "def test_l():\n    m = {}\n    assert m.get('k') == 1\n",
		})
		if !hasProbeRule(pos, "P_LOOKUP") || hasProbeRule(pos, "P_NOT_LOOKUP") {
			t.Errorf("expected m.get('k') to satisfy P_LOOKUP only, got pos=%v neg=%v", hasProbeRule(pos, "P_LOOKUP"), hasProbeRule(pos, "P_NOT_LOOKUP"))
		}
		sameSpelling := scanProbe(t, lookupProbe, map[string]string{
			"test_lookup.py": "class Store:\n    def get(self, k):\n        return 1\ndef test_l():\n    s = Store()\n    assert s.get('k') == 1\n",
		})
		if hasProbeRule(sameSpelling, "P_LOOKUP") || !hasProbeRule(sameSpelling, "P_NOT_LOOKUP") {
			t.Errorf("expected user Store.get('k') (same spelling) to satisfy P_NOT_LOOKUP only, got pos=%v neg=%v",
				hasProbeRule(sameSpelling, "P_LOOKUP"), hasProbeRule(sameSpelling, "P_NOT_LOOKUP"))
		}
	})

	t.Run("js document.querySelector nullable_lookup vs same-spelling user Store.querySelector", func(t *testing.T) {
		pos := scanProbe(t, lookupProbe, map[string]string{
			"lookup.test.js": "test('l', () => { expect(document.querySelector('.item')).toBe(1) })\n",
		})
		if !hasProbeRule(pos, "P_LOOKUP") || hasProbeRule(pos, "P_NOT_LOOKUP") {
			t.Errorf("expected document.querySelector to satisfy P_LOOKUP only, got pos=%v neg=%v", hasProbeRule(pos, "P_LOOKUP"), hasProbeRule(pos, "P_NOT_LOOKUP"))
		}
		sameSpelling := scanProbe(t, lookupProbe, map[string]string{
			"lookup.test.js": "class Store { querySelector(k) { return 1 } }\ntest('l', () => { const s = new Store(); expect(s.querySelector('.item')).toBe(1) })\n",
		})
		if hasProbeRule(sameSpelling, "P_LOOKUP") || !hasProbeRule(sameSpelling, "P_NOT_LOOKUP") {
			t.Errorf("expected user Store.querySelector (same spelling) to satisfy P_NOT_LOOKUP only, got pos=%v neg=%v",
				hasProbeRule(sameSpelling, "P_LOOKUP"), hasProbeRule(sameSpelling, "P_NOT_LOOKUP"))
		}
	})

	// Probe message_of positive vs same-spelling str on unrelated value vs negated.
	msgProbe := `schema: thinmint.rules/v1
rules:
- id: P_MSG
  title: Positive message_of
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      exists:
        from: test.values
        as: v
        where:
          fact: [message_of, c.subject, v]
  witness: paired_slice
  risk: Probe positive message_of.
  advice: Probe only.
- id: P_NOT_MSG
  title: Negated message_of
  scope: test
  about: declaration
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      not:
        exists:
          from: test.values
          as: v
          where:
            fact: [message_of, c.subject, v]
  witness: paired_slice
  risk: Probe negated message_of.
  advice: Probe only.
`
	t.Run("py str(err) message_of vs same-spelling user Wrapper.str(err)", func(t *testing.T) {
		pos := scanProbe(t, msgProbe, map[string]string{
			"test_msg.py": "def f(x):\n    return 'boom'\ndef test_m():\n    err = f(1)\n    assert str(err) == 'boom'\n",
		})
		if !hasProbeRule(pos, "P_MSG") || hasProbeRule(pos, "P_NOT_MSG") {
			t.Errorf("expected str(err) to satisfy P_MSG only, got pos=%v neg=%v", hasProbeRule(pos, "P_MSG"), hasProbeRule(pos, "P_NOT_MSG"))
		}
		sameSpelling := scanProbe(t, msgProbe, map[string]string{
			"test_msg.py": "def f(x):\n    return 'boom'\nclass Wrapper:\n    def str(self, x):\n        return 'boom'\ndef test_m():\n    err = f(1)\n    w = Wrapper()\n    assert w.str(err) == 'boom'\n",
		})
		if hasProbeRule(sameSpelling, "P_MSG") || !hasProbeRule(sameSpelling, "P_NOT_MSG") {
			t.Errorf("expected same-spelling user Wrapper.str(err) to satisfy P_NOT_MSG only, got pos=%v neg=%v",
				hasProbeRule(sameSpelling, "P_MSG"), hasProbeRule(sameSpelling, "P_NOT_MSG"))
		}
		ctrl := scanProbe(t, msgProbe, map[string]string{
			"test_msg.py": "def f(x):\n    return 'boom'\ndef fmt(x):\n    return 'boom'\ndef test_m():\n    err = f(1)\n    assert fmt(err) == 'boom'\n",
		})
		if ctrl.Run.Tests != 1 || hasProbeRule(ctrl, "P_MSG") || !hasProbeRule(ctrl, "P_NOT_MSG") {
			t.Errorf("expected resolved fmt(err) to discover 1 test and satisfy P_NOT_MSG only, got tests=%d pos=%v neg=%v",
				ctrl.Run.Tests, hasProbeRule(ctrl, "P_MSG"), hasProbeRule(ctrl, "P_NOT_MSG"))
		}
		incompleteSrc := "def f(x):\n    return 'boom'\ndef fmt(x):\n    return 'boom'\ndef test_m():\n    err = f(1)\n    helper(err)\n    assert fmt(err) == 'boom'\n"
		incompleteDecl := scanProbe(t, msgProbe, map[string]string{
			"test_msg.py": incompleteSrc,
		})
		if incompleteDecl.Run.Tests != 1 || incompleteDecl.Run.Unknown == 0 || hasProbeRule(incompleteDecl, "P_MSG") || hasProbeRule(incompleteDecl, "P_NOT_MSG") {
			t.Errorf("expected unresolved helper call to discover 1 test with Unknown and block declaration-guarded P_NOT_MSG, got tests=%d unknown=%d pos=%v neg=%v",
				incompleteDecl.Run.Tests, incompleteDecl.Run.Unknown, hasProbeRule(incompleteDecl, "P_MSG"), hasProbeRule(incompleteDecl, "P_NOT_MSG"))
		}
		plan, err := query.Compile([]query.Source{{Name: "probe.yaml", Data: []byte(msgProbe)}}, engine.Registry())
		if err != nil {
			t.Fatalf("compile msgProbe: %v", err)
		}
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "test_msg.py"), []byte(incompleteSrc), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"init", "-q"}, {"add", "test_msg.py"}} {
			cmd := exec.Command("git", args...)
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		orig, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chdir(dir); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chdir(orig) })
		why, err := engine.ExplainRule(plan, engine.Options{Workers: 1}, "P_NOT_MSG", "test_msg.py::test_m")
		if err != nil {
			t.Fatalf("ExplainRule(P_NOT_MSG): %v", err)
		}
		if len(why.Bindings) != 1 || why.Bindings[0].Truth != query.Unknown || why.Bindings[0].Decisive == nil || len(why.Bindings[0].Blocking) == 0 || why.Bindings[0].Blocking[0].Call != "helper" {
			t.Fatalf("ExplainRule(P_NOT_MSG): want 1 Unknown binding blocked by helper, got %+v", why.Bindings)
		}
	})

	t.Run("js unresolved receiver xs = f(1); xs.length is explicitly observed", func(t *testing.T) {
		const src = "test('u', () => { const xs = f(1); expect(xs.length).toBe(2) })\n"
		tests := lowerSingleFixture(t, "size_unresolved.test.js", src)
		if len(tests) != 1 || len(tests[0].Checks) != 1 {
			t.Fatalf("expected 1 test with 1 check for unresolved receiver control, got tests=%d", len(tests))
		}
		// Confirm the receiver is genuinely unresolved (f(1) has no resolved target).
		foundUnresolved := false
		for _, op := range tests[0].Operations {
			if op.Name == "f" && op.Target == "" {
				foundUnresolved = true
				break
			}
		}
		if !foundUnresolved {
			t.Fatalf("expected unresolved f(1) receiver operation in control fixture")
		}
	})
}

func lowerSingleFixture(t *testing.T, path, src string) []*graph.Test {
	t.Helper()
	idx := &graph.Index{Frameworks: fw.Builtin()}
	if err := idx.Add(path, []byte(src)); err != nil {
		t.Fatalf("index %s: %v", path, err)
	}
	lower := idx.Lowerer(map[string]bool{path: true})
	return lower(path)
}

func TestUnsupportedConstructsPreserveUnknownUnderNegation(t *testing.T) {
	// Unresolved expected-failure argument (pkg.Exception / CustomError) must yield
	// Unknown for BOTH root_failure and not root_failure.
	rootProbe := `schema: thinmint.rules/v1
rules:
- id: P_ROOT
  title: Positive root_failure
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      fact: [root_failure, c]
  witness: paired_slice
  risk: Probe positive root_failure.
  advice: Probe only.
- id: P_NOT_ROOT
  title: Negated root_failure
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      all:
      - fact: [check_operator, c, throws]
      - not:
          fact: [root_failure, c]
  witness: paired_slice
  risk: Probe negated root_failure.
  advice: Probe only.
`
	t.Run("unresolved exception type preserves Unknown under negation", func(t *testing.T) {
		const src = "import pytest\nimport pkg\ndef test_u():\n    with pytest.raises(pkg.Exception):\n        f(1)\n"
		tests := lowerSingleFixture(t, "test_unk_root.py", src)
		if len(tests) != 1 || len(tests[0].Checks) != 1 || tests[0].Checks[0].Kind != "throws" {
			t.Fatalf("expected 1 test with 1 throws check so absence cannot be vacuous, got tests=%d", len(tests))
		}
		rep := scanProbe(t, rootProbe, map[string]string{"test_unk_root.py": src})
		if hasProbeRule(rep, "P_ROOT") || hasProbeRule(rep, "P_NOT_ROOT") {
			t.Errorf("unresolved pkg.Exception must preserve Unknown under both positive and negated probes, got pos=%v neg=%v",
				hasProbeRule(rep, "P_ROOT"), hasProbeRule(rep, "P_NOT_ROOT"))
		}
	})

	// Unmodeled condition check must yield Unknown for BOTH check_kind and not check_kind.
	condProbe := `schema: thinmint.rules/v1
rules:
- id: P_EQ
  title: Positive equality check_kind
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      fact: [check_kind, c, equality]
  witness: paired_slice
  risk: Probe positive check_kind.
  advice: Probe only.
- id: P_NOT_EQ
  title: Negated equality check_kind
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      not:
        fact: [check_kind, c, equality]
  witness: paired_slice
  risk: Probe negated check_kind.
  advice: Probe only.
`
	t.Run("unmodeled condition check preserves Unknown under negation", func(t *testing.T) {
		const src = "import unittest\nclass T(unittest.TestCase):\n    def test_c(self):\n        self.assertCustomDomainInvariant(f(1))\n"
		tests := lowerSingleFixture(t, "test_cond.py", src)
		if len(tests) != 1 || len(tests[0].Checks) != 1 || tests[0].Checks[0].Kind != "condition" {
			t.Fatalf("expected 1 test with 1 condition check so absence cannot be vacuous, got tests=%d", len(tests))
		}
		rep := scanProbe(t, condProbe, map[string]string{"test_cond.py": src})
		if hasProbeRule(rep, "P_EQ") || hasProbeRule(rep, "P_NOT_EQ") {
			t.Errorf("unmodeled condition check must preserve Unknown under both positive and negated check_kind, got pos=%v neg=%v",
				hasProbeRule(rep, "P_EQ"), hasProbeRule(rep, "P_NOT_EQ"))
		}
	})
}
