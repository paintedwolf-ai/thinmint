package resolve

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// A class that a file exports where it declares it is the class for others too,
// with its members.
func TestWebExportedClass(t *testing.T) {
	t.Parallel()
	for how, source := range map[string]string{
		"in its place": "export class Item {\n  price() {}\n}\n",
		"in a list":    "class Item {\n  price() {}\n}\nexport { Item }\n",
	} {
		p := project(t, nil, map[string]string{
			"a.js": "import { Item } from './b.js'\nItem //1\nnew Item().price() //2\n", "b.js": source, "package.json": `{"type": "module"}`,
		})
		expect(t, p, "a.js", []want{{"//1", "Item", "b.js:1 class"}, {"//2", "new Item().price", "b.js:2 function"}})
		if made := p.Type(at(t, p, "a.js", "//2", "new Item().price").One(syntax.PartObject)); said(made) != "b.js:1 class" {
			t.Errorf("%s: an object of it is %s (%s)", how, said(made), made.Reason)
		}
	}
}

// A function is an object with items of its own here.
func TestWebItemOfAFunction(t *testing.T) {
	t.Parallel()
	source := "function handler() {}\nfunction run(key) {\n  handler[key]() //1\n  handler['cache']() //2\n  handler() //3\n}\n"
	p := project(t, nil, map[string]string{"a.js": source, "b.ts": source + "function each<T>(x: T) {}\neach['cache']() //4\neach<string>('a') //5\n"})
	for _, w := range []struct{ file, mark, text, is string }{
		{"a.js", "//1", "handler", "unknown"}, {"a.js", "//2", "handler", "unknown"}, {"a.js", "//3", "handler", "a.js:1 function"},
		{"b.ts", "//1", "handler", "unknown"}, {"b.ts", "//2", "handler", "unknown"}, {"b.ts", "//3", "handler", "b.ts:1 function"},
		{"b.ts", "//4", "each", "unknown"}, {"b.ts", "//5", "each", "b.ts:7 function"},
	} {
		n := at(t, p, w.file, w.mark, w.text)
		for n.Kind() != syntax.Call {
			n = n.Parent()
		}
		if id := p.Identity(n); said(id) != w.is {
			t.Errorf("%s %s: got %s, want %s (%s)", w.file, w.mark, said(id), w.is, id.Reason)
		}
	}
}

// An empty place in a list counts, and a default may be what a name gets.
func TestWebNamesFromAList(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{"a.js": `function tax() {}
function rate() {}
const [none, first, second] = [, tax, rate]
none() //1
first() //2
second() //3
const [given = tax] = [undefined]
given() //4
const [, , third] = [tax, rate]
third() //5
`})
	expect(t, p, "a.js", []want{
		{"//1", "none", "a.js:3 name"}, {"//2", "first", "a.js:1 function"}, {"//3", "second", "a.js:2 function"},
		{"//4", "given", "a.js:7 pattern"}, {"//5", "third", "a.js:9 name"},
	})
}
