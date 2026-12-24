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
	const source = `class Root:
    @staticmethod
    def work(): pass
class Base(Root):
    @classmethod
    def choose(cls, other: Root, unknown, enabled):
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
		for _, rhs := range []string{"cls.work", "Right.work", "other.work", "unknown.work"} {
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
					want = "Base Leaf Left Right Root"
				case "unknown.work":
					want = ""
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

// An open base or a receiver assigned elsewhere prevents narrowing the write.
func TestAssignedMethodWithOpenReceiver(t *testing.T) {
	t.Parallel()
	const source = `class Base:
    def read(self): pass
    def work(self): pass
    def install(self, replacement):
        self.read = self.work
        LATER
class Left(Base):
    def work(self): pass
class Right(Base):
    def work(self): pass
class Leaf(BASES): pass
Leaf.read(Leaf()) #1
`
	for _, c := range []struct{ later, bases, want string }{
		{"pass", "Left", "t.py:2 function, t.py:3 function, t.py:8 function"},
		{"self = replacement", "Left", "t.py:2 function, t.py:3 function, t.py:8 function, t.py:10 function"},
		{"pass", "Left, missing", "t.py:2 function, t.py:3 function, t.py:8 function, t.py:10 function"},
	} {
		code := strings.NewReplacer("LATER", c.later, "BASES", c.bases).Replace(source)
		p := project(t, nil, map[string]string{"t.py": code})
		expectRuns(t, p, "t.py", []runs{{"#1", "Leaf.read", c.want, false}})
	}
}
