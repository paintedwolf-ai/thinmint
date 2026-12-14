package main

import "testing"

func TestBuiltins(t *testing.T) {
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(len(p.Rules), len(p.Predicates), p.Digest)
}
