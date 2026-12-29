package checks

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

const pythonImports = `import unittest.mock
from unittest import mock
from unittest.mock import ANY, MagicMock, Mock
import numpy as np
from numpy import testing
from numpy.testing import assert_allclose
import pytest

def test_it(x, y, f, m):
`

const (
	pythonCall  = pythonImports + "    HERE\n"
	pythonBlock = pythonImports + "    with HERE:\n        f()\n"
)

func TestPytestRows(t *testing.T) {
	t.Parallel()
	readsSource(t, "py", pythonCall, nil, nil, map[string]reading{
		"callable":   {`pytest.raises(ValueError, f, 1)`, "must_fail(f applied:1 failure:ValueError)"},
		"deprecated": {`pytest.deprecated_call(f, 1)`, "must_have(f applied:1)?"},
	})
	readsSource(t, "py", pythonBlock, nil, nil, map[string]reading{
		"raises":           {`pytest.raises(ValueError)`, "must_fail(block failure:ValueError)"},
		"raises a message": {`pytest.raises(ValueError, match="a+")`, "pattern must_fail(block failure:ValueError expected:a+)"},
		"raises anything":  {`pytest.raises(match="a+")`, "pattern must_fail(block failure:builtins.BaseException expected:a+)"},
		"no message":       {`pytest.raises(ValueError, match=None)`, "must_fail(block failure:ValueError)"},
		"empty message":    {`pytest.raises(ValueError, match="")`, "pattern must_fail(block failure:ValueError expected:)"},
		"message or none":  {`pytest.raises(ValueError, match=x)`, "must_fail(block failure:ValueError)?"},
		"raises checked":   {`pytest.raises(ValueError, check=f)`, "must_fail(block failure:ValueError)?"},
		"warns":            {`pytest.warns(UserWarning)`, "must_have(block expected:UserWarning)"},
		"deprecated":       {`pytest.deprecated_call()`, "must_have(block)?"},
		"says it is":       {`pytest.deprecated_call(match="a+")`, "must_have(block)?"},
		"numpy warns":      {`testing.assert_warns(UserWarning)`, "must_have(block expected:UserWarning)"},
		"numpy raises":     {`testing.assert_raises_regex(ValueError, "a+")`, "pattern must_fail(block failure:ValueError expected:a+)"},
	})
}

func TestNumpyRows(t *testing.T) {
	t.Parallel()
	readsSource(t, "py", pythonCall, nil, nil, map[string]reading{
		"equal":              {`np.testing.assert_equal(x, 3)`, "equal loose(x expected:3)"},
		"by name":            {`np.testing.assert_equal(desired=3, actual=x)`, "equal loose(x expected:3)"},
		"strict":             {`np.testing.assert_array_equal(x, y, strict=True)`, "equal loose(x expected:y)?"},
		"two tolerances":     {`assert_allclose(x, 3, atol=1)`, "equal close(x expected:3 tolerance:0.0000001 tolerance:1)"},
		"no size of its own": {`testing.assert_almost_equal(x, 3)`, "equal close(x expected:3 tolerance:7)"},
		"less":               {`testing.assert_array_less(x, 3)`, "lt(x bound:3)"},
		"last places":        {`testing.assert_array_max_ulp(x, y, 2)`, "equal close(x expected:y tolerance:2)"},
		"truth":              {`testing.assert_(x, "why")`, "truthy(x message:why)"},
		"text":               {`testing.assert_string_equal(x, "a")`, "equal(x expected:a)"},
		"array to decimals":  {`testing.assert_array_almost_equal(x, 3, 2)`, "equal close(x expected:3 tolerance:2)"},
		"significant digits": {`testing.assert_approx_equal(x, 3)`, "equal close(x expected:3 tolerance:7)"},
		"by nulp":            {`testing.assert_array_almost_equal_nulp(x, y)`, "equal close(x expected:y tolerance:1)"},
		"raises":             {`testing.assert_raises(ValueError, f, 1)`, "must_fail(f applied:1 failure:ValueError)"},
		"raises a message":   {`testing.assert_raises_regex(ValueError, "a+", f)`, "pattern must_fail(f failure:ValueError expected:a+)"},
		"no warnings":        {`testing.assert_no_warnings(f)`, "(-)?"},
	})
}

func TestMockRows(t *testing.T) {
	t.Parallel()
	readsSource(t, "py", pythonCall, nil, nil, map[string]reading{
		"called":           {`Mock().assert_called()`, "interaction(call)"},
		"whatever it does": {`Mock(side_effect=x).assert_called()`, "interaction(call)"},
		"not called":       {`MagicMock().assert_not_called()`, "not interaction(call)"},
		"of a member":      {`mock.Mock().save.assert_called_once()`, "interaction(member count:1)"},
		"last call":        {`Mock().assert_called_with(1, key=x)`, "interaction(call position:last item:1 item:x)"},
		"any argument":     {`Mock().assert_called_with(ANY, key=ANY)`, "interaction(call position:last item:{} item:{})"},
		"any inside":       {`Mock().assert_called_with([ANY])`, "interaction(call position:last item:collection)?"},
		"only call":        {`Mock().assert_called_once_with(1)`, "interaction(call count:1 item:1)"},
		"any call":         {`Mock().assert_any_call(1, key=x)`, "interaction(call item:1 item:x)"},
		"awaited with":     {`Mock().assert_awaited_with(1)`, "(call item:1)?"},
		"awaited":          {`Mock().assert_awaited()`, "(call)?"},
		"several calls":    {`Mock().assert_has_calls([x])`, "(call expected:collection)?"},
		"another member":   {`Mock().anything()`, ""},
		"member of a spec": {`Mock(spec=x).save.assert_called()`, "?"},
		"not known a mock": {`m.assert_called()`, "nothing"},
	})
}

// doubled says what an expression does to a double, or replaces.
func doubled(e Expression, ok bool) string {
	if !ok {
		return "nothing"
	}
	var out []string
	for _, s := range e.Steps {
		words := []string{s.Row.Effect}
		add := func(is bool, word string) {
			if is {
				words = append(words, word)
			}
		}
		r := s.Replaces
		add(r.Path.Valid(), "for "+shown(r.Path))
		add(r.Object.Valid() || r.Member.Valid(), "for "+shown(r.Object)+"."+shown(r.Member))
		add(s.Kind != "", string(s.Kind))
		add(s.Row.Sets != "", "sets "+s.Row.Sets)
		for _, o := range s.Operands {
			add(o.Role == frameworks.AsResult, shown(o.Node))
			add(o.Role == frameworks.AsMember, "member "+o.Label+" "+shown(o.Node))
		}
		add(s.Row.Settles != "", "settles "+s.Row.Settles)
		add(s.Row.Clears, "clears")
		add(s.Row.Ends != "", "ends "+s.Row.Ends)
		add(s.Gives.name != "", "gives "+s.Gives.name)
		add(s.Gives.members, "with members")
		add(len(s.Gaps)+len(s.Unknown) > 0, "?")
		out = append(out, strings.Join(words, " "))
	}
	add := func(is bool, word string) {
		if is {
			out = append(out, word)
		}
	}
	add(len(e.Gaps) > 0, "?")
	add(e.Value.Chain.Path != "", "."+e.Value.Chain.Path)
	add(e.Value.Is != "chain" && e.Value.Is != "nothing", e.Value.Is)
	add(e.Value.Chain.members, "a mock")
	return strings.Join(out, "; ")
}

func TestPythonDoubles(t *testing.T) {
	t.Parallel()
	readsAs(t, doubled, "py", strings.Replace(pythonCall, "def test_it", "class Shop: pass\nclass Broken(ValueError): pass\n\ndef test_it", 1), nil, nil, map[string]reading{
		"mock":                       {`Mock()`, "double; a mock"},
		"with a value":               {`Mock(return_value=3)`, "double sets value 3; a mock"},
		"with a spec":                {`Mock(spec=Shop)`, "double"},
		"that is async":              {`mock.AsyncMock(return_value=3)`, "double sets value 3 settles value; a mock"},
		"async that fails":           {`mock.AsyncMock(side_effect=ValueError)`, "double sets failure ValueError settles failure; a mock"},
		"fails by a class":           {`Mock(side_effect=ValueError)`, "double sets failure ValueError; a mock"},
		"fails by an instance":       {`Mock(side_effect=ValueError("no"))`, "double sets failure call; a mock"},
		"fails by the project":       {`Mock(side_effect=Broken())`, "double sets failure call; a mock"},
		"makes a class":              {`Mock(side_effect=Shop)`, "double ?; a mock"},
		"runs a function":            {`Mock(side_effect=lambda: 3)`, "double sets implementation lambda; a mock"},
		"side effect not known":      {`Mock(side_effect=x)`, "double ?; a mock"},
		"with a member":              {`Mock(status_code=200)`, "double member status_code 200; a mock"},
		"with members and a value":   {`Mock(return_value=3, a=1, b=x)`, "double sets value 3 member a 1 member b x; a mock"},
		"async with a member":        {`mock.AsyncMock(size=2)`, "double member size 2 settles value; a mock"},
		"with a spec and a member":   {`Mock(spec=Shop, size=2)`, "double member size 2"},
		"with a name and a member":   {`Mock(name="shop", size=2)`, "double member size 2; a mock"},
		"members not written":        {`Mock(**{"a.b": 1})`, "double ?"},
		"a member beside others":     {`Mock(size=2, **x)`, "double ?"},
		"an option of the maker":     {`Mock(unsafe=True)`, "double; a mock"},
		"a patch with a member":      {`mock.patch("shop.price", size=2)`, "double for shop.price gives unittest-mock with members ?"},
		"configured with a member":   {`Mock().configure_mock(size=2)`, "double; step ?; a mock"},
		"wraps":                      {`Mock(wraps=Shop)`, "double sets original Shop; a mock"},
		"wraps something or nothing": {`Mock(wraps=f)`, "double ?; a mock"},
		"wraps nothing":              {`Mock(wraps=None)`, "double; a mock"},
		"value assigned":             {`Mock().return_value = 3`, "double; step sets value 3; a mock"},
		"to a member":                {`Mock().save.return_value = 3`, "double; step sets value 3; .save; a mock"},
		"failure assigned":           {`Mock().side_effect = ValueError`, "double; step sets failure ValueError; a mock"},
		"assigned with an operator":  {`Mock().return_value += 3`, "double; step sets value ?; a mock"},
		"assigned to two":            {`Mock().return_value = x = 3`, "double; step sets value binding; a mock"},
		"assigned in a tuple":        {`Mock().return_value, x = 3, 4`, "double; step sets value ?; a mock"},
		"value read":                 {`Mock().return_value.save`, "double; .return_value.save; a mock"},
		"called":                     {`Mock().called`, "double; comparison interaction; passed"},
		"call count":                 {`Mock().call_count`, "double; step; record"},
		"part of the record":         {`Mock().call_args.args`, "nothing"},
		"reset":                      {`Mock().reset_mock()`, "double; step clears; a mock"},
		"reset with its value":       {`Mock().reset_mock(return_value=True)`, "double; step sets value clears ?; a mock"},
		"reset with everything":      {`Mock().reset_mock(return_value=True, side_effect=True)`, "double; step sets value clears ?; a mock"},
		"reset without its value":    {`Mock().reset_mock(return_value=False)`, "double; step clears; a mock"},
		"reset not known":            {`Mock().reset_mock(side_effect=x)`, "double; step clears ?; a mock"},
		"configured":                 {`Mock().configure_mock(return_value=3)`, "double; step sets value 3; a mock"},
		"configured by a member":     {`Mock().configure_mock(**{"save.return_value": 3})`, "double; step ?; a mock"},
		"given another mock":         {`Mock().attach_mock(m, "save")`, "double; none ?; a mock"},
		"given a spec":               {`Mock().mock_add_spec(Shop)`, "double; none ?; a mock"},
		"with the members of a type": {`mock.create_autospec(Shop, return_value=3)`, "double sets value 3"},
		"patch of a dictionary":      {`mock.patch.dict(x, {"a": 1})`, "scoped_state"},
		"every patch ended":          {`mock.patch.stopall()`, "double ends all"},
		"patch":                      {`mock.patch("shop.price")`, "double for shop.price gives unittest-mock with members"},
		"patch with a value":         {`mock.patch("shop.price", return_value=3)`, "double for shop.price sets value 3 gives unittest-mock with members"},
		"patch with another":         {`mock.patch("shop.price", f)`, "double for shop.price sets binding f"},
		"patch with a spec":          {`mock.patch("shop.price", autospec=True)`, "double for shop.price gives unittest-mock"},
		"patch without autospec":     {`mock.patch("shop.price", autospec=False)`, "double for shop.price gives unittest-mock with members"},
		"patch without a spec":       {`mock.patch("shop.price", spec=None, autospec=True)`, "double for shop.price gives unittest-mock"},
		"patch by another maker":     {`mock.patch("shop.price", new_callable=f)`, "double for shop.price gives unittest-mock with members ?"},
		"patch of a member":          {`mock.patch.object(x, "price", new=f)`, "double for x.price sets binding f"},
		"patch started":              {`mock.patch("shop.price").start()`, "double for shop.price gives unittest-mock with members; double; given; a mock"},
		"patch with another started": {`mock.patch("shop.price", f).start()`, "double for shop.price sets binding f; double; given"},
		"patch stopped":              {`mock.patch("shop.price").stop()`, "double for shop.price gives unittest-mock with members; double ends this"},
		"several patches":            {`mock.patch.multiple("shop", price=f)`, "double gives unittest-mock with members ?; ?"},
	})
}

// TestNamedFailure gives a double a failure that a name holds.
func TestNamedFailure(t *testing.T) {
	t.Parallel()
	const source = "Mock(side_effect=err)"
	set, s := frameworks.Builtin(), st.Surface(t, "py")
	for value, want := range map[string]string{
		"ValueError()": "double sets failure err; a mock",
		"3":            "double ?; a mock",
		"":             "double ?; a mock", // assigned twice, so the caller knows no value
	} {
		tree, err := syntax.Parse("x.py", s, []byte(strings.Replace(pythonCall, "HERE", source+"; f("+value+")", 1)))
		if err != nil {
			t.Fatal(err)
		}
		at := strings.Index(pythonCall, "HERE")
		known := func(n syntax.Node) (Held, bool) {
			if value == "" || n.Kind() != syntax.Name || n.Name() != "err" {
				return Held{}, false
			}
			held := expressionAt(tree.Root(), at+len(source)+2).One(syntax.PartArguments)
			if held.Kind() == syntax.Argument {
				held = held.One(syntax.PartValue)
			}
			return Held{From: held}, true
		}
		if got := doubled(Read(Context{Program: resolve.New([]*syntax.Tree{tree}, nil, set, nil), Set: set, Known: known}, expressionAt(tree.Root(), at))); got != want {
			t.Errorf("err is %q\ngot  %s\nwant %s", value, got, want)
		}
	}
}

func TestMonkeypatch(t *testing.T) {
	t.Parallel()
	of := Held{Identity: resolve.Identity{Outcome: resolve.External, Module: "pytest.MonkeyPatch"}, PerTest: true}
	for source, want := range map[string]string{
		`m.setattr(x, "price", f)`:                     "double for x.price sets binding f",
		`m.setattr(x, "price", None)`:                  "double for x.price sets binding ",
		`m.setattr(x, "price", f, raising=False)`:      "double for x.price sets binding f",
		`m.setattr("shop.price", 3)`:                   "double for shop.price sets binding 3",
		`m.setattr("shop.price", 3, raising=False)`:    "double for shop.price sets binding 3",
		`m.setattr("shop.price", None, raising=False)`: "double for shop.price sets binding ",
		`m.setenv("A", "1")`:                           "scoped_state",
		`m.undo()`:                                     "double ends all",
		`m.context()`:                                  "scoped_state gives pytest-monkeypatch-context",
	} {
		if got := heldReads(t, source, of); got != want {
			t.Errorf("%s\ngot  %s\nwant %s", source, got, want)
		}
	}
	ctx := Held{Chain: Chain{name: "pytest-monkeypatch-context"}}
	for source, want := range map[string]string{
		`m.setattr(x, "price", None)`:               "double for x.price sets binding ",
		`m.setattr("shop.price", 3, raising=False)`: "double for shop.price sets binding 3",
	} {
		if got := heldReads(t, source, ctx); got != want {
			t.Errorf("context %s\ngot  %s\nwant %s", source, got, want)
		}
	}
}

// TestMocker reads the fixture of pytest-mock, whose patches start at once.
func TestMocker(t *testing.T) {
	t.Parallel()
	of := Held{Identity: resolve.Identity{Outcome: resolve.External, Module: "pytest_mock.MockerFixture"}, PerTest: true}
	for source, want := range map[string]string{
		`m.patch("shop.price")`:                              "double for shop.price gives unittest-mock with members; given; a mock",
		`m.patch("shop.price", 3)`:                           "double for shop.price sets binding 3; given",
		`m.patch("shop.price", return_value=3)`:              "double for shop.price sets value 3 gives unittest-mock with members; given; a mock",
		`m.patch("shop.price", autospec=True)`:               "double for shop.price gives unittest-mock; given",
		`m.patch("shop.price", new_callable=f)`:              "double for shop.price gives unittest-mock with members ?; given; a mock",
		`m.patch("shop.price").assert_called()`:              "double for shop.price gives unittest-mock with members; check interaction; a mock",
		`m.patch.object(x, "price", side_effect=ValueError)`: "double for x.price sets failure ValueError gives unittest-mock with members; given; a mock",
		`m.patch.dict(x, {"a": 1})`:                          "scoped_state",
		`m.spy(x, "price")`:                                  "double for x.price gives unittest-mock; given",
		`m.spy(x, "price").assert_called_once()`:             "double for x.price gives unittest-mock; check interaction",
		`m.spy(x, "price", duplicate_iterators=True)`:        "double for x.price gives unittest-mock ?; given",
		`m.stub(name="price")`:                               "double",
		`m.Mock(return_value=3)`:                             "double sets value 3; a mock",
		`m.MagicMock().assert_called()`:                      "double; check interaction; a mock",
		`m.AsyncMock(return_value=3)`:                        "double sets value 3 settles value; a mock",
		`m.stopall()`:                                        "double ends all",
		`m.stop(x)`:                                          "nothing",
		`m.price()`:                                          "nothing",
	} {
		if got := heldReads(t, source, of); got != want {
			t.Errorf("%s\ngot  %s\nwant %s", source, got, want)
		}
	}
}

// TestEndOfAPatch reads patches of a value that lasts for one test, and of one of the
// same type that lasts longer, as mocker and session_mocker.
func TestEndOfAPatch(t *testing.T) {
	t.Parallel()
	for _, source := range []string{`m.patch("shop.price")`, `m.patch.object(x, "price")`, `m.patch.dict(x, {"a": 1})`, `m.spy(x, "price")`} {
		of := Held{Identity: resolve.Identity{Outcome: resolve.External, Module: "pytest_mock.MockerFixture"}, PerTest: true}
		if s := heldStep(t, source, of); s.Row.During != "test" || len(s.Unknown) > 0 {
			t.Errorf("%s for each test: lasts %q, unknown %v", source, s.Row.During, s.Unknown)
		}
		of.PerTest = false
		if s := heldStep(t, source, of); s.Row.During != "" || !slices.Equal(s.Unknown, []string{"during"}) {
			t.Errorf("%s for the session: lasts %q, unknown %v", source, s.Row.During, s.Unknown)
		}
	}
}

func heldStep(t *testing.T, source string, of Held) Step {
	t.Helper()
	e, ok := heldRead(t, source, of)
	if !ok || len(e.Steps) != 1 {
		t.Fatalf("%s: not read", source)
	}
	return e.Steps[0]
}

// TestProvidedMock reads a mock that a decorator passes as a parameter.
func TestProvidedMock(t *testing.T) {
	t.Parallel()
	of := Held{Identity: resolve.Identity{Outcome: resolve.External, Module: "unittest.mock.MagicMock"}}
	for source, want := range map[string]string{
		`m.assert_called()`:      "check interaction; a mock",
		`m.save.assert_called()`: "check interaction; .save; a mock",
		`m.return_value = 3`:     "step sets value 3; a mock",
	} {
		if got := heldReads(t, source, of); got != want {
			t.Errorf("%s\ngot  %s\nwant %s", source, got, want)
		}
	}
}

// heldReads reads an expression in which m holds something that the caller knows.
func heldReads(t *testing.T, source string, of Held) string {
	t.Helper()
	return doubled(heldRead(t, source, of))
}

func heldRead(t *testing.T, source string, of Held) (Expression, bool) {
	t.Helper()
	set, s := frameworks.Builtin(), st.Surface(t, "py")
	tree, err := syntax.Parse("x.py", s, []byte(strings.Replace(pythonCall, "HERE", source, 1)))
	if err != nil {
		t.Fatal(err)
	}
	known := func(n syntax.Node) (Held, bool) { return of, n.Kind() == syntax.Name && n.Name() == "m" }
	return Read(Context{Program: resolve.New([]*syntax.Tree{tree}, nil, set, nil), Set: set, Known: known}, expressionAt(tree.Root(), strings.Index(pythonCall, "HERE")))
}

// TestPythonEqualityRows reads values that decide themselves what they equal.
func TestPythonEqualityRows(t *testing.T) {
	t.Parallel()
	file := "import unittest\n" + pythonImports[:strings.Index(pythonImports, "def ")] + "class T(unittest.TestCase):\n    def test_it(self, x):\n        HERE\n"
	readsSource(t, "py", file, nil, nil, map[string]reading{
		"approx":                                    {`self.assertEqual(x, pytest.approx(3))`, "equal close(x expected:3 tolerance:0.000001 tolerance:0.000000000001)"},
		"approx with abs":                           {`self.assertEqual(x, pytest.approx(3, abs=1))`, "equal close(x expected:3 tolerance:0 tolerance:1)"},
		"approx with None":                          {`self.assertEqual(x, pytest.approx(3, abs=None))`, "equal close(x expected:3 tolerance:0.000001 tolerance:0.000000000001)"},
		"approx with both":                          {`self.assertEqual(x, pytest.approx(3, abs=1, rel=2))`, "equal close(x expected:3 tolerance:2 tolerance:1)"},
		"approx with rel":                           {`self.assertEqual(x, pytest.approx(3, 2))`, "equal close(x expected:3 tolerance:2 tolerance:0.000000000001)"},
		"approx with a rel that can be None":        {`self.assertEqual(x, pytest.approx(3, y, 1))`, "equal close(x expected:3 tolerance:1)?"},
		"approx with a rel that can be None, alone": {`self.assertEqual(x, pytest.approx(3, rel=y))`, "equal close(x expected:3 tolerance:y tolerance:0.000000000001)"},
		"approx with a written None for rel":        {`self.assertEqual(x, pytest.approx(3, None, 1))`, "equal close(x expected:3 tolerance:0 tolerance:1)"},
		"approx with None for rel by name":          {`self.assertEqual(x, pytest.approx(3, rel=None, abs=1))`, "equal close(x expected:3 tolerance:0 tolerance:1)"},
		"approx with only a None for rel":           {`self.assertEqual(x, pytest.approx(3, rel=None))`, "equal close(x expected:3 tolerance:0.000001 tolerance:0.000000000001)"},
		"approx with rel, and None for abs":         {`self.assertEqual(x, pytest.approx(3, rel=2, abs=None))`, "equal close(x expected:3 tolerance:2 tolerance:0.000000000001)"},
		"approx with None twice":                    {`self.assertEqual(x, pytest.approx(3, None, None))`, "equal close(x expected:3 tolerance:0.000001 tolerance:0.000000000001)"},
		"approx with a rel, by place":               {`self.assertEqual(x, pytest.approx(3, 2, 1))`, "equal close(x expected:3 tolerance:2 tolerance:1)"},
		"approx with two values of rel":             {`self.assertEqual(x, pytest.approx(3, 1, rel=2))`, "equal close(x)?"},
		"approx with None and a value of rel":       {`self.assertEqual(x, pytest.approx(3, None, rel=2))`, "equal close(x)?"},
		"approx with a value and None of rel":       {`self.assertEqual(x, pytest.approx(3, 2, rel=None))`, "equal close(x)?"},
		"approx with None twice for rel":            {`self.assertEqual(x, pytest.approx(3, None, rel=None))`, "equal close(x)?"},
		"a parameter twice":                         {`self.assertEqual(x, 3, second=4)`, "equal(x)?"},
		"a parameter once":                          {`self.assertEqual(x, second=4)`, "equal(x expected:4)"},
		"approx and NaN":                            {`self.assertEqual(x, pytest.approx(3, nan_ok=True))`, "equal close(x expected:3 tolerance:0.000001 tolerance:0.000000000001 arguments:true)"},
		"approx and no NaN":                         {`self.assertEqual(x, pytest.approx(3, abs=1, nan_ok=False))`, "equal close(x expected:3 tolerance:0 tolerance:1)"},
		"approx and perhaps NaN":                    {`self.assertEqual(x, pytest.approx(3, nan_ok=y))`, "equal close(x expected:3 tolerance:0.000001 tolerance:0.000000000001)?"},
		"anything":                                  {`self.assertEqual(x, ANY)`, "(x expected:{})"},
		"a call":                                    {`self.assertEqual(x, [mock.call(1)])`, "equal(x expected:collection)"},
		"a call with any":                           {`self.assertEqual(x, [mock.call(ANY)])`, "equal(x expected:collection)?"},
		"any by name":                               {`self.assertEqual(x, [mock.call(key=ANY)])`, "equal(x expected:collection)?"},
	})
}

func TestPrintArguments(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		source string
		gaps   int
	}{
		{"print(x)", 0},
		{"print(x, file=None)", 0},
		{"print(x, file=y)", 0},
		{"print(x, **y)", 1},
	} {
		step := heldStep(t, tc.source, Held{})
		if step.Row.Effect != "output" || len(step.Gaps) != tc.gaps {
			t.Errorf("%s: effect=%q gaps=%v", tc.source, step.Row.Effect, step.Gaps)
		}
	}
}

// TestPythonLibrary reads the builtins and the standard library.
func TestPythonLibrary(t *testing.T) {
	t.Parallel()
	file := strings.Replace(pythonCall, "import pytest", "import contextlib, os, pytest, sys, tempfile, unittest, warnings", 1)
	readsAs(t, doubled, "py", file, nil, nil, map[string]reading{
		"type":                  {`isinstance(x, int)`, "comparison type; passed"},
		"size":                  {`len(x)`, "size"},
		"output":                {`print(x)`, "output"},
		"ends":                  {`sys.exit(1)`, "failure"},
		"a call":                {`mock.call(1, key=x)`, "pure"},
		"environment":           {`os.environ.get("A", x)`, "ambient"},
		"skip":                  {`unittest.SkipTest("why")`, "skip"},
		"skip without a module": {`pytest.importorskip("numpy", reason="why")`, "skip"},
		"skip by no parameter":  {`pytest.importorskip("numpy", since=x)`, "?; "},
		"expected failure":      {`pytest.xfail("why")`, "skip"},
		"numpy's warnings":      {`testing.suppress_warnings("once")`, "scoped_state"},
		"numpy's errors":        {`np.errstate(all="ignore")`, "scoped_state"},
		"file":                  {`open("a", encoding="b")`, "resource"},
		"directory":             {`tempfile.TemporaryDirectory(prefix="a")`, "resource"},
		"warnings":              {`warnings.catch_warnings(record=True)`, "scoped_state"},
	})
	property := strings.Replace(pythonCall, "import pytest", "import hypothesis, pytest", 1)
	readsAs(t, doubled, "py", property, nil, nil, map[string]reading{
		"assumption":      {`hypothesis.assume(x > 0)`, "skip"},
		"rejected":        {`hypothesis.reject()`, "skip"},
		"note":            {`hypothesis.note("why")`, "output"},
		"event":           {`hypothesis.event("why", payload=x)`, "output"},
		"target":          {`hypothesis.target(x, label="size")`, "none"},
		"no such name":    {`hypothesis.assert_(x)`, "nothing"},
		"of another name": {`m.assume(x)`, "nothing"},
	})
	method := "import unittest\n\nclass TestShop(unittest.TestCase):\n    def test_price(self, f):\n"
	readsAs(t, doubled, "py", method+"        HERE\n", nil, nil, map[string]reading{
		"skip in a method": {`self.skipTest("why")`, "skip"},
		"fail in a method": {`self.fail("why")`, "failure"},
	})
	readsAs(t, func(e Expression, ok bool) string {
		if !ok || len(e.Steps) != 1 {
			return "nothing"
		}
		return check(e.Steps[0])
	}, "py", strings.Replace(file, "    HERE\n", "    with HERE:\n        f()\n", 1), nil, nil, map[string]reading{
		"suppressed":  {`contextlib.suppress(ValueError, KeyError)`, "(block item:ValueError item:KeyError)"},
		"no handling": {`contextlib.nullcontext(x)`, "(- arguments:x)"},
	})
}

// TestWhatAContextBinds reads a use of m after `with ... as m`. The caller binds m
// to what the context gives, or to what the call returns if the row names nothing else.
// A decorator passes the same value to the test.
func TestWhatAContextBinds(t *testing.T) {
	t.Parallel()
	set, s := frameworks.Builtin(), st.Surface(t, "py")
	file := pythonImports[:strings.Index(pythonImports, "def ")] + "class T(unittest.TestCase):\n    def test_it(self, x, f):\n        with CONTEXT as m:\n            f()\n        HERE\n"
	for _, c := range []struct{ context, use, want string }{
		{`mock.patch("shop.price")`, `m.assert_called()`, "check interaction; a mock"},
		{`mock.patch("shop.price", f)`, `m.assert_called()`, "nothing"},
		{`mock.patch("shop.price", new=f)`, `m.save.assert_called()`, "nothing"},
		{`mock.patch.object(x, "price", f)`, `m.assert_called()`, "nothing"},
		{`mock.patch.object(x, "price")`, `m.save.assert_called()`, "check interaction; .save; a mock"},
		{`self.assertRaises(ValueError)`, `m.exception`, "step; failure"},
		{`self.assertWarns(UserWarning)`, `m.warning`, "step; matched"},
		{`self.assertWarnsRegex(UserWarning, "a")`, `m.warning`, "step; matched"},
	} {
		source := strings.Replace(file, "CONTEXT", c.context, 1)
		at := strings.Index(source, "HERE")
		tree, err := syntax.Parse("x.py", s, []byte(strings.Replace(source, "HERE", c.use, 1)))
		if err != nil {
			t.Fatal(err)
		}
		in := Context{Program: resolve.New([]*syntax.Tree{tree}, nil, set, nil), Set: set}
		e, ok := Read(in, expressionAt(tree.Root(), strings.Index(source, c.context)))
		if !ok {
			t.Errorf("%s has no meaning", c.context)
			continue
		}
		bound := e.Value.Chain
		if last := e.Steps[len(e.Steps)-1]; last.Row.Gives != "" {
			bound = last.Gives
		}
		in.Known = func(n syntax.Node) (Held, bool) {
			return Held{Chain: bound}, bound.name != "" && n.Kind() == syntax.Name && n.Name() == "m"
		}
		if got := doubled(Read(in, expressionAt(tree.Root(), at))); got != c.want {
			t.Errorf("with %s as m: %s\ngot  %s\nwant %s", c.context, c.use, got, c.want)
		}
	}
}
