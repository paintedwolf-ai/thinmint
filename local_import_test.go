package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestOverwrittenResultAfterImport(t *testing.T) {
	const plain = "def read():\n    return 2\n"
	const local = "def read():\n    import plugin\n    return 2\n"
	const delegate = "def read():\n    value = load()\n    return 2\n"
	const test = `import sys
from model import read

def test_read():
    value = read()
    value = 3
    assert value == 3
    assert 'plugin' in sys.modules
`
	for _, tc := range []struct {
		name, source string
		want         bool
	}{
		{"at call", local, false},
		{"at definition", "import plugin\n" + plain, true},
		{"imported name", "def read():\n    from plugin import ready\n    return 2\n", false},
		{"through a binding", "def load():\n    import plugin\n    return 1\n" + delegate, false},
		{"before either call", "import plugin\ndef load():\n    return 1\n" + delegate, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"model.py": tc.source, "plugin.py": "ready = True\n", "test_model.py": test}
			r := scanRevisionExact(t, files, files, engine.Options{Diagnostics: true, Severity: "low", Workers: 1})
			if r.Run.Tests != 1 || r.Run.Checks != 2 || r.Run.Unresolved != 0 {
				t.Fatalf("missing checks on the replaced value or import: %+v", r.Run)
			}
			if hasRule(r, "T612") != tc.want {
				t.Errorf("overwritten result: want %t, findings %+v", tc.want, r.Groups)
			}
			for _, g := range r.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "T612" && f.Span.Line != 5 {
						t.Errorf("wrong operation: %+v", f.Span)
					}
				}
			}
		})
	}
}
