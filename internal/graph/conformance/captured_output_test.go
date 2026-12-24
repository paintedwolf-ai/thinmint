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
	const emit = "def emit():\n    print('wrong')\n\ndef report():\n    emit()\n\n"
	const whenWrong = "work() == 2 or report()"
	const throughHelper = "from io import StringIO\n\ndef emit(buf):\n    print('wrong', file=buf)\n\n"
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
		{"ordinary helper", "", emit, whenWrong, "match", "inert"},
		{"captured helper", "capsys", emit, whenWrong + "\n    assert capsys.readouterr().out == ''", "unknown", "equal"},
		{"redirected helper", "", throughHelper, "buf = StringIO()\n    work() != 2 and emit(buf)\n    assert buf.getvalue() == ''", "unknown", "equal"},
		{"local assignment", "capsys", "def mark():\n    flag = True\n", "work() != 2 and mark()", "match", "inert"},
		{"global assignment", "", "flag = False\ndef mark():\n    global flag\n    flag = True\n", "work() != 2 and mark()\n    assert not flag", "clear", "falsy"},
		{"argument write", "", "def mark(a):\n    a[0] = True\n", "a = [False]\n    work() != 2 and mark(a)\n    assert not a[0]", "clear", "falsy"},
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
