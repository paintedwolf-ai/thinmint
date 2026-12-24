package engine

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A variable that the test sets itself does not depend on the machine.
func TestAmbientOfAVariableThatTheTestSets(t *testing.T) {
	text := func(s string) *graph.Value { return &graph.Value{Kind: "text", Raw: `"` + s + `"`} }
	call := func(setup bool, args ...*graph.Value) *graph.Operation {
		return &graph.Operation{MockSetup: setup, Arguments: args}
	}
	outside := &graph.Value{Kind: "member", Raw: "os.environ"}
	for name, c := range map[string]struct {
		before, after []*graph.Operation
		writes        []graph.Write
		want          query.Truth
	}{
		"not set":                 {nil, nil, nil, query.True},
		"set before":              {[]*graph.Operation{call(true, text("CI"), text("1"))}, nil, nil, query.Unknown},
		"set after":               {nil, []*graph.Operation{call(true, text("CI"), text("1"))}, nil, query.True},
		"another one set":         {[]*graph.Operation{call(true, text("HOME"), text("1"))}, nil, nil, query.True},
		"one with a name unknown": {[]*graph.Operation{call(true, &graph.Value{Kind: "name", Unknown: true}, text("1"))}, nil, nil, query.Unknown},
		"all removed":             {[]*graph.Operation{call(true)}, nil, nil, query.Unknown},
		"a call of the handle":    {[]*graph.Operation{{MockSetup: true, Results: []*graph.Value{{Receiver: &graph.Value{TestingHandle: true}}}}}, nil, nil, query.True},
		"passed to another call":  {[]*graph.Operation{call(false, text("CI"))}, nil, nil, query.True},
		"element written":         {nil, nil, []graph.Write{{Object: outside, Key: text("CI")}}, query.Unknown},
		"another element":         {nil, nil, []graph.Write{{Object: outside, Key: text("HOME")}}, query.True},
		"any element":             {nil, nil, []graph.Write{{Object: outside}}, query.Unknown},
		"element of its own":      {nil, nil, []graph.Write{{Object: &graph.Value{Kind: "collection"}, Key: text("CI")}}, query.True},
	} {
		read := call(false, text("CI"))
		v := &graph.Value{Kind: "call", Ambient: true, Origin: read}
		a := newArena()
		a.wrap(&graph.Test{Operations: slices.Concat(c.before, []*graph.Operation{read}, c.after), Writes: c.writes})
		if got := a.fact("ambient", []any{a.wrap(v)}); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
		compared := &graph.Value{Kind: "expression", Name: "!=", Ambient: true, Deps: []*graph.Value{v, text("")}}
		if got := a.fact("ambient", []any{a.wrap(compared)}); got != c.want {
			t.Errorf("%s, compared: %s, want %s", name, got, c.want)
		}
	}
}

func TestAmbientFollowsWhatAValueIsComputedFrom(t *testing.T) {
	variable := &graph.Value{Kind: "call", Ambient: true}
	text := &graph.Value{Kind: "text", Raw: `""`}
	unseen := &graph.Value{Kind: "call", Origin: &graph.Operation{Unknown: true}}
	compared := func(with ...*graph.Value) *graph.Value {
		return &graph.Value{Kind: "expression", Name: "!=", Deps: append(with, text)}
	}
	for name, c := range map[string]struct {
		value *graph.Value
		want  query.Truth
	}{
		"the variable":              {variable, query.True},
		"a comparison with it":      {compared(variable), query.True},
		"a comparison of that":      {compared(compared(variable)), query.True},
		"a comparison of a literal": {compared(text), query.False},
		"an unknown call":           {compared(unseen), query.Unknown},
		"both":                      {compared(unseen, variable), query.True},
		"production code given it":  {&graph.Value{Kind: "call", Origin: &graph.Operation{Production: true}, Args: []*graph.Value{variable}}, query.False},
	} {
		a := newArena()
		if got := a.fact("ambient", []any{a.wrap(c.value)}); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

func TestAmbientDirectEnvironAssignmentLowered(t *testing.T) {
	for name, tc := range map[string]struct {
		src  string
		want query.Truth
	}{
		"same key": {
			src:  "import os\ndef test_env():\n    os.environ['CI'] = '1'\n    assert os.getenv('CI') == '1'\n",
			want: query.Unknown,
		},
		"different key": {
			src:  "import os\ndef test_env():\n    os.environ['HOME'] = '/tmp'\n    assert os.getenv('CI') == '1'\n",
			want: query.True,
		},
		"unresolved key": {
			src:  "import os\ndef test_env(k):\n    os.environ[k] = '1'\n    assert os.getenv('CI') == '1'\n",
			want: query.Unknown,
		},
		"write after read (conservative)": {
			src:  "import os\ndef test_env():\n    assert os.getenv('CI') == '1'\n    os.environ['CI'] = '1'\n",
			want: query.Unknown,
		},
	} {
		t.Run(name, func(t *testing.T) {
			idx := index.New(map[string]bool{"test_env.py": true}, nil)
			if err := idx.Add("test_env.py", []byte(tc.src)); err != nil {
				t.Fatal(err)
			}
			rev := idx.Open()
			tests := rev.Tests("test_env.py")
			if len(tests) != 1 {
				t.Fatalf("expected 1 test, got %d (failed=%v)", len(tests), rev.Failed())
			}
			gt := tests[0]
			if len(gt.Writes) == 0 {
				t.Fatalf("expected Test.Writes to record os.environ assignment, got empty")
			}
			var reads []*graph.Value
			for _, v := range gt.Values {
				if v.Ambient && v.Origin != nil && strings.Contains(v.Origin.Name, "getenv") {
					reads = append(reads, v)
				}
			}
			if len(reads) != 1 {
				t.Fatalf("expected 1 ambient os.getenv call value, got %d", len(reads))
			}
			a := newArena()
			a.wrap(gt)
			if got := a.fact("ambient", []any{a.wrap(reads[0])}); got != tc.want {
				t.Errorf("%s: ambient = %s, want %s", name, got, tc.want)
			}
		})
	}
}

func TestAmbientFromLoweredEnvironWrites(t *testing.T) {
	for name, tc := range map[string]struct {
		before string
		want   query.Truth
	}{
		"same key":          {"os.environ['CI'] = '1'\n", query.Unknown},
		"different key":     {"os.environ['HOME'] = '1'\n", query.True},
		"unresolved key":    {"os.environ[key] = '1'\n", query.Unknown},
		"local dict":        {"d = {}\n    d['CI'] = '1'\n", query.True},
		"del same key":      {"del os.environ['CI']\n", query.Unknown},
		"del different key": {"del os.environ['HOME']\n", query.True},
		"pop same key":      {"os.environ.pop('CI', None)\n", query.Unknown},
		"alias pop":         {"env = os.environ\n    env.pop('CI', None)\n", query.Unknown},
		"clear":             {"os.environ.clear()\n", query.Unknown},
		"harmless print":    {"print('CI')\n", query.True},
		"os.unsetenv":       {"os.unsetenv('CI')\n", query.True},
	} {
		t.Run(name, func(t *testing.T) {
			src := "import os\ndef test_env():\n    " + tc.before + "    x = os.getenv('CI')\n    assert x == '1'\n"
			a, g := traceTest(t, "test_env.py", src)
			var readVal *graph.Value
			for _, op := range g.Operations {
				if len(op.Results) == 1 && op.Results[0].Ambient && op.Name == "os.getenv" {
					readVal = op.Results[0]
					break
				}
			}
			if readVal == nil {
				t.Fatalf("missing os.getenv result in %+v", g.Operations)
			}
			if got := a.fact("ambient", []any{a.wrap(readVal)}); got != tc.want {
				t.Errorf("%s: ambient = %s, want %s (writes=%+v)", name, got, tc.want, g.Writes)
			}
		})
	}
}
