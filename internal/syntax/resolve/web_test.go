package resolve

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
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

func TestClassValueSpace(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"names.ts", "names.tsx"} {
		const source = `export class Array {}
abstract class Promise {}
interface Set {}
type Map = string
interface Date {}
function Date() {}
use(Array) //1
use(Promise) //2
use(Set) //3
use(Map) //4
use(Date) //5
let item: Array //6
let stamp: Date //7
new Set() //8
new Map() //9
`
		p := project(t, nil, map[string]string{file: source})
		expect(t, p, file, []want{
			{"//1", "Array", file + ":1 class"},
			{"//2", "Promise", file + ":2 class"},
			{"//3", "Set", "external globalThis.Set"},
			{"//4", "Map", "external globalThis.Map"},
			{"//5", "Date", file + ":6 function"},
			{"//6", "Array", file + ":1 class"},
			{"//7", "Date", file + ":5 class"},
			{"//8", "Set", "external globalThis.Set"},
			{"//9", "Map", "external globalThis.Map"},
		})
	}
}

func TestConstructorThroughCompanion(t *testing.T) {
	t.Parallel()
	const class = "export class Cart { total(){return 3} }"
	for _, ext := range []string{".ts", ".tsx"} {
		for _, extra := range []string{"export namespace Cart {export interface Item {}}", "export interface Cart {}"} {
			for _, pair := range [][2]string{{class, extra}, {extra, class}} {
				source := "shop" + ext
				files := map[string]string{
					source:          pair[0] + "\n" + pair[1] + "\nnew Cart().total() //1\n",
					"relay" + ext:   "export {Cart as Basket} from './shop'",
					"through" + ext: "import {Cart as B} from './shop'; export {B as Basket}",
				}
				for file, stmt := range map[string]string{
					"named":  "import { Cart as Basket } from './shop'",
					"direct": "import { Basket } from './relay'",
					"chain":  "import { Basket } from './through'",
				} {
					files[file+ext] = stmt + "\nnew Basket().total() //1\n"
				}
				files["whole"+ext] = "import * as api from './shop'\nnew api.Cart().total() //1\n"
				p := project(t, nil, files)
				line := ":1 "
				if pair[1] == class {
					line = ":2 "
				}
				for file, name := range map[string]string{source: "Cart", "named" + ext: "Basket", "chain" + ext: "Basket", "direct" + ext: "Basket", "whole" + ext: "api.Cart"} {
					expect(t, p, file, []want{
						{"//1", name, source + line + "class"},
						{"//1", "new " + name + "().total", source + line + "function"},
					})
				}
			}
		}
	}
}

func TestImportUseSpace(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{".ts", ".tsx"} {
		const fn = "export function price() {}"
		const typ = "export interface price { amount: number }"
		for _, pair := range [][2]string{{fn, typ}, {typ, fn}} {
			file, source := "client"+ext, "shop"+ext
			p := project(t, nil, map[string]string{
				source: pair[0] + "\n" + pair[1],
				file:   "import { price } from './shop'\nlet v: price //1\nprice() //2\nuse(price) //3\n",
			})
			value, typeID := source+":1 function", source+":2 class"
			if pair[1] == fn {
				value, typeID = source+":2 function", source+":1 class"
			}
			expect(t, p, file, []want{{"//1", "price", typeID}, {"//2", "price", value}, {"//3", "price", value}})
		}
	}
}

func TestNamespaceValueSpace(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"names.ts", "names.tsx"} {
		for source, wantID := range map[string]string{
			"namespace Array {}": "unknown",
			"namespace Array { export const enum A { X } export const x = 1 }":     file + ":1 class",
			"namespace Array { export const x = 1; export const enum A { X } }":    file + ":1 class",
			"namespace Array { export type Item = number }":                        "external globalThis.Array",
			"namespace Array { export namespace Child { export interface T {} } }": "external globalThis.Array",
			"namespace Array { export namespace Child { export const x = 1 } }":    file + ":1 class",
			"namespace Array { export class Item {} }":                             file + ":1 class",
			"class Array {}\nnamespace Array { export type Item = number }":        file + ":1 class",
			"namespace Array { export type Item = number }\nclass Array {}":        file + ":2 class",
			"class Array {}\nnamespace Array { export function add() {} }":         file + ":2 class",
		} {
			p := project(t, nil, map[string]string{file: source + "\nuse(Array) //1\n"})
			if got := said(p.Identity(at(t, p, file, "//1", "Array"))); got != wantID {
				t.Errorf("%s: %s gives %s, want %s", file, source, got, wantID)
			}
		}
	}
}

func TestTypeOnlyCompanion(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"names.ts", "names.tsx"} {
		const companion = "namespace test { export interface Fixtures {} }"
		for _, def := range []string{"function test() {}", "const test = () => 1"} {
			for _, pair := range [][2]string{{def, companion}, {companion, def}} {
				p := project(t, nil, map[string]string{file: pair[0] + "\n" + pair[1] + "\ntest() //1\nuse(test) //2\n"})
				for _, site := range []string{"//1", "//2"} {
					id := p.Identity(at(t, p, file, site, "test"))
					if id.Outcome != Definite || id.Decl.Kind() == syntax.Class {
						t.Errorf("%s: %s gives %s (%s)", file, pair, said(id), id.Reason)
					}
				}
			}
		}
		const uncertain = "namespace Array { export namespace Child { export const enum Code { Ready } } }"
		p := project(t, nil, map[string]string{file: uncertain + "\nuse(Array) //1\n"})
		expect(t, p, file, []want{{"//1", "Array", "unknown"}})
	}
}

func TestClassExpressionScope(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"names.js", "names.ts", "names.tsx"} {
		const source = `const Other = class Array {
  get() { return Array } //1
}
use(Array) //2
use(Other.Array) //3
`
		p := project(t, nil, map[string]string{file: source})
		expect(t, p, file, []want{
			{"//1", "Array", file + ":1 class"},
			{"//2", "Array", "external globalThis.Array"},
			{"//3", "Other.Array", "unknown"},
		})
	}
}

func TestQualifiedTypeWithoutNamespaceValue(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{".ts", ".tsx"} {
		const types = `export namespace Models {
  export interface User { id: string }
}
`
		const uses = `let u: Models.User //1
use(Models) //2
`
		for _, imported := range []bool{false, true} {
			source := "types" + ext
			file := source
			files := map[string]string{source: types}
			if imported {
				file = "client" + ext
				files[file] = "import { Models } from './types'\n"
			}
			files[file] += uses
			p := project(t, nil, files)
			expect(t, p, file, []want{
				{"//1", "Models.User", source + ":2 class"},
				{"//2", "Models", "unknown"},
			})
		}
	}
}

func TestEnumValueSpace(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"names.ts", "names.tsx"} {
		const source = `export enum Range { Low = 1, High = 9 }
const enum State { Ready }
use(Range.Low) //1
let state: State //2
use(State.Ready) //3
`
		p := project(t, nil, map[string]string{file: source})
		expect(t, p, file, []want{
			{"//1", "Range.Low", file + ":1 field"},
			{"//2", "State", file + ":2 class"},
			{"//3", "State", "unknown"},
		})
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

// Include recovered trees. Even when the grammar cannot read a modifier,
// a surviving wildcard must not establish a value through that modifier.
func TestWildcardExports(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{".ts", ".tsx"} {
		parse := func(path, src string) *syntax.Tree {
			t.Helper()
			surface, _ := language.ForPath(path)
			tree, err := syntax.Parse(path, surface, []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			return tree
		}
		for _, tc := range []struct{ clause, pick, call string }{
			{"*", "test", "test"},
			{"* as suite", "suite", "suite.test"},
		} {
			source := "import {" + tc.pick + "} from './bridge'\n" + tc.call + "('renders', () => {}) // use"
			use := parse("test"+ext, source)
			for _, modifier := range []string{"", "type "} {
				src := "export " + modifier + tc.clause + " from 'vitest'"
				bridge := parse("bridge"+ext, src)
				program := New([]*syntax.Tree{bridge, use}, nil, rows{"vitest": {"test"}}, nil)
				id := program.Identity(at(t, program, use.Path(), "// use", tc.call))
				if modifier != "" {
					if id.Outcome != Unknown {
						t.Errorf("%s: %s supplies %s", ext, src, said(id))
					}
				} else if id.Outcome != External || id.FullName() != "vitest.test" {
					t.Errorf("%s: %s supplied %s (%s)", ext, src, said(id), id.Reason)
				}
			}
		}
	}
}

func TestSiblingProjections(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"a.js", "a.ts", "a.tsx"} {
		p := project(t, rows{"vitest": {"test", "expect"}}, map[string]string{
			path: `import * as api from 'vitest'
const {test: run, expect: check} = api
run('example', () => {}) //1
check(1) //2
`,
		})
		expect(t, p, path, []want{
			{"//1", "run", "external vitest.test"},
			{"//2", "check", "external vitest.expect"},
		})
	}
}

func TestIteratedType(t *testing.T) {
	const src = `class Store {}
function visit(stores: Store[]) {
    for (const key in stores) {
        consume(key) //1
    }
    for (const item of stores) {
        consume(item) //2
    }
}`
	for _, file := range []string{"visit.ts", "visit.tsx"} {
		p := project(t, nil, map[string]string{file: src})
		if key := p.Type(at(t, p, file, "//1", "key")); key.Outcome != Unknown {
			t.Errorf("%s: unexpected key type %s", file, said(key))
		}
		if item := p.Type(at(t, p, file, "//2", "item")); item.Outcome != Definite || item.Decl.Kind() != syntax.Class {
			t.Errorf("%s: expected Store item, got %s", file, said(item))
		}
	}
}

func TestTSXGenericArrowKnownBody(t *testing.T) {
	t.Parallel()

	t.Run("closed generic arrow resolves to sole complete lambda", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"a.tsx": "const same = <T,>(x: T) => x\nsame(3) //1\n",
		})
		node := at(t, p, "a.tsx", "//1", "same")
		if losses := p.fileOf(node).tree.Losses(); len(losses) != 0 {
			t.Fatalf("unexpected parse losses: %d", len(losses))
		}
		fns, complete, _ := p.Functions(node)
		if !complete || len(fns) != 1 {
			t.Fatalf("Functions(same) = (%d fns, complete=%t), want (1, complete=true)", len(fns), complete)
		}
		if fns[0].Kind() != syntax.Lambda || fns[0].Span().Line != 1 {
			t.Errorf("resolved body = (%s at line %d), want (lambda at line 1)", fns[0].Kind(), fns[0].Span().Line)
		}
	})

	t.Run("open parameter remains incomplete", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"a.tsx": "function apply(fn: <T,>(x: T) => T) {\n  fn(3) //1\n}\n",
		})
		node := at(t, p, "a.tsx", "//1", "fn")
		if losses := p.fileOf(node).tree.Losses(); len(losses) != 0 {
			t.Fatalf("unexpected parse losses: %d", len(losses))
		}
		fns, complete, _ := p.Functions(node)
		if complete || len(fns) != 0 {
			t.Fatalf("Functions(fn) = (%d fns, complete=%t), want (0, complete=false)", len(fns), complete)
		}
	})
}

func TestHeritageUseSpace(t *testing.T) {
	t.Parallel()
	const source = "export const Cart = class { total(){return 3} };\nexport interface Cart {}\n"
	for _, ext := range []string{".ts", ".tsx"} {
		for _, base := range []string{"Cart", "shop.Cart"} {
			file, origin := "client"+ext, "shop"+ext
			p := project(t, nil, map[string]string{
				origin: source + "class Local extends Cart {}\nnew Local().total() //1\n",
				file: "import { Cart } from './shop'\nimport * as shop from './shop'\n" +
					"class Special extends " + base + " {} //1\nnew Special().total() //2\n" +
					"interface Contract extends " + base + " {} //3\nclass Impl implements " + base + " {} //4\n",
			})
			expect(t, p, origin, []want{{"//1", "new Local().total", origin + ":1 function"}})
			expect(t, p, file, []want{
				{"//1", base, origin + ":1 class"}, {"//2", "new Special().total", origin + ":1 function"},
				{"//3", base, origin + ":2 class"}, {"//4", base, origin + ":2 class"},
			})
		}
	}
}
