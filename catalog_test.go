package main

import "testing"

func TestBuiltins(t *testing.T) {
	p := bundledPlanForTests(t)
	t.Log(len(p.Rules), len(p.Predicates), p.Digest)
}
