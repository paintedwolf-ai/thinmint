package conformance_test

import "testing"

func TestCapturedOutput(t *testing.T) {
	t.Parallel()
	plan := *pairPlan(t)
	// A read from the fixture is an unmodeled call. Keep that uncertainty
	// and check that only a real assertion contributes a check.
	const printed = "if work() != 2:\n        print('wrong')"
	const redirected = "buf = StringIO()\n    if work() != 2:\n        print('wrong', file=buf)\n    assert buf.getvalue() == ''"
	const throughOptions = "buf = StringIO()\n    options = {'file': buf}\n    if work() != 2:\n        print('wrong', **options)\n    assert buf.getvalue() == ''"
	const local = "@pytest.fixture\ndef capsys():\n    return 1\n\n"
	for _, tc := range []struct {
		name, fixture, definition, body, want, check string
	}{
		{"ordinary", "", "", printed, "match", "inert"},
		{"default destination", "", "", "if work() != 2:\n        print('wrong', file=None)", "match", "inert"},
		{"unrelated provider", "caplog", "", printed, "match", "inert"},
		{"overridden provider", "capsys", local, printed, "match", "inert"},
		{"captured", "capsys", "", printed + "\n    assert capsys.readouterr().out == ''", "unknown", "equal"},
		{"bound separately", "capfd", "", printed + "\n    result = capfd.readouterr()\n    assert result.out == ''", "unknown", "equal"},
		{"stderr only", "capsys", "", printed + "\n    assert capsys.readouterr().err == ''", "unknown", "equal"},
		{"drained", "capfdbinary", "", printed + "\n    capfdbinary.readouterr()", "unknown", ""},
		{"available", "capsysbinary", "", printed, "clear", ""},
		{"redirected", "", "from io import StringIO\n", redirected, "unknown", "equal"},
		{"destination in options", "", "from io import StringIO\n", throughOptions, "unknown", "equal"},
		{"unrelated comparison", "capsys", "", "work() == 2", "match", "inert"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := python("import pytest\nfrom prod import work\n\n" + tc.definition + "def test_work(" + tc.fixture + "):\n    " + tc.body + "\n")
			files["prod.py"] = "def work():\n    return 2\n"
			got, detail, r := answer(plan, pair{Surface: "py", Rule: "T408"}, &pairCase{Expect: []string{tc.want}, files: files})
			if got != tc.want || r == nil || len(r.tests["test_shop.py"]) != 1 {
				t.Fatalf("got %s, want %s with one discovered test: %s", got, tc.want, detail)
			}
			checks := r.tests["test_shop.py"][0].Checks
			if tc.check == "" && len(checks) != 0 || tc.check != "" && (len(checks) != 1 || checks[0].Kind != tc.check) {
				t.Errorf("checks=%v, wanted %q", checks, tc.check)
			}
		})
	}
}
