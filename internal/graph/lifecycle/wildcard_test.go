package lifecycle

import (
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

type providerQueries struct {
	program
	calls atomic.Int64
}

func (p *providerQueries) Named(of resolve.Identity, name string) resolve.Identity {
	if of.Decl.Kind() == syntax.Module && (name == "price" || name == "rate") {
		p.calls.Add(1)
	}
	return p.program.Named(of, name)
}

// Each module imports the same two fixtures. Discovering the files concurrently
// must not resolve the same names again for every importing chain.
func TestWildcardProviderWalks(t *testing.T) {
	const levels = 16
	const body = "import pytest\n@pytest.fixture\ndef price(): return %d\n@pytest.fixture\ndef rate(): return 3\n"
	set := frameworks.Builtin()
	files := map[string]string{"source.py": fmt.Sprintf(body, 2)}
	from := "source"
	for i := range levels {
		name := fmt.Sprintf("relay%d", i)
		files[name+".py"] = "from " + from + " import *\n"
		from = name
	}
	files["test_cart.py"] = "from " + from + " import *\ndef test_cost(price, rate): assert price*rate>0\n"
	_, trees := scanOf(t, set, files)
	_, edit := scanOf(t, set, map[string]string{"source.py": fmt.Sprintf(body, 4)})
	for _, changed := range []bool{false, true} {
		snapshot := slices.Clone(trees)
		var source *syntax.Tree
		for i, tr := range snapshot {
			if tr.Path() == "source.py" {
				if changed {
					snapshot[i] = edit[0]
				}
				source = snapshot[i]
			}
		}
		p := &providerQueries{program: resolve.New(snapshot, nil, set, nil)}
		scan := newScan(p, set, nil)
		var group sync.WaitGroup
		for _, tr := range snapshot {
			group.Go(func() {
				tests, open, err := scan.Discover(tr)
				if err != nil || len(open) != 0 {
					t.Errorf("%s: %v, %d unclassified", tr.Path(), err, len(open))
					return
				}
				if tr.Path() != "test_cart.py" {
					return
				}
				if len(tests) != 1 || len(tests[0].Inputs) != 2 {
					t.Errorf("expected one test with two inputs, got %q", summary(tests))
					return
				}
				for _, in := range tests[0].Inputs {
					if !in.Provider.Valid() || in.Provider.Tree() != source || in.Provider.Name() != in.Name {
						t.Errorf("wrong declaration of %s after edit=%t", in.Name, changed)
					}
				}
			})
		}
		group.Wait()
		if got := p.calls.Load(); got != 2*(levels+1) {
			t.Errorf("got %d provider lookups, want one per name and importing module", got)
		}
	}
}
