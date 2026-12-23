package resolve

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// headers stands for tables that bind the macros of a header and the names of a
// namespace.
type headers struct{ rows }

func (h headers) Supplies(_, module, member string) (found, macro bool) {
	found = slices.Contains(h.rows[module], member)
	return found, found && !strings.HasPrefix(module, "::")
}

var checked = headers{rows{
	"kit/check.h": {"TEST", "CHECK_EQ"},
	"kit/mock.h":  {"TEST", "EXPECT"},
	"::kit":       {"Eq", "Run"},
	"::kit::deep": {"Any"},
}}

func included(t *testing.T, names Names, files map[string]string) *Program {
	t.Helper()
	var trees []*syntax.Tree
	for _, name := range slices.Sorted(maps.Keys(files)) {
		tree, err := syntax.Parse(name, surfaceOf(name), []byte(files[name]))
		if err != nil {
			t.Fatal(err)
		}
		trees = append(trees, tree)
	}
	return New(trees, nil, names, nil)
}

func TestMacrosOfAHeaderOutsideTheTree(t *testing.T) {
	t.Parallel()
	p := included(t, checked, map[string]string{
		"a.cc": `#include <kit/check.h>
void a() { CHECK_EQ(1, 2); } //1
void b() { EXPECT(1, 2); } //2
TEST(Shop, Price) { } //3
#undef CHECK_EQ
void c() { CHECK_EQ(1, 2); } //4
#define CHECK_EQ(a, b) (a == b)
void d() { CHECK_EQ(1, 2); } //5
`,
		"before.cc": `void a() { CHECK_EQ(1, 2); } //1
#include <kit/check.h>
void b() { CHECK_EQ(1, 2); } //2
`,
		"helper.h": `#include <kit/check.h>
`,
		"through.cc": `#include "helper.h"
void a() { CHECK_EQ(1, 2); } //1
`,
		"both.cc": `#include <kit/mock.h>
#include <kit/check.h>
TEST(Shop, Price) { EXPECT(1); } //1
`,
		"maybe.cc": `#ifdef KIT
#include <kit/check.h>
#endif
void a() { CHECK_EQ(1, 2); } //1
`,
		"bare.h": `inline void a() { CHECK_EQ(1, 2); } //1
`,
		"user.cc": `#include <kit/check.h>
#include "bare.h"
`,
		"wrapped.h": `#include <kit/check.h>
#define SAME CHECK_EQ
#define SAME_AS(a, b) CHECK_EQ(a, b) //1
`,
		"wrapped.cc": `#include "wrapped.h"
void a() { SAME(1, 2); } //1
void b() { SAME_AS(1, 2); } //2
`,
	})
	expect(t, p, "a.cc", []want{
		{"//1", "CHECK_EQ", "external kit/check.h::CHECK_EQ"},
		{"//2", "EXPECT", "unknown"},
		{"//3", "TEST", "external kit/check.h::TEST"},
		{"//4", "CHECK_EQ", "unknown"},
		{"//5", "CHECK_EQ", "a.cc:7 function"},
	})
	expect(t, p, "before.cc", []want{{"//1", "CHECK_EQ", "unknown"}, {"//2", "CHECK_EQ", "external kit/check.h::CHECK_EQ"}})
	expect(t, p, "through.cc", []want{{"//1", "CHECK_EQ", "external kit/check.h::CHECK_EQ"}})
	expect(t, p, "both.cc", []want{{"//1", "TEST", "external kit/check.h::TEST"}, {"//1", "EXPECT", "external kit/mock.h::EXPECT"}})
	expect(t, p, "maybe.cc", []want{{"//1", "CHECK_EQ", "external kit/check.h::CHECK_EQ assumed"}})
	expect(t, p, "bare.h", []want{{"//1", "CHECK_EQ", "external kit/check.h::CHECK_EQ"}})
	expect(t, p, "wrapped.h", []want{{"//1", "CHECK_EQ", "external kit/check.h::CHECK_EQ"}})
	expect(t, p, "wrapped.cc", []want{{"//1", "SAME", "external kit/check.h::CHECK_EQ"}, {"//2", "SAME_AS", "wrapped.h:3 function"}})
}

func TestNamesOfANamespaceOutsideTheTree(t *testing.T) {
	t.Parallel()
	p := included(t, checked, map[string]string{
		"a.cc": `#include <kit/check.h>
void a() { kit::Eq(1); } //1
void b() { ::kit::Eq(1); } //2
void c() { using kit::Eq; Eq(1); } //3
void d() { using namespace kit; Eq(1); } //4
void e() { Eq(1); } //5
namespace short_name = kit::deep;
void f() { short_name::Any(1); } //6
void g() { using namespace kit; Other(1); } //7
namespace shop { using namespace ::kit; void h() { Eq(1); } } //8
struct Shop : kit::Run {}; //9
`,
		"own.cc": `#include <kit/check.h>
int Eq(int);
void a() { Eq(1); } //1
void b() { kit::Eq(1); } //2
`,
		"none.cc": `void a() { kit::Eq(1); } //1
`,
	})
	expect(t, p, "a.cc", []want{
		{"//1", "kit::Eq", "external ::kit::Eq"},
		{"//2", "::kit::Eq", "external ::kit::Eq"},
		{"//3", "Eq", "external ::kit::Eq"},
		{"//4", "Eq", "external ::kit::Eq"},
		{"//5", "Eq", "unknown"},
		{"//6", "short_name::Any", "external ::kit::deep::Any"},
		{"//7", "Other", "unknown"},
		{"//8", "Eq", "external ::kit::Eq"},
		{"//9", "kit::Run", "external ::kit::Run"},
	})
	expect(t, p, "own.cc", []want{{"//1", "Eq", "own.cc:2 function"}, {"//2", "kit::Eq", "external ::kit::Eq"}})
	expect(t, p, "none.cc", []want{{"//1", "kit::Eq", "unknown"}})
}

// A project can hold a copy of the framework it uses. A macro of its own with
// the same name is still its own.
func TestCopyOfAFramework(t *testing.T) {
	t.Parallel()
	kit := `#pragma once
#include "kit/inner/more.h"
#define TEST(suite, name) void suite##_##name()
namespace kit { int Eq(int); }
`
	p := included(t, checked, map[string]string{
		"vendor/kit/check.h":      kit,
		"vendor/kit/inner/more.h": "#define CHECK_EQ(a, b) ((a) == (b))\n#include \"own.h\"\n",
		"test/own.h":              "#define EXPECT(a) (a)\n",
		"test/a.cc": `#include "kit/check.h"
#include "own.h"
TEST(Shop, Price) { } //1
void a() { CHECK_EQ(1, 2); } //2
void b() { EXPECT(1); } //3
void c() { kit::Eq(1); } //4
`,
		"test/b.cc": `#include "mine.h"
TEST(Shop, Price) { } //1
`,
		"test/mine.h": "#define TEST(suite, name) int suite##name()\n",
	})
	for _, c := range []struct{ file, mark, text, module, name string }{
		{"test/a.cc", "//1", "TEST", "kit/check.h", "TEST"},
		{"test/a.cc", "//2", "CHECK_EQ", "kit/check.h", "CHECK_EQ"},
		{"test/a.cc", "//3", "EXPECT", "", ""},
		{"test/a.cc", "//4", "kit::Eq", "::kit", "Eq"},
		{"test/b.cc", "//1", "TEST", "", ""},
	} {
		id := p.Identity(at(t, p, c.file, c.mark, c.text))
		if id.Outcome != Definite {
			t.Errorf("%s %s: %s (%s)", c.file, c.text, said(id), id.Reason)
			continue
		}
		if c.module == "" {
			if id.FullName() != "" && id.Module != "" || len(id.Placed) > 0 {
				t.Errorf("%s %s: it is taken for %s", c.file, c.text, id.FullName())
			}
			continue
		}
		if names, ok := id.In(c.module); !ok || strings.Join(names, " ") != c.name || len(id.Placed) != 1 {
			t.Errorf("%s %s: got %q in %s, placed by %v", c.file, c.text, names, c.module, id.Placed)
		}
	}
}

func TestSpelling(t *testing.T) {
	t.Parallel()
	const uses = `TEST(Shop, LOAD) { } //1
TEST(Shop, Plain) { } //2
TEST(Shop, TWICE) { } //3
TEST(Shop, CALL) { } //4
TEST(Shop, NUMBER) { } //5
`
	for name, c := range map[string]struct{ define, want string }{
		"one definition": {"#define LOAD get\n", "get"},
		"a chain":        {"#define FIRST get\n#define LOAD FIRST\n", "get"},
		"its own name":   {"#define LOAD LOAD\n", "LOAD"},
		"no macro":       {"", "LOAD"},
		"arms":           {"#ifdef FAST\n#define LOAD get\n#else\n#define LOAD put\n#endif\n", ""},
		"one arm":        {"#ifdef FAST\n#define LOAD get\n#endif\n", ""},
		"if not given":   {"#ifndef LOAD\n#define LOAD get\n#endif\n", ""},
		"several words":  {"#define LOAD get + put\n", ""},
		"parameters":     {"#define LOAD(x) x\n", "LOAD"},
		"ended":          {"#define LOAD get\n#undef LOAD\n", "LOAD"},
	} {
		p := included(t, checked, map[string]string{"a.cc": c.define + uses})
		if got, ok := p.Spelling(at(t, p, "a.cc", "//1", "LOAD")); got != c.want || ok != (c.want != "") {
			t.Errorf("%s: got %q %v, want %q", name, got, ok, c.want)
		}
		if got, ok := p.Spelling(at(t, p, "a.cc", "//2", "Plain")); got != "Plain" || !ok {
			t.Errorf("%s: a name that is no macro gives %q %v", name, got, ok)
		}
	}
}

func TestFunctionThatAHeaderMayOverload(t *testing.T) {
	t.Parallel()
	p := included(t, checked, map[string]string{
		"shop.h": "inline int price(int n) { return n; }\nnamespace shop { inline int tax(int n) { return n; } }\n",
		"a.cc": `#include <vendor/all.h>
#include "shop.h"
int own(int n) { return n; }
int a() { return price(1); } //1
int b() { return shop::tax(1); } //2
int c() { return own(1); } //3
`,
		"b.cc": `#include "shop.h"
int a() { return price(1); } //1
`,
	})
	expect(t, p, "a.cc", []want{{"//1", "price", "shop.h:1 function assumed"}, {"//2", "shop::tax", "shop.h:2 function"}, {"//3", "own", "a.cc:3 function"}})
	expect(t, p, "b.cc", []want{{"//1", "price", "shop.h:1 function"}})
}

// The block of a macro can be the body of a method. A name in it that means
// nothing else is a member of the class that the macro takes.
func TestBlockThatAMacroPutsInAClass(t *testing.T) {
	t.Parallel()
	p := included(t, checked, map[string]string{
		"a.cc": `#include <kit/check.h>
struct ShopTest { int shop() { return 1; } int price() { return 1; } };
int price() { return 2; }
TEST(ShopTest, Runs) { shop(); } //1
TEST(ShopTest, Costs) { price(); } //2
TEST(Other, Costs) { price(); } //3
TEST(Other, Runs) { shop(); } //4
`,
	})
	expect(t, p, "a.cc", []want{
		{"//1", "shop", "a.cc:2 function assumed"},
		{"//2", "price", "unknown"},
		{"//3", "price", "a.cc:3 function"},
		{"//4", "shop", "unknown"},
	})
}

// Some macros leave text that is no C++ by itself. Names around it stay unknown.
func TestNamesWhereAMacroStands(t *testing.T) {
	t.Parallel()
	p := included(t, checked, map[string]string{
		"shop.h": `#include <kit/check.h>
#define SHOP_BEGIN namespace shop {
#define SHOP_END }
#define KEPT
SHOP_BEGIN
int price();
SHOP_END
`,
		"a.cc": `#include "shop.h"
int a() { return shop::price(); } //1
int b(int const& lhs KEPT) { return 1; } //2
int c() { return other::price(); } //3
`,
	})
	expect(t, p, "a.cc", []want{{"//1", "shop::price", "unknown"}, {"//2", "KEPT", "unknown"}, {"//3", "other::price", "external ::other::price"}})
}
