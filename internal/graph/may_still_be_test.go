package graph

import "testing"

func TestValueMayStillBe(t *testing.T) {
	v0 := &Value{Kind: "member", Raw: "prod.state"}
	other := &Value{Kind: "text", Raw: `"other"`}
	callRes := &Value{Kind: "call", Raw: "transform(v0)", Deps: []*Value{v0}}

	v1 := &Value{Kind: "id", Unknown: true, ValueMutation: ValueMutation{Was: v0}}
	sibA := &Value{Kind: "id", Unknown: true, ValueMutation: ValueMutation{Was: v0}}
	sibB := &Value{Kind: "id", Unknown: true, ValueMutation: ValueMutation{Was: v0}}
	diamond := &Value{Kind: JoinKind, Unknown: true, Deps: []*Value{sibA, sibB}}
	defJoin := &Value{Kind: JoinKind, Unknown: true, Deps: []*Value{{Kind: "text", Raw: `"a"`}, {Kind: "text", Raw: `"b"`}}}
	afterDef := &Value{Kind: "id", Unknown: true, ValueMutation: ValueMutation{Was: other}}

	// Cyclic graphs must terminate.
	cycA := &Value{Kind: JoinKind, Unknown: true}
	cycB := &Value{Kind: JoinKind, Unknown: true, Deps: []*Value{cycA}}
	cycA.Deps = []*Value{cycB}
	wasCycA := &Value{Kind: "id", Unknown: true}
	wasCycB := &Value{Kind: "id", Unknown: true, ValueMutation: ValueMutation{Was: wasCycA}}
	wasCycA.Was = wasCycB

	// Deep shared join DAG must stay linear in node count, not exponential.
	dag := v0
	for range 40 {
		dag = &Value{Kind: JoinKind, Unknown: true, Deps: []*Value{dag, dag}}
	}

	for _, tc := range []struct {
		name string
		a, b *Value
		want bool
	}{
		{"nil_left", nil, v0, false},
		{"nil_right", v0, nil, false},
		{"same_pointer", v0, v0, false},
		{"unrelated", v0, other, false},
		{"call_dep_not_join", callRes, v0, false},
		{"linear_was", v1, v0, true},
		{"sibling_was", sibA, sibB, true},
		{"diamond_vs_pred", diamond, v0, true},
		{"pred_vs_diamond", v0, diamond, true},
		{"definite_join_vs_pred", defJoin, v0, false},
		{"after_def_vs_pred", afterDef, v0, false},
		{"join_cycle_connected", cycA, cycB, true},
		{"join_cycle_disjoint", cycA, v0, false},
		{"was_cycle_connected", wasCycA, wasCycB, true},
		{"was_cycle_disjoint", wasCycA, v0, false},
		{"shared_dag_connected", dag, v0, true},
		{"shared_dag_disjoint", dag, other, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.a.MayStillBe(tc.b); got != tc.want {
				t.Errorf("MayStillBe = %v, want %v", got, tc.want)
			}
		})
	}
}
