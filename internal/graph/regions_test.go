package graph

import (
	"strings"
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

type customWaiter struct{}
func (c *customWaiter) Done() {}
func (c *customWaiter) Wait() {}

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

func TestTwoGoroutinesOneJoined(t *testing.T) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if f(1) != 3 {
			t.Errorf("joined")
		}
	}()
	go func() {
		if f(2) != 4 {
			t.Errorf("unjoined")
		}
	}()
	wg.Wait()
}

func TestUnrelatedWaitGroupDoesNotSettle(t *testing.T) {
	var wg1, wg2 sync.WaitGroup
	wg1.Add(1)
	go func() {
		defer wg1.Done()
		if f(1) != 3 {
			t.Errorf("bad")
		}
	}()
	wg2.Wait()
}

func TestCustomWaitDoesNotSettle(t *testing.T) {
	var wg customWaiter
	go func() {
		defer wg.Done()
		if f(1) != 3 {
			t.Errorf("bad")
		}
	}()
	wg.Wait()
}

func TestMatchedAndUnrelatedChannel(t *testing.T) {
	done := make(chan struct{})
	other := make(chan struct{})
	go func() {
		if f(1) != 3 {
			t.Errorf("matched")
		}
		close(done)
	}()
	go func() {
		if f(2) != 4 {
			t.Errorf("unmatched")
		}
		close(other)
	}()
	<-done
}

func TestSendBeforeCheckStaysUnsettled(t *testing.T) {
	done := make(chan bool, 1)
	go func() {
		done <- true
		if f(1) != 3 {
			t.Errorf("after send")
		}
	}()
	<-done
}

func TestEarlyDoneBeforeCheckStaysUnsettled(t *testing.T) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		wg.Done()
		if f(1) != 3 {
			t.Errorf("after done")
		}
	}()
	wg.Wait()
}

func TestDeferDoneWithoutAddBeforeLaunchStaysUnsettled(t *testing.T) {
	var wg sync.WaitGroup
	go func() {
		wg.Add(1)
		defer wg.Done()
		if f(1) != 3 {
			t.Errorf("no add before launch")
		}
	}()
	wg.Wait()
}

func TestTwoProducersSharedChannelOneReceive(t *testing.T) {
	done := make(chan bool, 2)
	go func() {
		if f(1) != 3 {
			t.Errorf("first")
		}
		done <- true
	}()
	go func() {
		if f(2) != 4 {
			t.Errorf("second")
		}
		done <- true
	}()
	<-done
}

func TestBlockLocalChannelDoesNotJoinOuter(t *testing.T) {
	done := make(chan struct{})
	go func() {
		if f(1) != 3 {
			t.Errorf("outer")
		}
		close(done)
	}()
	{
		done := make(chan struct{})
		<-done
	}
}

func TestPreloadedBufferedChannelDoesNotSettle(t *testing.T) {
	done := make(chan struct{}, 1)
	done <- struct{}{}
	go func() {
		if f(1) != 3 {
			t.Errorf("preloaded")
		}
		done <- struct{}{}
	}()
	<-done
}

func TestChecklessSenderGoroutineCompetes(t *testing.T) {
	done := make(chan struct{}, 2)
	go func() {
		if f(1) != 3 {
			t.Errorf("checked")
		}
		done <- struct{}{}
	}()
	go func() {
		done <- struct{}{}
	}()
	<-done
}

func TestAliasedChannelJoinAbstains(t *testing.T) {
	ch := make(chan int)
	alias := ch
	go func() {
		if f(1) != 3 {
			t.Errorf("aliased join")
		}
		ch <- 1
	}()
	<-alias
}

func TestAliasedChannelPreloadedAbstains(t *testing.T) {
	ch := make(chan int, 1)
	alias := ch
	alias <- 1
	go func() {
		if f(1) != 3 {
			t.Errorf("aliased preloaded")
		}
		ch <- 2
	}()
	<-ch
}

func TestWaitGroupEscapeAbstains(t *testing.T) {
	var wg sync.WaitGroup
	p := &wg
	wg.Add(1)
	go func() {
		defer wg.Done()
		if f(1) != 3 {
			t.Errorf("escaped wg")
		}
	}()
	p.Wait()
}

func TestWaitGroupNonLiteralAddAbstains(t *testing.T) {
	const n = 1
	var wg sync.WaitGroup
	wg.Add(n)
	go func() {
		defer wg.Done()
		if f(1) != 3 {
			t.Errorf("const add")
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
	two := goByName["TestTwoGoroutinesOneJoined"]
	if two == nil || len(two.Checks) != 2 {
		t.Fatalf("expected 2 checks in TestTwoGoroutinesOneJoined, got %+v", two)
	}
	if two.IsUnsettled(two.Checks[0]) || !two.IsUnsettled(two.Checks[1]) {
		t.Fatalf("expected first goroutine settled and second unsettled, got [0]=%v [1]=%v", two.IsUnsettled(two.Checks[0]), two.IsUnsettled(two.Checks[1]))
	}
	for _, name := range []string{
		"TestUnrelatedWaitGroupDoesNotSettle",
		"TestCustomWaitDoesNotSettle",
		"TestSendBeforeCheckStaysUnsettled",
		"TestEarlyDoneBeforeCheckStaysUnsettled",
		"TestDeferDoneWithoutAddBeforeLaunchStaysUnsettled",
		"TestBlockLocalChannelDoesNotJoinOuter",
		"TestPreloadedBufferedChannelDoesNotSettle",
		"TestChecklessSenderGoroutineCompetes",
	} {
		u := goByName[name]
		if u == nil || len(u.Checks) != 1 || !u.IsUnsettled(u.Checks[0]) {
			t.Fatalf("%s: expected check to remain unsettled, got %+v", name, u)
		}
	}
	for _, name := range []string{
		"TestAliasedChannelJoinAbstains",
		"TestAliasedChannelPreloadedAbstains",
		"TestWaitGroupEscapeAbstains",
		"TestWaitGroupNonLiteralAddAbstains",
	} {
		u := goByName[name]
		if u == nil || len(u.Checks) != 1 || u.IsUnsettled(u.Checks[0]) {
			t.Fatalf("%s: expected uncertain settlement to abstain, got %+v", name, u)
		}
		hasUnknownRegion := false
		for _, r := range u.Regions {
			if r.Kind == "detached" && !r.Settled && r.SettledUnknown {
				hasUnknownRegion = true
			}
		}
		if !hasUnknownRegion {
			t.Fatalf("%s: expected detached region with SettledUnknown=true, got %+v", name, u.Regions)
		}
	}
	// Audit-budget exhaustion on a valid direct join must also abstain (SettledUnknown=true).
	var pad strings.Builder
	pad.WriteString("package p\nimport \"testing\"\nfunc TestBudgetExhaustedJoinAbstains(t *testing.T) {\n")
	for i := 0; i < 1200; i++ {
		pad.WriteString("\t_ = 1 + 2\n")
	}
	pad.WriteString("\tdone := make(chan struct{})\n\tgo func() {\n\t\tif f(1) != 3 {\n\t\t\tt.Errorf(\"budget\")\n\t\t}\n\t\tclose(done)\n\t}()\n\t<-done\n}\n")
	budgetTests := withTables(t, fw.Builtin(), map[string]string{"budget_test.go": pad.String()})
	if len(budgetTests) != 1 || len(budgetTests[0].Checks) != 1 || budgetTests[0].IsUnsettled(budgetTests[0].Checks[0]) {
		t.Fatalf("TestBudgetExhaustedJoinAbstains: expected budget exhaustion to abstain, got %+v", budgetTests)
	}
	budgetUnknown := false
	for _, r := range budgetTests[0].Regions {
		if r.Kind == "detached" && !r.Settled && r.SettledUnknown {
			budgetUnknown = true
		}
	}
	if !budgetUnknown {
		t.Fatalf("TestBudgetExhaustedJoinAbstains: expected SettledUnknown=true, got %+v", budgetTests[0].Regions)
	}
	shared := goByName["TestTwoProducersSharedChannelOneReceive"]
	if shared == nil || len(shared.Checks) != 2 || !shared.IsUnsettled(shared.Checks[0]) || !shared.IsUnsettled(shared.Checks[1]) {
		t.Fatalf("TestTwoProducersSharedChannelOneReceive: expected both checks unsettled, got %+v", shared)
	}
	chTest := goByName["TestMatchedAndUnrelatedChannel"]
	if chTest == nil || len(chTest.Checks) != 2 {
		t.Fatalf("expected 2 checks in TestMatchedAndUnrelatedChannel, got %+v", chTest)
	}
	if chTest.IsUnsettled(chTest.Checks[0]) || !chTest.IsUnsettled(chTest.Checks[1]) {
		t.Fatalf("expected matched channel goroutine settled and other unsettled, got [0]=%v [1]=%v", chTest.IsUnsettled(chTest.Checks[0]), chTest.IsUnsettled(chTest.Checks[1]))
	}

	webTests := withTables(t, fw.Builtin(), map[string]string{
		"detached.test.js": `
async function loadAsync(x) { return x; }

test("unawaited then", () => {
  fetch(1).then((x) => { expect(x).toBe(3); });
});

test("unawaited promise resolve", () => {
  Promise.resolve(1).then((x) => { expect(x).toBe(3); });
});

test("unawaited async fn", () => {
  loadAsync(1).then((x) => { expect(x).toBe(3); });
});

test("sync custom thenable", () => {
  const obj = { then(cb) { cb(3); } };
  obj.then((x) => { expect(x).toBe(3); });
});

test("sync thenable before later promise rebind", () => {
  let p = { then(cb) { cb(1); } };
  p.then((x) => { expect(x).toBe(1); });
  p = Promise.resolve(2);
  p.then((x) => { expect(x).toBe(2); });
});

test("nested async fn does not leak across tests", () => {
  const helper = () => {
    async function localOnly() { return 1; }
    return localOnly;
  };
  helper();
});

test("caller of non-top-level name stays clear", () => {
  localOnly().then((x) => { expect(x).toBe(1); });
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
	for _, name := range []string{"unawaited then", "unawaited promise resolve", "unawaited async fn", "unawaited resolves"} {
		u := webByName[name]
		if u == nil || len(u.Checks) != 1 || !u.IsUnsettled(u.Checks[0]) {
			t.Fatalf("%s: expected unsettled check via detached region, got %+v", name, u)
		}
	}
	for _, name := range []string{"sync custom thenable", "caller of non-top-level name stays clear"} {
		u := webByName[name]
		if u == nil {
			t.Fatalf("missing test %q", name)
		}
		for _, c := range u.Checks {
			if u.IsUnsettled(c) {
				t.Fatalf("%s unexpectedly marked check unsettled: %+v", name, c)
			}
		}
	}
	rebind := webByName["sync thenable before later promise rebind"]
	if rebind == nil || len(rebind.Checks) != 1 || !rebind.IsUnsettled(rebind.Checks[0]) {
		t.Fatalf("sync thenable before later promise rebind: expected only the later promise check to be detached, got %+v", rebind)
	}
	if rebind.Checks[0].Span.Line != 25 {
		t.Fatalf("sync thenable before later promise rebind: detached check on line %d, want line 25", rebind.Checks[0].Span.Line)
	}
	awaited := webByName["awaited resolves"]
	if awaited == nil || len(awaited.Checks) != 1 || awaited.IsUnsettled(awaited.Checks[0]) {
		t.Fatalf("awaited resolves: expected settled check, got %+v", awaited)
	}
}
