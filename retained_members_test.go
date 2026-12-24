package main

import (
	"strings"
	"testing"
)

// Either argument is mutable. Only a write through the one the object
// retained can make the final check reachable.
func TestCheckAfterWriteThroughConstructorArgument(t *testing.T) {
	for _, tc := range []struct {
		name, prodPath, testPath, prod, test, independent string
	}{
		{"go", "shelf.go", "shelf_test.go", `package stock
type Shelf struct{items []int}
func New(unused, items []int) *Shelf {return &Shelf{items:items}}
func (s *Shelf) mark(){s.items[0]=3}
func count(n int) int {return n+1}
`, `package stock
import "testing"
func TestStock(t *testing.T) {
    data := []int{0}
    shelf := New(data, GIVEN)
    shelf.mark()
    if data[0] == 0 {return}
    if count(1)!=2 {t.Fatal()}
}
`, "[]int{0}"},
		{"python", "stock.py", "test_stock.py", `class Shelf:
    def __init__(self, unused, items):
        self.items = items
    def mark(self):
        self.items[0] = 3
def count(n):
    return n + 1
`, `from stock import Shelf, count

def test_stock():
    data = [0]
    shelf = Shelf(data, items=GIVEN)
    shelf.mark()
    if data[0] == 0: return
    assert count(1) == 2
`, "[0]"},
	} {
		for _, given := range []string{"data", tc.independent} {
			t.Run(tc.name+"/"+given, func(t *testing.T) {
				r := lossScan(t, nil, map[string]string{tc.prodPath: tc.prod, tc.testPath: strings.ReplaceAll(tc.test, "GIVEN", given)})
				if r.Run.Tests != 1 || r.Run.Checks != 1 || r.Run.Unresolved != 0 {
					t.Fatalf("unexpected scan: %+v", r.Run)
				}
				// A separate operation on the shelf can also attract T702.
				flagged := map[string]bool{}
				for _, group := range r.Groups {
					for _, finding := range group.Findings {
						if finding.Span.Path == tc.testPath && finding.Span.Line == 8 {
							flagged[finding.Rule.ID] = true
						}
					}
				}
				for _, rule := range []string{"T409", "T702"} {
					if got := flagged[rule]; got != (given == tc.independent) {
						t.Errorf("got %s=%v, findings %+v", rule, got, r.Groups)
					}
				}
			})
		}
	}
}

// A member read from a production call is also a projection of its result.
// Projecting a collection must preserve writes through either reference.
func TestProjectedCollectionAfterCallerWrite(t *testing.T) {
	const prod = `package stock
type Shelf struct{ items []int }
func New(rows []int) *Shelf { return &Shelf{items:rows} }
func count(n int) int { return n+1 }
`
	const test = `package stock
import "testing"
func TestStock(t *testing.T) {
    data := []int{0}
    shelf := New(data)
    WRITE
    if READ[0] == 0 {return}
    if count(1)!=2 {t.Fatal()}
}
`
	for _, tc := range []struct {
		name, write, read string
		exits             bool
	}{
		{"member", "data[0] = 1", "shelf.items", false},
		{"saved member", "view := shelf.items; data[0] = 1", "view", false},
		{"write through saved member", "view := shelf.items; view[0] = 1", "data", false},
		{"independent", "other := []int{0}; other[0] = 1", "shelf.items", true},
		{"rebound", "view := shelf.items; data = []int{0}; data[0] = 1", "view", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.NewReplacer("WRITE", tc.write, "READ", tc.read).Replace(test)
			r := lossScan(t, nil, map[string]string{"stock.go": prod, "stock_test.go": body})
			if r.Run.Checks != 1 || r.Run.Unresolved != 0 || hasRule(r, "T409") != tc.exits {
				t.Errorf("checks %d, unresolved %d, reports unreachable %v", r.Run.Checks, r.Run.Unresolved, hasRule(r, "T409"))
			}
		})
	}
}

// A compound operator may mutate a retained list. Rebinding the name of
// either the instance or the list does not redirect an existing alias.
func TestCompoundReceiverRetainsList(t *testing.T) {
	const prod = `class Box:
    def __init__(self, rows):
        self.rows = rows
    def __iadd__(self, n):
        self.rows[0] = n
        return self
    def read(self):
        return self.rows[0]

def count(n):
    return n + 1
`
	for _, tc := range []struct {
		name, action string
		exits        bool
	}{
		{"instance", "box += 2", false},
		{"saved instance", "saved = box; box = Box([1]); saved += 2", false},
		{"saved list", "saved = data; data = [1]; box += 2; data = saved", false},
		{"other instance", "other = Box([1]); other += 2", true},
		{"new instance", "saved = box; box = Box([1]); box += 2", true},
		{"new list", "data = [1]; box += 2", true},
		{"plain read", "box.read()", true},
		{"builtin list", "nested = [data]; nested += [[2]]", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			test := `from stock import Box, count

def test_rows():
    data = [1]
    box = Box(data)
    ` + tc.action + `
    if data[0] == 1: return
    assert count(1) == 2
`
			r := lossScan(t, nil, map[string]string{"stock.py": prod, "test_stock.py": test})
			if r.Run.Tests != 1 || r.Run.Checks != 1 || r.Run.Unresolved != 0 {
				t.Fatalf("unexpected scan: %+v", r.Run)
			}
			for _, rule := range []string{"T409", "T702"} {
				if hasRule(r, rule) != tc.exits {
					t.Errorf("%s, early return %v, findings %+v", rule, tc.exits, r.Groups)
				}
			}
		})
	}
}

func TestCheckAfterWriteThroughGlobalMember(t *testing.T) {
	for _, lang := range []struct {
		name, prodPath, testPath, prod, test string
	}{
		{"go", "stock.go", "stock_test.go", "package stock\nfunc count(n int) int {return n+1}\n", `package stock
import "testing"
type Box struct { n int; part *Box }
var shared = &Box{}
var other = &Box{}
func mark() { WRITE }
func relay() { mark() }
func TestStock(t *testing.T) {
    part := &Box{}
    part.n = 1
    shared.part = part
    other.part = &Box{}
    CALL()
    if part.n == 1 {return}
    if count(1) != 2 {t.Fatal()}
}
`},
		{"python", "stock.py", "test_stock.py", "def count(n): return n + 1\n", `from stock import count
class Box: pass
shared = Box()
other = Box()
def mark():
    WRITE
def relay():
    mark()
def test_stock():
    part = Box()
    part.n = 1
    shared.part = part
    other.part = Box()
    CALL()
    if part.n == 1: return
    assert count(1) == 2
`},
	} {
		for _, tc := range []struct {
			name, call, write string
			exits             bool
		}{
			{"nested", "mark", "shared.part.n = 2", false},
			{"write before replacement", "mark", "shared.part.n = 2; shared.part = other", false},
			{"both depths", "mark", "shared.n = 2; shared.part.n = 2", false},
			{"delegated", "relay", "shared.n = 2; shared.part.n = 2", false},
			{"replace member", "mark", "shared.part = other", true},
			{"other field", "mark", "shared.n = 2", true},
			{"other object", "mark", "other.part.n = 2", true},
			{"delegated other", "relay", "other.n = 2; other.part.n = 2", true},
		} {
			t.Run(lang.name+"/"+tc.name, func(t *testing.T) {
				body := strings.NewReplacer("WRITE", tc.write, "CALL", tc.call).Replace(lang.test)
				r := lossScan(t, nil, map[string]string{lang.prodPath: lang.prod, lang.testPath: body})
				if r.Run.Tests != 1 || r.Run.Checks != 1 || r.Run.Unresolved != 0 {
					t.Fatalf("unexpected scan: %+v", r.Run)
				}
				for _, rule := range []string{"T409", "T702"} {
					if got := hasRule(r, rule); got != tc.exits {
						t.Errorf("%s = %v, findings %+v", rule, got, r.Groups)
					}
				}
			})
		}
	}
}
