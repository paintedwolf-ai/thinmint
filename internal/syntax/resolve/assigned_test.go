package resolve

import (
	"slices"
	"strings"
	"testing"
)

// The method assigned on an ancestor may be inherited even if a subclass
// overrides the source method. Assignments on other branches do not reach it.
func TestAssignedMethodsKeepTheReceiver(t *testing.T) {
	t.Parallel()
	const source = `from __future__ import annotations
class Base:
    @classmethod
    def choose(cls, other: Base, enabled):
        if enabled:
            cls.read = SOURCE
    @staticmethod
    def read(): pass
    @staticmethod
    def work(): pass
class Left(Base):
    @staticmethod
    def read(): pass
    @staticmethod
    def work(): pass
class Leaf(Left):
    @staticmethod
    def work(): pass
class Right(Base):
    @staticmethod
    def work(): pass
class Both(Left, Right): pass
def use(obj: Left, flag):
    Left.read() #1
    Leaf.read() #2
    Both.read() #3
    obj.read() #4
    task = FIRST.read
    if flag:
        task = LAST.read
    task() #5
`
	for _, order := range [][]string{{"Left", "Right"}, {"Right", "Left"}} {
		for _, rhs := range []string{"cls.work", "Right.work", "other.work"} {
			code := strings.NewReplacer("SOURCE", rhs, "FIRST", order[0], "LAST", order[1]).Replace(source)
			p := project(t, nil, map[string]string{"t.py": code})
			for _, c := range []struct{ mark, text, owners string }{
				{"#1", "Left.read", "Base Left"},
				{"#2", "Leaf.read", "Base Leaf Left"},
				{"#3", "Both.read", "Base Left Right"},
				{"#4", "obj.read", "Base Leaf Left Right"},
				{"#5", "task", "Base Left Right"},
			} {
				want := c.owners
				switch rhs {
				case "Right.work":
					want = "Right"
				case "other.work":
					want = "Base Leaf Left Right"
				}
				fns, complete, _ := p.Functions(at(t, p, "t.py", c.mark, c.text))
				var owners []string
				original := false
				for _, fn := range fns {
					owner := p.fileOf(fn).homeOf(fn).Name()
					switch fn.Name() {
					case "work":
						owners = append(owners, owner)
					case "read":
						original = original || owner == "Left"
					default:
						t.Fatalf("unexpected method %s", fn.Name())
					}
				}
				slices.Sort(owners)
				if !original || complete || strings.Join(owners, " ") != want {
					t.Errorf("%s using %s in order %v: original=%v complete=%v work=%v, want open with original and %s", c.text, rhs, order, original, complete, owners, want)
				}
			}
		}
	}
}
