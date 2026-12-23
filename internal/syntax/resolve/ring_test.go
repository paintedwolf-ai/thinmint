package resolve

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// ringOfFiles are modules that import all names of each other.
func ringOfFiles(many int) map[string]string {
	files := map[string]string{"t.py": "from m_00 import *\nown_1()  #1\nmissing_1()  #2\n"}
	for i := range many {
		var b strings.Builder
		for j := range many {
			if i != j {
				fmt.Fprintf(&b, "from m_%02d import *\n", j)
			}
		}
		fmt.Fprintf(&b, "def own_%d(): pass\n", i)
		for j := range 20 {
			fmt.Fprintf(&b, "v_%d = own_%d() + missing_%d  #%d\n", j, j, j, j)
		}
		files[fmt.Sprintf("m_%02d.py", i)] = b.String()
	}
	return files
}

// The work for a name has a limit in a ring too. In a small one the name is
// found, and in a large one the answer may be that it takes too much.
func TestWorkInARing(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		many int
		away bool // each module also takes the names of one that is not in the tree
	}{{5, false}, {20, false}, {80, false}, {80, true}} {
		t.Run(fmt.Sprint(c.many, c.away), func(t *testing.T) {
			t.Parallel()
			files := ringOfFiles(c.many)
			for name, text := range files {
				if c.away && name != "t.py" {
					files[name] = "from away_" + name[2:4] + " import *\n" + text
				}
			}
			p := project(t, nil, files)
			line := c.many
			if c.away {
				line++
			}
			for _, w := range []struct{ file, mark, text, is string }{
				{"t.py", "#1", "own_1", fmt.Sprintf("m_01.py:%d function", line)},
				{"t.py", "#2", "missing_1", "unknown"},
				{"m_04.py", "#3", "own_3", fmt.Sprintf("m_03.py:%d function", line)},
				{"m_04.py", "#3", "missing_3", "unknown"},
			} {
				q := p.query()
				id := q.identity(at(t, p, w.file, w.mark, w.text))
				if got := said(id); got != w.is && (c.many < 20 || id.Reason != tooMuch) {
					t.Errorf("%s in %s: got %s (%s), want %s", w.text, w.file, got, id.Reason, w.is)
				}
				if q.most > longest+1 {
					t.Errorf("%s in %s took %d questions", w.text, w.file, q.most)
				}
				t.Logf("%s in %s: %s (%s) after %d questions, %d tries", w.text, w.file, said(id), id.Reason, q.most, q.tries)
			}
		})
	}
}

// A name that a file of a ring sets through the table of its names is unknown in
// all. In a ring with a dynamic module, an unspelled name from another module
// carries an assumption where the dynamic module follows it, and an absent name
// stays unknown; without a dynamic module, an absent name resolves to the
// external wildcard with an assumption. Answers and assumptions must agree
// across forward, reversed, and concurrent queries.
func TestRingWithNamesThatAreNotKnown(t *testing.T) {
	t.Parallel()
	const reads = "price()\ntax()\nsaid()\nlost()\n"
	cases := map[string]struct {
		sources map[string]string
		want    map[string]map[string]string
	}{
		"with globals": {
			sources: map[string]string{
				"a.py": "from b import *\nfrom c import *\n" + reads,
				"b.py": "from away import *\nfrom a import *\ndef price(): pass\n" + reads,
				"c.py": "from a import *\ndef tax(): pass\nglobals()['said'] = tax\n" + reads,
				"t.py": "from c import *\nfrom a import *\n" + reads,
			},
			want: map[string]map[string]string{
				"a.py": {"price": "b.py:3 function", "tax": "c.py:2 function", "said": "unknown", "lost": "unknown"},
				"b.py": {"price": "b.py:3 function", "tax": "c.py:2 function", "said": "unknown", "lost": "unknown"},
				"c.py": {"price": "b.py:3 function assumed", "tax": "c.py:2 function", "said": "unknown", "lost": "unknown"},
				"t.py": {"price": "b.py:3 function assumed", "tax": "c.py:2 function", "said": "unknown", "lost": "unknown"},
			},
		},
		"without globals": {
			sources: map[string]string{
				"a.py": "from b import *\nfrom c import *\n" + reads,
				"b.py": "from away import *\nfrom a import *\ndef price(): pass\n" + reads,
				"c.py": "from a import *\ndef tax(): pass\ndef said(): pass\n" + reads,
				"t.py": "from c import *\nfrom a import *\n" + reads,
			},
			want: map[string]map[string]string{
				"a.py": {"price": "b.py:3 function", "tax": "c.py:2 function", "said": "c.py:3 function", "lost": "external away.lost assumed"},
				"b.py": {"price": "b.py:3 function", "tax": "c.py:2 function", "said": "c.py:3 function", "lost": "external away.lost assumed"},
				"c.py": {"price": "b.py:3 function", "tax": "c.py:2 function", "said": "c.py:3 function", "lost": "external away.lost assumed"},
				"t.py": {"price": "b.py:3 function", "tax": "c.py:2 function", "said": "c.py:3 function", "lost": "external away.lost assumed"},
			},
		},
	}
	order := []string{"a.py", "b.py", "c.py", "t.py"}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			check := func(label string, p *Program, files []string) {
				for _, file := range files {
					tree, _ := p.Tree(file)
					is := tc.want[file]
					asked := 0
					for _, n := range written(tree.Root()) {
						if n.Parent().Kind() != syntax.Call {
							continue
						}
						want, ok := is[n.Name()]
						if !ok {
							continue
						}
						asked++
						if id := p.Identity(n); said(id) != want {
							t.Errorf("%s %s in %s: got %s (%s), want %s", label, n.Name(), file, said(id), id.Reason, want)
						}
					}
					if asked != len(is) {
						t.Errorf("%s %s: %d names asked, want %d", label, file, asked, len(is))
					}
				}
			}

			// Forward order.
			check("forward", project(t, nil, tc.sources), order)

			// Reversed order on a fresh program.
			rev := slices.Clone(order)
			slices.Reverse(rev)
			check("reversed", project(t, nil, tc.sources), rev)

			// Concurrent queries on one shared program.
			shared := project(t, nil, tc.sources)
			var wg sync.WaitGroup
			for i := range 8 {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					if i%2 == 0 {
						check("concurrent-fwd", shared, order)
					} else {
						check("concurrent-rev", shared, rev)
					}
				}(i)
			}
			wg.Wait()
		})
	}
}
