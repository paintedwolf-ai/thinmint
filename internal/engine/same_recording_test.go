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
	putMember := &graph.Value{Kind: "member", Name: "put", Args: []*graph.Value{dbl}, Double: true}
	getMember := &graph.Value{Kind: "member", Name: "get", Args: []*graph.Value{dbl}, Double: true}
	aliasPut := putMember // resolved alias points to the exact same member Value

	helperOp := &graph.Operation{Name: "shop.first", Arguments: []*graph.Value{dbl}}
	helperRes := &graph.Value{Kind: "call", Origin: helperOp}
	helperOp.Results = []*graph.Value{helperRes}

	directOp1 := &graph.Operation{Name: "m", Callee: dbl, Unknown: true}
	directRes1 := &graph.Value{Kind: "call", Origin: directOp1}
	directOp1.Results = []*graph.Value{nil, directRes1}

	directOp2 := &graph.Operation{Name: "m", Callee: dbl, Unknown: true}
	directRes2 := &graph.Value{Kind: "call", Origin: directOp2}
	directOp2.Results = []*graph.Value{directRes2}

	loopOp := &graph.Operation{Name: "m.put", Callee: putMember, InLoop: true, Unknown: true}
	loopRes := &graph.Value{Kind: "call", Receiver: dbl, Origin: loopOp}
	loopOp.Results = []*graph.Value{loopRes}

	putOp := &graph.Operation{Name: "m.put", Callee: putMember, Unknown: true}
	putRes := &graph.Value{Kind: "call", Receiver: dbl, Origin: putOp}
	putOp.Results = []*graph.Value{putRes}

	aliasOp := &graph.Operation{Name: "alias", Callee: aliasPut, Unknown: true}
	aliasRes := &graph.Value{Kind: "call", Origin: aliasOp}
	aliasOp.Results = []*graph.Value{aliasRes}

	getOp := &graph.Operation{Name: "m.get", Callee: getMember, Unknown: true}
	getRes := &graph.Value{Kind: "call", Receiver: dbl, Origin: getOp}
	getOp.Results = []*graph.Value{getRes}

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
		{"single direct call to exact double matches", rec(dbl, "arguments", directRes1), rec(dbl, "calls", directRes1), query.True},
		{"single direct call to exact member matches", rec(putMember, "arguments", putRes), rec(putMember, "calls", putRes), query.True},
		{"resolved alias to exact member matches", rec(putMember, "arguments", aliasRes), rec(putMember, "calls", aliasRes), query.True},
		{"child call does not match parent double", rec(dbl, "arguments", getRes), rec(dbl, "calls", getRes), query.Unknown},
		{"parent call does not match child member double", rec(putMember, "arguments", directRes1), rec(putMember, "calls", directRes1), query.Unknown},
		{"sibling method on shared receiver is unknown", rec(putMember, "arguments", getRes), rec(putMember, "calls", getRes), query.Unknown},
		{"looped call at one source site is unknown", rec(putMember, "arguments", loopRes), rec(putMember, "calls", loopRes), query.Unknown},
		{"distinct member doubles is false", rec(getMember, "arguments", getRes), rec(putMember, "calls", putRes), query.False},
		{"helper receiving double is unknown", rec(dbl, "arguments", helperRes), rec(dbl, "calls", helperRes), query.Unknown},
		{"zero candidate ops is unknown", rec(dbl, "arguments"), rec(dbl, "calls"), query.Unknown},
		{"later check after second call is unknown", rec(dbl, "arguments", directRes1, directRes2), rec(dbl, "calls", directRes1), query.Unknown},
		{"earlier check before second call is symmetrically unknown", rec(dbl, "arguments", directRes1), rec(dbl, "calls", directRes1, directRes2), query.Unknown},
		{"multiple distinct ops is unknown", rec(dbl, "arguments", directRes1, directRes2), rec(dbl, "calls", directRes1, directRes2), query.Unknown},
		{"missing origin on dep is unknown", rec(dbl, "arguments", &graph.Value{Kind: "id"}), rec(dbl, "calls", directRes1), query.Unknown},
		{"distinct receivers is false", rec(otherDbl, "arguments", directRes1), rec(dbl, "calls", directRes1), query.False},
		{"uncertain receiver identity via Was is unknown", rec(mutatedDbl, "arguments", directRes1), rec(dbl, "calls", directRes1), query.Unknown},
		{"non-recording value is unknown", dbl, rec(dbl, "calls", directRes1), query.Unknown},
	}

	for _, tc := range cases {
		if got := sameRecording(tc.a, tc.b); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
		if gotRev := sameRecording(tc.b, tc.a); gotRev != tc.want {
			t.Errorf("%s (reversed): got %v, want %v", tc.name, gotRev, tc.want)
		}
	}
}
