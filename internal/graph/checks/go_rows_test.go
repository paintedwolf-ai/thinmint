package checks

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

const goFile = `package shop

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

type Shop struct{ suite.Suite }

type Store struct{ mock.Mock }

type Own struct{ suite.Suite }

func (o *Own) T() *Log { return nil }

type Log struct{}

func (l *Log) Fatal(x string) {}

`

// TestGoRows resolves and reads the last statement of each function by the rows
// that come with thinmint.
func TestGoRows(t *testing.T) {
	t.Parallel()
	const (
		test   = "func TestIt(t *testing.T) { "
		method = "func (s *Shop) TestIt() { "
	)
	for source, want := range map[string]string{
		test + `assert.Equal(t, 3, x) }`:                                                       "equal deep same_type(x handle:t expected:3) record, passed",
		test + `assert.NotEqual(t, 3, x) }`:                                                    "not_equal deep same_type(x handle:t expected:3) record, passed",
		test + `assert.EqualValues(t, 3, x) }`:                                                 "equal deep loose(x handle:t expected:3) record, passed",
		test + `assert.Equalf(t, 3, x, "why") }`:                                               "equal deep same_type(x handle:t expected:3 item:why) record, passed",
		test + `require.Equal(t, 3, x) }`:                                                      "equal deep same_type(x handle:t expected:3) end_test, passed",
		test + `assert.New(t).Equal(3, x) }`:                                                   "equal deep same_type(x expected:3) record, passed",
		test + `require.New(t).NoError(err) }`:                                                 "absent(err) end_test, passed",
		test + `assert.Empty(t, "0") }`:                                                        "empty zero(0 handle:t) record, passed",
		test + `assert.Len(t, x, 3) }`:                                                         "equal size(x handle:t expected:3) record, passed",
		test + `assert.Positive(t, x) }`:                                                       "gt(x handle:t bound:0) record, passed",
		test + `assert.Error(t, err) }`:                                                        "present(err handle:t) record, passed",
		test + `assert.EqualError(t, err, "gone") }`:                                           "equal message(err handle:t expected:gone) record, passed",
		test + `assert.InDelta(t, 3, x, 1) }`:                                                  "equal close(x handle:t expected:3 tolerance inside:1) record, passed",
		test + `assert.WithinRange(t, x, y, z) }`:                                              "within(x handle:t bound:y bound:z) record, passed",
		test + `assert.Eventually(t, f, 5, 1) }`:                                               "predicate(- handle:t predicate:f limit:5 limit:1) record, passed",
		test + `assert.NotSubset(t, x, y) }`:                                                   "not superset deep(x handle:t expected:y) record, passed",
		test + `assert.Regexp(t, "^a", x) }`:                                                   "pattern(x handle:t expected:^a) record, passed",
		test + `assert.Panics(t, f) }`:                                                         "must_fail(f handle:t) record, passed",
		test + `assert.PanicsWithError(t, "gone", f) }`:                                        "equal must_fail message(f handle:t expected:gone) record, passed",
		test + `assert.NotPanics(t, f) }`:                                                      "must_not_fail(f handle:t) record, passed",
		test + `assert.ErrorAs(t, err, &y) }`:                                                  "(err handle:t arguments:operator)? record, passed",
		test + `require.FailNow(t, "why") }`:                                                   "failure end_test",
		method + `s.Equal(3, x) }`:                                                             "equal deep same_type(x expected:3) record, passed",
		method + `s.Require().Equal(3, x) }`:                                                   "equal deep same_type(x expected:3) end_test, passed",
		method + `s.Assert().Nil(x) }`:                                                         "absent(x) record, passed",
		`func check(t *testing.T, m *Store) { m.AssertNumberOfCalls(t, "Get", 2) }`:            "interaction(m handle:t call:Get count:2) record, passed",
		`func check(t *testing.T, m *Store) { mock.AssertExpectationsForObjects(t, m) }`:       "verify record",
		`func check(t *testing.T, m *Store) { mock.AssertExpectationsForObjects(t, m, x) }`:    "(- handle:t item:m item:x)? record, passed",
		`func check(t *testing.T, args mock.Arguments) { args.Assert(t, 3) }`:                  "(args handle:t item:3)? record, passed",
		`func check(t *testing.T, m *Store) { if m.IsMethodCallable(t, "Get", 3) { } }`:        "(m handle:t call:Get item:3)?, passed",
		`func check(t *testing.T, m *Store) { m.AssertNotCalled(t, "Get", 3, mock.Anything) }`: "not interaction deep same_type(m handle:t call:Get item:{} item:3) record, passed",
		test + `t.Errorf("a") }`:                                                               "failure record",
		test + `t.Fatal("a") }`:                                                                "failure end_test",
		test + `t.Skip("a") }`:                                                                 "skip end_test",
		test + `assert.Greater(t, x, 3) }`:                                                     "gt(x handle:t bound:3) record, passed",
		test + `assert.NotZero(t, x) }`:                                                        "not predicate(x handle:t) record, passed",
		test + `assert.Condition(t, f) }`:                                                      "predicate(- handle:t predicate:f) record, passed",
		test + `assert.Never(t, f, 5, 1) }`:                                                    "not predicate(- handle:t predicate:f limit:5 limit:1) record, passed",
		test + `assert.Fail(t, "why") }`:                                                       "failure record",
		`func check(a *assert.Assertions) { a.Greater(x, 3, "why") }`:                          "gt(x bound:3 item:why) record, passed",
		`func check(a *require.Assertions) { a.InDelta(3, x, 1) }`:                             "equal close(x expected:3 tolerance inside:1) end_test, passed",
		method + `s.NotSubset(x, y) }`:                                                         "not superset deep(x expected:y) record, passed",
		method + `s.Positive(x) }`:                                                             "gt(x bound:0) record, passed",
		method + `s.WithinRange(x, y, z) }`:                                                    "within(x bound:y bound:z) record, passed",
		method + `s.Eventually(f, 5, 1) }`:                                                     "predicate(- predicate:f limit:5 limit:1) record, passed",
		method + `s.Never(f, 5, 1) }`:                                                          "not predicate(- predicate:f limit:5 limit:1) record, passed",
		method + `s.Condition(f) }`:                                                            "predicate(- predicate:f) record, passed",
		method + `s.Panics(f) }`:                                                               "must_fail(f) record, passed",
		method + `s.PanicsWithError("gone", f) }`:                                              "equal must_fail message(f expected:gone) record, passed",
		method + `s.NotPanics(f) }`:                                                            "must_not_fail(f) record, passed",
		method + `s.NotZero(x) }`:                                                              "not predicate(x) record, passed",
		method + `s.Fail("why") }`:                                                             "failure record",
		`func check(t *testing.T, m *Store) { m.AssertExpectations(t) }`:                       "verify record",
		`func check(t *testing.T, m *Store) { m.AssertCalled(t, "Get", mock.MatchedBy(f)) }`:   "interaction deep same_type(m handle:t call:Get item:{predicate(- predicate:f)}) record, passed",
		`func check(m *Store) { m.On("Get", 3) }`:                                              "verified interaction deep same_type(m call:Get item:3 count least:1 others:expected) record",
		`func check(m *Store) { m.On("Get", mock.Anything).Return(4, nil).Twice() }`:           "verified interaction deep same_type(m call:Get item:{} count:2 others:expected) record",
		`func check(m *Store) { m.On("Get").Times(3).Return(4) }`:                              "verified interaction deep same_type(m call:Get count:3) record",
		`func check(m *Store) { m.On("Get").Maybe() }`:                                         "verified interaction deep same_type(m call:Get count least:0) record",
		`func check(m *Store) { m.On("Get").Times(0) }`:                                        "verified interaction deep same_type(m call:Get count least:1) record",
		`func check(m *Store) { m.On("Get").Return(4).Times(0) }`:                              "verified interaction deep same_type(m call:Get count least:1) record",
		`func check(m *Store) { m.On("Get").Times(1) }`:                                        "verified interaction deep same_type(m call:Get count:1) record",
		`func check(m *Store) { m.On("Get").Maybe().Once() }`:                                  "verified interaction deep same_type(m call:Get count least:0 count:1)? record",
		`func check(m *Store) { m.On("Get").Once().Maybe() }`:                                  "verified interaction deep same_type(m call:Get count:1 count least:0)? record",
		`func check(m *Store) { m.On("Get").Maybe().Times(3) }`:                                "verified interaction deep same_type(m call:Get count least:0 count:3)? record",
		`func check(m *Store) { m.On("Get").Twice().Maybe() }`:                                 "verified interaction deep same_type(m call:Get count:2 count least:0)? record",
		`func check(m *Store) { m.On("Get").NotBefore(c) }`:                                    "verified interaction deep same_type(m call:Get count least:1)? record, ?",
		`func check(m *Store) { m.On("Get", mock.AnythingOfType("int")) }`:                     "verified interaction deep same_type(m call:Get item:{(- arguments:int)?} count least:1 others:expected) record",
		`func check(m *Store) { m.On("Get").Run(f) }`:                                          "verified interaction deep same_type(m call:Get count least:1)? record, ?",
		test + `if bytes.HasPrefix(got, want) { } }`:                                           "prefix(got expected:want), passed",
		`func BenchmarkIt(b *testing.B) { b.SkipNow() }`:                                       "skip end_test",
		test + `if len(x) == 3 { } }`:                                                          "size",
		test + `panic("a") }`:                                                                  "failure throw",
		test + `os.Exit(1) }`:                                                                  "failure end_process",
		test + `log.Fatalf("a", 1) }`:                                                          "failure end_process",
		test + `log.Panicln("a") }`:                                                            "failure throw",
		`func check(l *log.Logger) { l.Fatal("a") }`:                                           "failure end_process",
		test + `fmt.Println("a") }`:                                                            "output",
		test + `log.Print("a") }`:                                                              "output",
		method + `s.InDelta(3, x, 1) }`:                                                        "equal close(x expected:3 tolerance inside:1) record, passed",
		test + `println("a") }`:                                                                "output",
		test + `y := max(1, x) }`:                                                              "pure",
		test + `assert.IsType(t, y, x) }`:                                                      "(x handle:t arguments:y)? record, passed",
		method + `s.Implements((*error)(nil), x) }`:                                            "(x arguments:call)? record, passed",
		method + `s.T().Fatal("gone") }`:                                                       "failure end_test",
		method + `t := s.T(); t.Errorf("gone") }`:                                              "failure record",
		method + `s.T() }`:                                                                     "none",
		`func (o *Own) TestIt() { o.T().Fatal("gone") }`:                                       "nothing",
		test + `t.Helper() }`:                                                                  "none",
		test + `t.Log("a") }`:                                                                  "output",
		test + `assert.IsIncreasing(t, x) }`:                                                   "(x handle:t)? record, passed",
		test + `require.HTTPSuccess(t, h, "GET", "/", nil) }`:                                  "(h handle:t arguments:GET arguments:/ arguments:)? end_test, passed",
		method + `s.EventuallyWithT(f, 5, 1) }`:                                                "holds_checks(f limit:5 limit:1) record, passed",
		test + `x := t.TempDir() }`:                                                            "resource",
		test + `t.Setenv("A", "b") }`:                                                          "scoped_state",
		test + `func(t *testing.T) { t.Fail() }(t) }`:                                          "failure record",
		`func FuzzIt(f *testing.F) { f.Fatal("a") }`:                                           "failure end_test",
		`func check(tb testing.TB) { tb.Helper(); tb.Error() }`:                                "failure record",
		test + `if testing.Short() { } }`:                                                      "ambient",
		test + `if cmp.Equal(want, got) { } }`:                                                 "equal deep same_type(got expected:want), passed",
		test + `d := cmp.Diff(want, got) }`:                                                    "equal deep same_type(got expected:want), difference",
		test + `d := cmp.Diff(want, got, y) }`:                                                 "equal deep same_type(got expected:want)?, difference",
		test + `if reflect.DeepEqual(got, want) { } }`:                                         "equal deep same_type(got expected:want), passed",
		test + `if strings.HasPrefix(got, "a") { } }`:                                          "prefix(got expected:a), passed",
		test + `if strings.EqualFold(got, "a") { } }`:                                          "equal ignores_case(got expected:a), passed",
		test + `if bytes.Equal(got, want) { } }`:                                               "equal deep(got expected:want), passed",
		test + `if errors.Is(err, want) { } }`:                                                 "contains(err expected:want), passed",
		test + `assert.InDeltaSlice(t, y, x, 1) }`:                                             "(x handle:t arguments:y arguments:1)? record, passed",
		test + `assert.InDeltaMapValues(t, y, x, 1) }`:                                         "equal close deep(x handle:t expected:y tolerance:1) record, passed",
		test + `assert.Same(t, y, x) }`:                                                        "identity(x handle:t expected:y) record, passed",
		test + `assert.NotSame(t, y, x) }`:                                                     "nonidentity(x handle:t expected:y) record, passed",
		test + `assert.NotEmpty(t, x) }`:                                                       "nonempty zero(x handle:t) record, passed",
		test + `assert.NotContains(t, x, 3) }`:                                                 "excludes deep(x handle:t expected:3) record, passed",
		test + `assert.Subset(t, x, y) }`:                                                      "superset deep(x handle:t expected:y) record, passed",
		test + `assert.ElementsMatch(t, y, x) }`:                                               "equal deep ignores_order(x handle:t expected:y) record, passed",
		test + `assert.NotElementsMatch(t, y, x) }`:                                            "not_equal deep ignores_order(x handle:t expected:y) record, passed",
		test + `assert.GreaterOrEqual(t, x, 3) }`:                                              "ge(x handle:t bound:3) record, passed",
		test + `assert.Less(t, x, 3) }`:                                                        "lt(x handle:t bound:3) record, passed",
		test + `assert.LessOrEqual(t, x, 3) }`:                                                 "le(x handle:t bound:3) record, passed",
		test + `assert.Negative(t, x) }`:                                                       "lt(x handle:t bound:0) record, passed",
		test + `assert.InEpsilon(t, 3, x, 1) }`:                                                "equal close(x handle:t expected:3 tolerance:1) record, passed",
		test + `assert.InEpsilonSlice(t, y, x, 1) }`:                                           "equal close deep(x handle:t expected:y tolerance:1) record, passed",
		test + `assert.ErrorContains(t, err, "gone") }`:                                        "contains message(err handle:t expected:gone) record, passed",
		test + `assert.ErrorIs(t, err, y) }`:                                                   "contains(err handle:t expected:y) record, passed",
		test + `assert.NotErrorIs(t, err, y) }`:                                                "excludes(err handle:t expected:y) record, passed",
		test + `assert.NotRegexp(t, "^a", x) }`:                                                "not pattern(x handle:t expected:^a) record, passed",
		test + `assert.JSONEq(t, y, x) }`:                                                      "equal deep parsed(x handle:t expected:y) record, passed",
		test + `assert.PanicsWithValue(t, 3, f) }`:                                             "equal must_fail(f handle:t expected:3) record, passed",
		test + `assert.NotEqualValues(t, 3, x) }`:                                              "not_equal deep loose(x handle:t expected:3) record, passed",
		test + `assert.FileExists(t, x) }`:                                                     "present file(x handle:t) record, passed",
		test + `assert.NoFileExists(t, x) }`:                                                   "absent file(x handle:t) record, passed",
		test + `assert.DirExists(t, x) }`:                                                      "predicate(x handle:t) record, passed",
		test + `assert.NoDirExists(t, x) }`:                                                    "not predicate(x handle:t) record, passed",
		test + `assert.EqualExportedValues(t, y, x) }`:                                         "(x handle:t arguments:y)? record, passed",
		test + `assert.IsNotType(t, y, x) }`:                                                   "(x handle:t arguments:y)? record, passed",
		test + `assert.NotImplements(t, y, x) }`:                                               "(x handle:t arguments:y)? record, passed",
		test + `assert.HTTPStatusCode(t, h, "GET", "/", y, 404) }`:                             "(h handle:t arguments:GET arguments:/ arguments:y arguments:404)? record, passed",
		test + `assert.IsNonIncreasing(t, x) }`:                                                "(x handle:t)? record, passed",
		test + `assert.IsDecreasing(t, x) }`:                                                   "(x handle:t)? record, passed",
		test + `assert.IsNonDecreasing(t, x) }`:                                                "(x handle:t)? record, passed",
		`func check(m *Store) { m.On("Get").Panic("a") }`:                                      "verified interaction deep same_type(m call:Get count least:1) record",
		`func check(m *Store) { m.On("Get").After(5) }`:                                        "verified interaction deep same_type(m call:Get count least:1 limit:5) record",
		`func check(m *Store) { m.On("Get", mock.FunctionalOptions(f)) }`:                      "verified interaction deep same_type(m call:Get item:{(- item:f)?} count least:1 others:expected) record",
		test + `t.Skipf("a %d", 1) }`:                                                          "skip end_test",
		test + `t.Chdir("a") }`:                                                                "scoped_state",
		test + `if testing.Verbose() { } }`:                                                    "ambient",
		test + `m := testing.CoverMode() }`:                                                    "ambient",
	} {
		tree, err := syntax.Parse("shop_test.go", st.Surface(t, "go"), []byte(goFile+source))
		if err != nil {
			t.Fatal(err)
		}
		if len(tree.Losses()) > 0 {
			t.Fatalf("%s does not parse", source)
		}
		set := frameworks.Builtin()
		in := Context{Program: resolve.New([]*syntax.Tree{tree}, nil, set, nil), Set: set}
		items := tree.Root().All(syntax.PartItems)
		body := items[len(items)-1].One(syntax.PartBody).All(syntax.PartItems)
		if got := meaning(in, body[len(body)-1]); got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", source, got, want)
		}
	}
}

// meaning reads the first call in n that a row explains.
func meaning(in Context, n syntax.Node) string {
	if e, ok := Read(in, n); ok && n.Kind() == syntax.Call {
		var out []string
		for _, s := range e.Steps {
			if s.Row.Effect == "step" {
				continue
			}
			part := s.Row.Effect
			if s.Row.Effect == "check" || s.Row.Effect == "comparison" {
				part = stated(s)
			}
			if s.Row.Failure != "" {
				part += " " + s.Row.Failure
			}
			out = append(out, part)
		}
		for range e.Gaps {
			out = append(out, "?")
		}
		if is := e.Value.Is; is == "passed" || is == "difference" {
			out = append(out, is)
		}
		return strings.Join(out, ", ")
	}
	for _, c := range n.Children() {
		if m := meaning(in, c); m != "nothing" {
			return m
		}
	}
	return "nothing"
}

// stated is check with the view, and with what a row counts as empty.
func stated(s Step) string {
	head, rest, _ := strings.Cut(check(s), "(")
	if s.Row.Zero {
		head += " zero"
	}
	if s.Subject.View != "" {
		head += " " + s.Subject.View
	}
	return head + "(" + rest
}
