package syntax

import (
	"runtime"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// statements are lines to repeat in a block. Some look at the ones next to them,
// and some are read by an escape.
var statements = map[string]struct {
	before, after string
	lines         []string
}{
	"cpp":   {"void f() {\n", "}", []string{"x = 1;", "CHECK(a == b);", "SECTION(a) { x = 1; }", "[[likely]] x = 1;", "#define A 1"}},
	"cs":    {"class A { void F() {\n", "} }", []string{"x = 1;", "using var x = f();"}},
	"go":    {"package p\n\nfunc F() {\n", "}", []string{"x = 1", "defer f()", "// a\nx = 1"}},
	"java":  {"class A { void f() {\n", "} }", []string{"x = 1;", "@A int x = 1;"}},
	"js":    {"async function f() {\n", "}", []string{"x = 1;", "using x = f();", "f(a.b.c);"}},
	"kt":    {"fun f() {\n", "}", []string{"x = 1", "@A val x = 1"}},
	"php":   {"<?php\nfunction f() {\n", "}", []string{"$x = 1;", "/** @var A $x */ $x = 1;", "#[A] fn() => 1;"}},
	"py":    {"", "", []string{"x = 1", "@a\ndef f(): pass", "# a\nx = 1"}},
	"rb":    {"def f\n", "end", []string{"x = 1", "x = <<A\na\nA", "private"}},
	"rs":    {"fn f() {\n", "}", []string{"x = 1;", "a!(x y);", "#[a] let x = 1;", "#[cfg(a)] x();"}},
	"swift": {"func f() {\n", "}", []string{"x = 1", "defer { f() }"}},
	"ts":    {"async function f() {\n", "}", []string{"x = 1;", "using x = f();", "type A = B;"}},
	"tsx":   {"async function f() {\n", "}", []string{"x = 1;", "using x = f();", "type A = B;"}},
}

// workOn counts what converting source takes: the nodes that are compared or
// gone past, and the bytes that are allocated.
func workOn(t *testing.T, s *language.Surface, source string) (steps, bytes uint64) {
	t.Helper()
	m, err := mappings[s.Name+".yaml"]()
	if err != nil {
		t.Fatal(err)
	}
	var from, to runtime.MemStats
	runtime.ReadMemStats(&from)
	c, err := m.converter("x", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	c.blocks = &blocks{} // whether an earlier file left some is chance
	if _, err := c.tree(s); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&to)
	return uint64(c.steps), to.TotalAlloc - from.TotalAlloc
}

// Twice the source takes about twice the work. It is counted and not timed, so
// it is the same on every machine.
func TestWorkGrowsWithTheSource(t *testing.T) {
	for _, s := range language.Surfaces() {
		if mappings[s.Name+".yaml"] == nil {
			continue
		}
		t.Run(s.Name, func(t *testing.T) {
			grows := func(name string, n int, source func(n int) string) {
				steps, bytes := workOn(t, s, source(n/2))
				moreSteps, moreBytes := workOn(t, s, source(n))
				if 2*moreSteps > 5*steps || 2*moreBytes > 5*bytes {
					t.Errorf("%s: from %d to %d, the steps go from %d to %d and the bytes from %d to %d", name, n/2, n, steps, moreSteps, bytes, moreBytes)
				}
			}
			w, in := around[s.Name], statements[s.Name]
			if len(in.lines) == 0 {
				t.Fatal("no statements to repeat")
			}
			grows("elements", 20_000, func(n int) string { return w[0] + "f(a" + strings.Repeat(", 1", n) + ")" + w[1] })
			grows("levels", 500, func(n int) string { return w[0] + strings.Repeat("f(", n) + strings.Repeat(")", n) + w[1] })
			for _, line := range in.lines {
				grows(line, 5_000, func(n int) string { return in.before + strings.Repeat(line+"\n", n) + in.after })
			}
		})
	}
}
