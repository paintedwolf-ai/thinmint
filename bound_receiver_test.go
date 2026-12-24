package main

import (
	"fmt"
	"testing"
)

func TestBoundMethodChanges(t *testing.T) {
	for _, tc := range []struct {
		name, global, body string
		idle, unresolved   bool
	}{
		{"direct", "", "box.change()", false, false},
		{"local", "", "update := box.change; update()", false, false},
		{"different", "", "update := other.change; update()", true, false},
		{"read", "", "read := box.read; read()", true, false},
		{"copy read", "", "read := box.readCopy; read()", true, false},
		{"copy with pointer", "", "holder := Box{}; holder.next = box; edit := holder.follow; edit()", false, false},
		{"package", "var update = box.change", "update()", false, false},
		{"independent package", "var update = other.change", "update()", true, false},
		{"captured before rebind", "", "p := box; update := p.change; p = other; update()", false, false},
		{"unrelated after rebind", "", "p := other; update := p.change; p = box; update()", true, false},
		{"rebound package name", "var update = box.change", "old := box; box = other; update(); box = old", false, true},
		{"explicit receiver", "", "p := Box{}; p.next = box; Box.follow(p)", false, true},
		{"explicit receiver alias", "", "p := Box{}; p.next = box; update := Box.follow; update(p)", false, true},
		{"package expression", "var update = Box.follow", "p := Box{}; p.next = box; update(p)", false, true},
		{"explicit destination", "", "p := Box{}; Box.write(p, box)", false, true},
		{"explicit destination alias", "", "p := Box{}; write := Box.write; write(p, box)", false, true},
		{"package destination", "var write = Box.write", "p := Box{}; write(p, box)", false, true},
		{"reads destination", "", "p := Box{}; Box.inspect(p, box)", true, false},
		{"bound destination", "", "p := Box{}; write := p.write; write(other)", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf(`package calc

import "testing"

type Box struct{ n int; next *Box }
func (b *Box) change() { b.n = 2 }
func (b *Box) read() int { return b.n }
func (b Box) readCopy() int { return b.n }
func (b Box) follow() { b.next.n = 2 }
func (b Box) write(dst *Box) { dst.n = 2 }
func (b Box) inspect(dst *Box) int { return dst.n }
var box = &Box{}
var other = &Box{}
%s

func TestTarget(t *testing.T) {
    box.n = 1
    %s
    if box.n == 1 { return }
    if Double(1) != 2 { t.Fatal() }
}
`, tc.global, tc.body)
			rep := scanAllRules(t, map[string]string{
				"calc.go":      "package calc\nfunc Double(x int)int{return x*2}\n",
				"calc_test.go": src,
			})
			d := requireDiagnostic(t, rep, "TestTarget")
			if d.Checks != 1 || d.Skipped || d.Unresolved != tc.unresolved {
				t.Fatalf("want one active check, unresolved=%v, got %+v", tc.unresolved, d)
			}
			for _, id := range []string{"T409", "T702"} {
				if hasRule(rep, id) != tc.idle {
					t.Errorf("%s: want idle=%v, diagnostic=%+v", id, tc.idle, d)
				}
			}
		})
	}
}
