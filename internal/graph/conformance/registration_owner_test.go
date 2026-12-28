package conformance_test

import "testing"

func TestSubtestRegistrationOwnership(t *testing.T) {
	const register = `import "testing"
func verify(t *testing.T, want int) {
	t.Run("case", func(t *testing.T) {
		if total(1) != want { t.Error(want) }
	})
}
func both(t *testing.T) { verify(t, 3); verify(t, 5) }
func trial(t *testing.T) { if total(2) != 6 { t.Error() } }
`
	other := golang(`import "testing"
func TestCount(t *testing.T) { both(t); verify(t, 11) }
`)
	other["helper_test.go"] = "package shop\n" + register
	for _, tc := range []struct {
		name        string
		files       map[string]string
		names, want []string
	}{
		{"parents", golang(register + `
func TestCount(t *testing.T) {
	t.Run("a", func(t *testing.T) { verify(t, 7) })
	t.Run("b", func(t *testing.T) { verify(t, 9) })
}`), []string{"TestCount", "TestCount/a", "TestCount/a/case", "TestCount/b", "TestCount/b/case"}, []string{"", "", "7", "", "9"}},
		{"calls", golang(register + `
func TestCount(t *testing.T) {
	both(t)
	verify(t, 8)
}`), []string{"TestCount", "TestCount/case", "TestCount/case", "TestCount/case"}, []string{"", "3", "5", "8"}},
		{"separate file", other, []string{"TestCount", "TestCount/case", "TestCount/case", "TestCount/case"}, []string{"", "3", "5", "11"}},
		{"local", golang(register + `
func TestCount(t *testing.T) {
	check := func(want int) {
		t.Run("case", func(t *testing.T) { if total(1) != want { t.Error() } })
	}
	check(3)
	check(5)
}`), []string{"TestCount", "TestCount/case", "TestCount/case"}, []string{"", "3", "5"}},
		{"captured by children", golang(register + `
func TestCount(t *testing.T) {
	check := func(t *testing.T, want int) {
		t.Run("case", func(t *testing.T) { if total(1) != want { t.Error() } })
	}
	t.Run("low", func(t *testing.T) { check(t, 3) })
	t.Run("high", func(t *testing.T) { check(t, 5) })
}`), []string{"TestCount", "TestCount/low/case", "TestCount/high/case", "TestCount/low", "TestCount/high"}, []string{"", "3", "5", "", ""}},
		{"inline", golang(register + `
func TestCount(t *testing.T) {
	func(want int) {
		t.Run("case", func(t *testing.T) { if total(1) != want { t.Error() } })
	}(4)
}`), []string{"TestCount", "TestCount/case"}, []string{"", "4"}},
		{"wrapped", golang(register + `
func wrap(t *testing.T, want int) {
	check := func() {
		t.Run("case", func(t *testing.T) { if total(1) != want { t.Error() } })
	}
	check()
}
func TestCount(t *testing.T) { wrap(t, 3); wrap(t, 5) }
`), []string{"TestCount", "TestCount/case", "TestCount/case"}, []string{"", "3", "5"}},
		{"callback", golang(register + `
func TestCount(t *testing.T) { t.Run("low", trial); t.Run("high", trial) }
`), []string{"TestCount", "TestCount/low", "TestCount/high"}, []string{"", "6", "6"}},
		{"helper rows", golang(register + `
func rows(t *testing.T) {
	for _, want := range []int{4, 8} {
		t.Run("number", func(t *testing.T) { if total(1) != want { t.Error() } })
	}
}
func TestCount(t *testing.T) { rows(t); rows(t) }
`), []string{"TestCount", "TestCount/number[0]", "TestCount/number[1]", "TestCount/number[0]", "TestCount/number[1]"}, []string{"", "4", "8", "4", "8"}},
		{"parameter rows", python(`import pytest
@pytest.mark.parametrize("want", [7, 9])
def test_count(want):
    assert total(1) == want
`), []string{"test_count[0]", "test_count[1]"}, []string{"7", "9"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := readCore(tc.files)
			if err != nil {
				t.Fatal(err)
			}
			got := r.all()
			if len(got) != len(tc.names) {
				t.Fatalf("got %d registered tests, want %d", len(got), len(tc.names))
			}
			for i, x := range got {
				if x.Name != tc.names[i] {
					t.Errorf("registration %d is %s, want %s", i, x.Name, tc.names[i])
				}
				if want := tc.want[i]; want == "" {
					if len(x.Checks) != 0 {
						t.Errorf("%s inherited %d child checks", x.Name, len(x.Checks))
					}
				} else if len(x.Checks) != 1 || len(x.Checks[0].Operands) != 2 || x.Checks[0].Operands[1].Raw != want {
					t.Errorf("registration %d (%s) needs one check against %s, got %d checks (%v)", i, x.Name, want, len(x.Checks), x.Reasons)
				}
			}
		})
	}
}

func TestCallbackRegistration(t *testing.T) {
	for _, tc := range []struct {
		name, run       string
		activated, open bool
	}{
		{"unused", "_ = check", false, false},
		{"escaped", "submit(check)", false, true},
		{"conditional", "if testing.Short() { check() }", true, false},
		{"both", "submit(check); check()", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := readCore(golang(`import "testing"
var submit func(func())
func TestAmount(t *testing.T) {
	check := func() {
		t.Run("rate", func(t *testing.T) { if rate() != 2 { t.Error() } })
	}
	` + tc.run + `
}
func rate() int { return 2 }
`))
			if err != nil {
				t.Fatal(err)
			}
			tests := r.all()
			if len(tests) == 0 || tests[0].Name != "TestAmount" || len(tests[0].Checks) != 0 {
				t.Fatalf("parent and children: %v", tests)
			}
			if tc.activated {
				if len(tests) != 2 || tests[1].Name != "TestAmount/rate" || len(tests[1].Checks) != 1 {
					t.Fatalf("active tests: %v", tests)
				}
			} else if len(tests) != 1 {
				t.Fatalf("unexpected child: %v", tests)
			}
			parent := tests[0]
			if len(parent.Paths) == 0 {
				t.Fatal("missing parent path")
			}
			for _, path := range parent.Paths {
				empty, known := parent.ChecksNothingOn(path)
				if known == tc.open || known && !empty {
					t.Errorf("checks nothing on parent path: empty=%v, known=%v, want open=%v", empty, known, tc.open)
				}
			}
		})
	}
}

func TestBoundCleanup(t *testing.T) {
	for _, tc := range []struct {
		body string
		runs int
	}{
		{"t.Cleanup(done); sink.Use(t); t.Cleanup(done)", 2},
		{"t.Cleanup(done); sink.Use(t); f := t.Cleanup; f(done)", 2},
		{"defer t.Cleanup(done); t = nil", 1},
		{"t = nil; defer t.Cleanup(done)", 0},
		{"f := t.Cleanup; t = nil; f(done)", 1},
		{"t = sink.Handle(); t.Cleanup(done)", 0},
		{"other := &item{}; sink.Use(other); other.Cleanup(done)", 0},
	} {
		t.Run(tc.body, func(t *testing.T) {
			g := lowered(t, golang(`import ("testing"; "example.net/sink")
type item struct { Cleanup func(func()) }
func TestClose(t *testing.T) {
	done := func(){ sink.Close() }
	`+tc.body+`
}`))
			var registered, runs int
			for _, r := range g.Regions {
				for _, op := range r.Operations {
					if op.Total && (op.Name == "t.Cleanup" || op.Name == "other.Cleanup" || op.Name == "f") {
						registered++
					}
					if op.Name == "sink.Close" {
						for parent := r; parent != nil; parent = parent.Parent {
							if parent.Kind == "cleanup" {
								runs++
								break
							}
						}
					}
				}
			}
			if registered != tc.runs || runs != tc.runs {
				t.Fatalf("registered %d, cleanup ran %d times, want %d", registered, runs, tc.runs)
			}
		})
	}
}
