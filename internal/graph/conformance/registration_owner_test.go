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
				t.Errorf("got %d registered tests, want %d", len(got), len(tc.names))
			}
			for i, x := range got {
				operand := ""
				if len(x.Checks) != 0 {
					if len(x.Checks) != 1 || len(x.Checks[0].Operands) != 2 {
						t.Errorf("%s: unexpected checks %v", x.Name, x.Checks)
						continue
					}
					operand = x.Checks[0].Operands[1].Raw
				}
				if i >= len(tc.names) || x.Name != tc.names[i] || operand != tc.want[i] {
					t.Errorf("row %d got %s comparing against %q (%v)", i, x.Name, operand, x.Reasons)
				}
			}
		})
	}
}
