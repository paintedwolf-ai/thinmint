package resolve

import (
	"strings"
	"testing"
)

// A name written many times has the value of the last write that surely ran,
// unless another one can still be the one that counts.
func TestWritesThatStillCount(t *testing.T) {
	t.Parallel()
	const head, open = "def one(): pass\ndef two(): pass\ndef three(): pass\n", "unknown"
	const two, three = "t.py:2 function", "t.py:3 function"
	for name, c := range map[string]struct{ body, want string }{
		"in a row":                       {"x = three\nx()  #1", three},
		"with another name in a row":     {"x = y = three\nx()  #1", three},
		"to another name":                {"y = three\nx()  #1", two},
		"behind the place":               {"x()  #1\nx = three", two},
		"behind, in the loop":            {"for i in xs:\n    x()  #1\n    x = three", open},
		"behind the loop":                {"for i in xs:\n    x()  #1\nx = three", two},
		"behind, in the outer loop":      {"for i in xs:\n    while on:\n        x()  #1\n    x = three", open},
		"behind the outer loop":          {"for i in xs:\n    while on:\n        x()  #1\nx = three", two},
		"first in the loop":              {"for i in xs:\n    x = three\n    x()  #1\n    x = three", three},
		"after a loop":                   {"for i in xs:\n    x = three\nx()  #1", open},
		"in the other arm":               {"if on:\n    x = three\nelse:\n    x()  #1", two},
		"in the same arm":                {"if on:\n    x = three\n    x()  #1", three},
		"after an arm":                   {"if on:\n    x = three\nx()  #1", open},
		"after an arm and a write":       {"if on:\n    x = three\nx = two\nx()  #1", two},
		"after both arms":                {"if on:\n    x = three\nelse:\n    x = one\nx()  #1", open},
		"in a case":                      {"match on:\n    case 1:\n        x = three\nx()  #1", open},
		"in part of a condition":         {"on and (x := three)\nx()  #1", open},
		"in a handler":                   {"try:\n    x = three\n    work()\nexcept ValueError:\n    x()  #1", open},
		"in a handler, written before":   {"x = three\ntry:\n    work()\nexcept ValueError:\n    x()  #1", three},
		"in the last part of a try":      {"try:\n    work()\n    x = three\nfinally:\n    x()  #1", open},
		"after the handler":              {"try:\n    work()\nexcept ValueError:\n    x = three\nx()  #1", open},
		"in a closure called in between": {"def f():\n    x()  #1\nf()\nx = three\nf()", open},
		"in a closure called at the end": {"def f():\n    x()  #1\nx = three\nf()", three},
		"in a lambda given away":         {"work(lambda: x())  #1\nx = three", open},
		"by a function":                  {"def f():\n    nonlocal x\n    x = three\nf()\nx()  #1", open},
		"by a function further up":       {"def f():\n    nonlocal x\n    x = three\nx = two\nf()\nx()  #1", open},
		"by a function further down":     {"x()  #1\ndef f():\n    nonlocal x\n    x = three", open},
		"by a function, its own":         {"def f():\n    x = three\nf()\nx()  #1", two},
		"removed":                        {"del x\nx()  #1", open},
		"removed and written":            {"del x\nx = three\nx()  #1", three},
		"removed in an arm":              {"if on:\n    del x\n    x()  #1", open},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			start := "x = one\nx = three\nx = one\nx = two\n"
			inside := "def work(*a): pass\ndef run(on, xs):\n    " + strings.ReplaceAll(start+c.body, "\n", "\n    ") + "\n"
			module := "from lib import on, xs\ndef work(*a): pass\n" + strings.ReplaceAll(start+c.body, "nonlocal", "global") + "\n"
			for _, source := range []string{inside, module} {
				p := project(t, nil, map[string]string{"t.py": head + source})
				got := said(p.Identity(at(t, p, "t.py", "#1", "x")))
				if got != c.want {
					t.Errorf("got %s, want %s in\n%s", got, c.want, source)
				}
			}
		})
	}
}

func TestInheritedExternalWrites(t *testing.T) {
	const src = `from remote import Base
class Local(Base):
    def check(self):
        self.send() #call
Base.send.send = 0
Base.send = lambda: None #write
`
	p := project(t, rows{"remote.Base": {"send"}}, map[string]string{"lib.py": src})
	call := at(t, p, "lib.py", "#call", "self.send")
	site := at(t, p, "lib.py", "#write", "Base.send")
	id := p.Identity(call)
	if id.Outcome != External || id.FullName() != "remote.Base.send" || len(id.Writes) != 1 || id.Writes[0] != site {
		t.Fatalf("inherited method %s, writes %v", located(id), id.Writes)
	}
}
