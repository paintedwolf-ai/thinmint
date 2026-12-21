package graph

import (
	"testing"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func TestRegionsAndExits(t *testing.T) {
	tests := withTables(t, fw.Builtin(), map[string]string{
		"test_regions.py": `import pytest

def test_early_return():
    x = f(1)
    return
    assert x == 3

def test_conditional_return(flag):
    x = f(1)
    if flag:
        return
    assert x == 3

def test_uninvoked_callback():
    def never_called():
        assert f(1) == 3
    x = f(1)

def test_expected_failure_scope():
    with pytest.raises(ValueError):
        f(1)

def test_try_catch_cleanup():
    try:
        x = f(1)
        return
    except ValueError:
        assert x == 2
    finally:
        assert x == 3
`,
	})
	byName := map[string]*Test{}
	for _, u := range tests {
		byName[u.Name] = u
	}

	// 1. Unconditional exit in body makes post-exit check idle purely via Exit order.
	early := byName["test_early_return"]
	if early == nil {
		t.Fatal("missing test_early_return")
	}
	if len(early.Exits) != 1 || early.Exits[0].Kind != "return" || !early.Exits[0].Unconditional {
		t.Fatalf("expected 1 unconditional return exit, got %+v", early.Exits)
	}
	if len(early.Checks) != 1 || !early.IsIdle(early.Checks[0]) {
		t.Fatalf("expected 1 idle check after unconditional return, got %d checks (idle=%v)", len(early.Checks), len(early.Checks) > 0 && early.IsIdle(early.Checks[0]))
	}

	// 2. Conditional exit inside branch does not make post-if check idle.
	cond := byName["test_conditional_return"]
	if cond == nil {
		t.Fatal("missing test_conditional_return")
	}
	foundBranch := false
	for _, r := range cond.Regions {
		if r.Kind == "branch" && r.Parent != nil && r.Parent.Kind == "body" {
			foundBranch = true
		}
	}
	if !foundBranch {
		t.Fatalf("expected branch region nested under body, got %+v", cond.Regions)
	}
	if len(cond.Exits) != 1 || cond.Exits[0].Kind != "return" || cond.Exits[0].Unconditional {
		t.Fatalf("expected 1 conditional return exit, got %+v", cond.Exits)
	}
	if len(cond.Checks) != 1 || cond.IsIdle(cond.Checks[0]) {
		t.Fatalf("conditional return must not mark post-branch check idle")
	}

	// 3. Uninvoked local callback emits an uninvoked Region; check inside is idle.
	uninv := byName["test_uninvoked_callback"]
	if uninv == nil {
		t.Fatal("missing test_uninvoked_callback")
	}
	hasUninvoked := false
	for _, r := range uninv.Regions {
		if r.Kind == "uninvoked" && len(r.Checks) == 1 {
			hasUninvoked = true
		}
	}
	if !hasUninvoked || len(uninv.Checks) != 1 || !uninv.IsIdle(uninv.Checks[0]) {
		t.Fatalf("expected uninvoked region with 1 idle check, got regions=%+v checks=%d", uninv.Regions, len(uninv.Checks))
	}

	// 4. Expected-failure scope emits an expected_failure Region.
	ef := byName["test_expected_failure_scope"]
	if ef == nil {
		t.Fatal("missing test_expected_failure_scope")
	}
	hasEF := false
	for _, r := range ef.Regions {
		if r.Kind == "expected_failure" {
			hasEF = true
		}
	}
	if !hasEF {
		t.Fatalf("expected expected_failure region, got %+v", ef.Regions)
	}

	// 5. Try/catch/finally emits handler and cleanup Regions; cleanup check is NOT idle after try return.
	tcc := byName["test_try_catch_cleanup"]
	if tcc == nil {
		t.Fatal("missing test_try_catch_cleanup")
	}
	var handlerReg, cleanupReg *Region
	for _, r := range tcc.Regions {
		if r.Kind == "handler" {
			handlerReg = r
		}
		if r.Kind == "cleanup" {
			cleanupReg = r
		}
	}
	if handlerReg == nil || cleanupReg == nil {
		t.Fatalf("expected handler and cleanup regions, got %+v", tcc.Regions)
	}
	if len(cleanupReg.Checks) != 1 || tcc.IsIdle(cleanupReg.Checks[0]) {
		t.Fatalf("cleanup check must not be marked idle by try-body return: checks=%+v", cleanupReg.Checks)
	}
}

func TestDetachedRegionsGoAndWeb(t *testing.T) {
	goTests := withTables(t, fw.Builtin(), map[string]string{
		"detached_test.go": `package p
import (
	"sync"
	"testing"
)

func TestUnsettledGoroutine(t *testing.T) {
	go func() {
		if f(1) != 3 {
			t.Errorf("bad")
		}
	}()
}

func TestSettledGoroutine(t *testing.T) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if f(1) != 3 {
			t.Errorf("bad")
		}
	}()
	wg.Wait()
}
`,
	})
	goByName := map[string]*Test{}
	for _, u := range goTests {
		goByName[u.Name] = u
	}
	unsettled := goByName["TestUnsettledGoroutine"]
	if unsettled == nil || len(unsettled.Checks) != 1 || !unsettled.IsUnsettled(unsettled.Checks[0]) {
		t.Fatalf("expected unsettled goroutine check via detached region, got %+v", unsettled)
	}
	settled := goByName["TestSettledGoroutine"]
	if settled == nil || len(settled.Checks) != 1 || settled.IsUnsettled(settled.Checks[0]) {
		t.Fatalf("expected settled goroutine check after wg.Wait(), got %+v", settled)
	}

	webTests := withTables(t, fw.Builtin(), map[string]string{
		"detached.test.js": `
test("unawaited then", () => {
  fetch(1).then((x) => { expect(x).toBe(3); });
});

test("unawaited resolves", () => {
  expect(fetch(1)).resolves.toBe(3);
});

test("awaited resolves", async () => {
  await expect(fetch(1)).resolves.toBe(3);
});
`,
	})
	webByName := map[string]*Test{}
	for _, u := range webTests {
		webByName[u.Name] = u
	}
	for _, name := range []string{"unawaited then", "unawaited resolves"} {
		u := webByName[name]
		if u == nil || len(u.Checks) != 1 || !u.IsUnsettled(u.Checks[0]) {
			t.Fatalf("%s: expected unsettled check via detached region, got %+v", name, u)
		}
	}
	awaited := webByName["awaited resolves"]
	if awaited == nil || len(awaited.Checks) != 1 || awaited.IsUnsettled(awaited.Checks[0]) {
		t.Fatalf("awaited resolves: expected settled check, got %+v", awaited)
	}
}
