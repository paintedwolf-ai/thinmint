package resolve

import (
	"fmt"
	"path/filepath"
	"strings"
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

// The work for a name grows with the number of files, and not with that of the
// imports between them. A name that no file has costs no more than one that is found.
func TestWorkInARing(t *testing.T) {
	t.Parallel()
	for _, many := range []int{20, 40, 80} {
		t.Run(fmt.Sprint(many), func(t *testing.T) {
			t.Parallel()
			files := ringOfFiles(many)
			for _, w := range []struct{ file, mark, text, is string }{
				{"t.py", "#1", "own_1", fmt.Sprintf("m_01.py:%d function", many)},
				{"t.py", "#2", "missing_1", "unknown"},
				{"m_05.py", "#7", "own_7", fmt.Sprintf("m_07.py:%d function", many)},
				{"m_05.py", "#7", "missing_7", "unknown"},
				{"m_05.py", "#7", "v_7", fmt.Sprintf("m_05.py:%d name", many+8)},
			} {
				p := project(t, nil, files)
				q := p.query()
				if got := said(q.identity(at(t, p, w.file, w.mark, w.text))); got != w.is {
					t.Errorf("%s in %s: got %s, want %s", w.text, w.file, got, w.is)
				}
				if q.most > 30*many {
					t.Errorf("%s in %s took %d questions", w.text, w.file, q.most)
				}
				t.Logf("%s in %s: %d questions", w.text, w.file, q.most)
			}
			p := project(t, nil, files)
			for i := range many {
				name := fmt.Sprintf("m_%02d.py", i)
				tree, _ := p.Tree(name)
				for _, n := range written(tree.Root()) {
					want := Definite
					if strings.HasPrefix(n.Name(), "missing") {
						want = Unknown
					}
					if id := p.Identity(n); id.Outcome != want {
						t.Fatalf("%s in %s: got %s (%s)", n.Name(), name, said(id), id.Reason)
					}
				}
			}
		})
	}
}

// A question that is asked again counts too, so that the work behind an answer
// has a limit where every file may have a name that is not known.
func TestWorkIsLimited(t *testing.T) {
	t.Parallel()
	files := ringOfFiles(80)
	for name, text := range files {
		if name != "t.py" {
			files[name] = "from away_" + name[2:4] + " import *\n" + text
		}
	}
	p := project(t, nil, files)
	for mark, text := range map[string]string{"#1": "own_1", "#2": "missing_1"} {
		q := p.query()
		id := q.identity(at(t, p, "t.py", mark, text))
		if q.most > longest+1 {
			t.Errorf("%s took %d questions", text, q.most)
		}
		if id.Outcome == External {
			t.Errorf("%s: got %s", text, said(id))
		}
		t.Logf("%s: %s (%s) after %d questions", text, said(id), id.Reason, q.most)
	}
}

// A name that a file of a ring sets through the table of its names is unknown in
// all. One that only a module outside can have comes from there.
func TestRingWithNamesThatAreNotKnown(t *testing.T) {
	t.Parallel()
	const reads = "price()\ntax()\nsaid()\nlost()\n"
	p := project(t, nil, map[string]string{
		"a.py": "from b import *\nfrom c import *\n" + reads,
		"b.py": "from away import *\nfrom a import *\ndef price(): pass\n" + reads,
		"c.py": "from a import *\ndef tax(): pass\nglobals()['said'] = tax\n" + reads,
		"t.py": "from c import *\nfrom a import *\n" + reads,
	})
	for _, file := range []string{"a.py", "b.py", "c.py", "t.py"} {
		tree, _ := p.Tree(file)
		is := map[string]string{"price": "b.py:3 function", "tax": "c.py:2 function", "said": "unknown", "lost": "external away.lost assumed"}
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
				t.Errorf("%s in %s: got %s (%s), want %s", n.Name(), file, said(id), id.Reason, want)
			}
		}
		if asked != len(is) {
			t.Errorf("%s: %d names asked, want %d", file, asked, len(is))
		}
	}
}

// What the files of a ring give for a name is what each gives when it is asked alone.
func TestRingsChangeNoAnswer(t *testing.T) {
	t.Parallel()
	sources := map[string]map[string]string{
		"all import all": ringOfFiles(6),
		"different ways": {
			"a.py":            "from b import *\nfrom c import *\nprice()\ntax()\nrate\nlost\n_own\nhidden\nmaybe()\n",
			"b.py":            "from c import *\n__all__ = [\"tax\", \"rate\", \"maybe\"]\ndef tax(): pass\nhidden = 1\nprice()\nrate\nlost\nmaybe()\n",
			"c.py":            "from a import *\nif on:\n    from d import *\n    def maybe(): pass\nrate = 1\n_own = 2\ntax()\nlast()\nmaybe()\n",
			"d.py":            "from b import *\nfrom e import *\ndef maybe(): pass\ndef price(): pass\ndef tax(): pass\nlast()\nrate\n",
			"e.py":            "from e import *\ndef last(): pass\ndef rate(): pass\n",
			"t.py":            "from a import *\nprice()\ntax()\nrate\nlost\n_own\nhidden\nmaybe()\nlast()\n",
			"kit/one.py":      "from kit import *\ntwo.go()\ndef go(): pass\nmore()\n",
			"kit/two.py":      "from kit.one import *\ndef go(): pass\nmore()\none\n",
			"kit/__init__.py": "from kit.two import *\nfrom .one import go\ndef more(): pass\n",
			"s.py":            "from kit import *\ngo()\nmore()\none.go()\ntwo.go()\n",
		},
		"names in a chain": {
			"a.py": "from b import *\nend()\n",
			"b.py": "from c import *\nend()\n",
			"c.py": "from d import *\nend()\n",
			"d.py": "from a import *\nfrom e import end\nend()\n",
			"e.py": "from b import *\nfrom f import end as end\n",
			"f.py": "def end(): pass\n",
		},
	}
	files, _ := filepath.Glob("testdata/python*.cases")
	for _, file := range files {
		for _, s := range samples(t, file) {
			sources[filepath.Base(file)+" "+s.name] = s.files
		}
	}
	for name, files := range sources {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			trees, support := parsed(t, files)
			each := func(p *Program, all []syntax.Node, out []string) {
				for i, n := range all {
					out[i] = whole(p, n)
				}
			}
			alone := New(trees, support, nil, nil)
			alone.rings = func() map[*file]*ring { return nil }
			want, got := asked(alone, trees, each), asked(New(trees, support, nil, nil), trees, each)
			for i := range want {
				if got[i] != want[i] {
					t.Errorf("got %s\nalone %s", got[i], want[i])
				}
			}
		})
	}
}
