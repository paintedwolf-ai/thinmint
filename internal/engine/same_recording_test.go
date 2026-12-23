package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestSameRecording(t *testing.T) {
	dbl := &graph.Value{Kind: "id", Name: "m", Double: true}
	otherDbl := &graph.Value{Kind: "id", Name: "other", Double: true}
	mutatedDbl := &graph.Value{Kind: "id", Name: "m", Double: true, ValueMutation: graph.ValueMutation{Was: dbl}}

	op1 := &graph.Operation{Name: "shop.first", Arguments: []*graph.Value{dbl}}
	res1 := &graph.Value{Kind: "call", Origin: op1}
	op1.Results = []*graph.Value{res1}

	op2 := &graph.Operation{Name: "shop.second", Arguments: []*graph.Value{dbl}}
	res2 := &graph.Value{Kind: "call", Origin: op2}
	op2.Results = []*graph.Value{res2}

	unrelatedOp := &graph.Operation{Name: "shop.unrelated"}
	unrelatedRes := &graph.Value{Kind: "call", Origin: unrelatedOp}
	unrelatedOp.Results = []*graph.Value{unrelatedRes}

	directOp := &graph.Operation{Name: "m", Unknown: true}
	directRes := &graph.Value{Kind: "call", Receiver: dbl, Origin: directOp}
	directOp.Results = []*graph.Value{directRes}

	unknownOp := &graph.Operation{Name: "vendor.use", Unknown: true, Arguments: []*graph.Value{dbl}}
	unknownRes := &graph.Value{Kind: "call", Origin: unknownOp}
	unknownOp.Results = []*graph.Value{unknownRes}

	rec := func(recv *graph.Value, kind string, deps ...*graph.Value) *graph.Value {
		return &graph.Value{
			Kind:           "member",
			Receiver:       recv,
			Deps:           append([]*graph.Value{recv}, deps...),
			ValueSemantics: graph.ValueSemantics{Records: kind},
		}
	}

	cases := []struct {
		name string
		a, b *graph.Value
		want query.Truth
	}{
		{"single resolved op matches", rec(dbl, "arguments", res1), rec(dbl, "calls", res1), query.True},
		{"single direct call matches", rec(dbl, "arguments", directRes), rec(dbl, "calls", directRes), query.True},
		{"unrelated non-pure op without receiver or argument is unknown", rec(dbl, "arguments", unrelatedRes), rec(dbl, "calls", unrelatedRes), query.Unknown},
		{"single unresolved non-direct op is unknown", rec(dbl, "arguments", unknownRes), rec(dbl, "calls", unknownRes), query.Unknown},
		{"zero candidate ops is unknown", rec(dbl, "arguments"), rec(dbl, "calls"), query.Unknown},
		{"later check after second call is unknown", rec(dbl, "arguments", res1, res2), rec(dbl, "calls", res1), query.Unknown},
		{"earlier check before second call is false", rec(dbl, "arguments", res1), rec(dbl, "calls", res1, res2), query.False},
		{"multiple distinct ops is unknown", rec(dbl, "arguments", res1, res2), rec(dbl, "calls", res1, res2), query.Unknown},
		{"missing origin on dep is unknown", rec(dbl, "arguments", &graph.Value{Kind: "id"}), rec(dbl, "calls", res1), query.Unknown},
		{"distinct receivers is false", rec(otherDbl, "arguments", res1), rec(dbl, "calls", res1), query.False},
		{"uncertain receiver identity via Was is unknown", rec(mutatedDbl, "arguments", res1), rec(dbl, "calls", res1), query.Unknown},
		{"non-recording value is unknown", dbl, rec(dbl, "calls", res1), query.Unknown},
	}

	for _, tc := range cases {
		if got := sameRecording(tc.a, tc.b); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
