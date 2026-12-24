package lower

import "testing"

func TestFunctionImportEffects(t *testing.T) {
	const test = `from model import read

def test_read():
    try:
        value = read()
    except ImportError:
        assert False
    else:
        assert value == 2
`
	const read = "def read():\n    return 2\n"
	for _, tc := range []struct {
		name, source string
		mayImport    bool
	}{
		{"on call", "def read():\n    import plugin\n    return 2\n", true},
		{"through helper", "def load():\n    import plugin\n    return 2\ndef read():\n    return load()\n", true},
		{"module scope", "import plugin\n" + read, false},
		{"unused helper", "def load():\n    import plugin\n" + read, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := lowerFiles(t, map[string]string{"model.py": tc.source, "plugin.py": "ready = True\n", "test_model.py": test}, "test_model.py")
			op := operationNamed(t, g, "read")
			if op.Pure == tc.mayImport || op.Total == tc.mayImport || op.Summary == nil || op.Summary.Complete == tc.mayImport {
				t.Errorf("pure=%t total=%t summary=%+v", op.Pure, op.Total, op.Summary)
			}
			caught := false
			for _, p := range g.Paths {
				for _, exit := range p.Exits {
					if exit.Span == op.Span && exit.Caught && exit.Kind == byThrow {
						caught = true
					}
				}
			}
			if caught != tc.mayImport || len(op.FailureTypes)+len(op.FailureExits) != 0 {
				t.Errorf("possible import failure caught=%t, types=%v, exits=%v", caught, op.FailureTypes, op.FailureExits)
			}
		})
	}
}
