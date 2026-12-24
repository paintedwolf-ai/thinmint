package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestRevisionReceiverAndInputs(t *testing.T) {
	files := func(n, call, check string) map[string]string {
		return map[string]string{
			"lib.go": `package p
type Quote struct { units int }
func quote(n int) Quote {return Quote{n}}
func (q Quote) total() int {return q.units}
func (q Quote) one() int { return 1 }
func add(n int) int{return n}
`,
			"lib.py": `class Quote:
    def __init__(self,n): self.units=n
    def total(self): return self.units
    def one(self): return 1

def add(n): return n
`,
			"lib_test.go": fmt.Sprintf(`package p
import "testing"
func TestQuote(t *testing.T){
 q:=quote(%s)
 r:=quote(3)
 _ = r
 _ = q
 x:=%s
 if !(%s){t.Fatal()}
}
`, n, call, check),
			"test_lib.py": fmt.Sprintf(`from lib import Quote as quote,add
def test_quote():
    q=quote(%s)
    r=quote(3)
    x=%s
    assert %s
`, n, call, check),
		}
	}
	deep := func(n string) string { return strings.Repeat("add(", 18) + n + strings.Repeat(")", 18) }
	for _, tc := range []struct {
		name, num, from, to, before, after, rule string
		want                                     []string
	}{
		{"same receiver", "2", "q.total()", "q.total()", "x==2", "x>0", "T501", []string{"TestQuote"}},
		{"different receiver", "3", "q.total()", "q.total()", "x==2", "x>0", "T501", nil},
		{"different nested argument", "2", deep("2"), deep("3"), "x==2", "x>0", "T501", nil},
		{"same nested argument", "2", deep("2"), deep("2"), "x==2", "x>0", "T501", []string{"TestQuote", "test_quote"}},
		{"same object", "2", "q.one()", "q.one()", "x==1", "x==q.one()", "T651", []string{"TestQuote", "test_quote"}},
		{"distinct objects", "2", "q.one()", "q.one()", "x==1", "x==r.one()", "T651", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := scanRevisions(t, files("2", tc.from, tc.before), files(tc.num, tc.to, tc.after), tc.rule)
			expected := map[string]bool{}
			for _, name := range tc.want {
				expected[name] = true
			}
			for _, g := range r.Groups {
				for _, f := range g.Findings {
					if !expected[g.Test] || f.Rule.ID != tc.rule {
						t.Errorf("unexpected %s in %s: %s", f.Rule.ID, g.Test, f.Evidence)
					}
					delete(expected, g.Test)
				}
			}
			if len(expected) > 0 {
				t.Errorf("missing %s on %v", tc.rule, expected)
			}
		})
	}
}
