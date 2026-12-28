package syntax_test

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

func TestReadSettingsTOMLContinuations(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		input        string
		wantOK       bool
		wantKeys     []string
		wantHeadings []string
		wantAsync    string
	}{
		"basic quoted open bracket": {
			input:        "[tool.pytest.ini_options]\nmarkers = [\"slow: [network\"]\nasyncio_mode = \"auto\"\n",
			wantOK:       true,
			wantHeadings: []string{"[tool.pytest.ini_options]"},
			wantKeys:     []string{"markers", "asyncio_mode"},
			wantAsync:    `"auto"`,
		},
		"escaped quote with bracket": {
			input:        "[tool.pytest.ini_options]\nmarkers = [\"say \\\"[hi\\\"\"]\nasyncio_mode = \"auto\"\n",
			wantOK:       true,
			wantHeadings: []string{"[tool.pytest.ini_options]"},
			wantKeys:     []string{"markers", "asyncio_mode"},
			wantAsync:    `"auto"`,
		},
		"literal quoted open bracket": {
			input:        "[tool.pytest.ini_options]\nmarkers = ['slow: [network']\nasyncio_mode = \"auto\"\n",
			wantOK:       true,
			wantHeadings: []string{"[tool.pytest.ini_options]"},
			wantKeys:     []string{"markers", "asyncio_mode"},
			wantAsync:    `"auto"`,
		},
		"multiline array comment bracket": {
			input:        "[tool.pytest.ini_options]\nmarkers = [\n  \"slow\", # [todo\n]\nasyncio_mode = \"auto\"\n",
			wantOK:       true,
			wantHeadings: []string{"[tool.pytest.ini_options]"},
			wantKeys:     []string{"markers", "asyncio_mode"},
			wantAsync:    `"auto"`,
		},
		"trailing comment bracket": {
			input:        "[tool.pytest.ini_options]\nmarkers = [\"slow\"] # [note\nasyncio_mode = \"auto\"\n",
			wantOK:       true,
			wantHeadings: []string{"[tool.pytest.ini_options]"},
			wantKeys:     []string{"markers", "asyncio_mode"},
			wantAsync:    `"auto"`,
		},
		"multiline array quoted close bracket": {
			input:        "[tool.pytest.ini_options]\nmarkers = [\n  \"a]b\",\n  \"c\",\n]\nasyncio_mode = \"auto\"\n",
			wantOK:       true,
			wantHeadings: []string{"[tool.pytest.ini_options]"},
			wantKeys:     []string{"markers", "asyncio_mode"},
			wantAsync:    `"auto"`,
		},
		"nested arrays with quoted brackets": {
			input:        "[tool.pytest.ini_options]\nitems = [\n  [\"a[\", [\"b]\"]],\n  [\"c\"], # ]\n]\nasyncio_mode = \"auto\"\n",
			wantOK:       true,
			wantHeadings: []string{"[tool.pytest.ini_options]"},
			wantKeys:     []string{"items", "asyncio_mode"},
			wantAsync:    `"auto"`,
		},
		"multiline string with bracket inside array": {
			input:        "[tool.pytest.ini_options]\nmarkers = [\n  \"\"\"\n  [\n  \"\"\",\n]\nasyncio_mode = \"auto\"\n",
			wantOK:       true,
			wantHeadings: []string{"[tool.pytest.ini_options]"},
			wantKeys:     []string{"markers", "asyncio_mode"},
			wantAsync:    `"auto"`,
		},
		"later project heading remains visible": {
			input:        "[tool.pytest.ini_options]\nmarkers = [\"slow: [network\"]\n[project]\nname = \"shop\"\n",
			wantOK:       true,
			wantHeadings: []string{"[tool.pytest.ini_options]", "[project]"},
			wantKeys:     []string{"markers", "name"},
		},
		"unclosed array fails closed": {
			input:  "[tool.pytest.ini_options]\nmarkers = [\n  \"slow\"\nasyncio_mode = \"auto\"\n",
			wantOK: false,
		},
		"unclosed multiline string fails closed": {
			input:  "[tool.pytest.ini_options]\nmarkers = \"\"\"\nslow\nasyncio_mode = \"auto\"\n",
			wantOK: false,
		},
		"unclosed single-line quote inside array fails closed": {
			input:  "[tool.pytest.ini_options]\nmarkers = [\"slow\n]\nasyncio_mode = \"auto\"\n",
			wantOK: false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var keys, headings []string
			var gotAsync string
			ok := syntax.ReadSettings([]byte(tc.input), true, func(s syntax.Setting) {
				if s.Heading != "" {
					headings = append(headings, s.Heading)
				}
				if s.Key != "" {
					keys = append(keys, s.Key)
					if s.Key == "asyncio_mode" {
						gotAsync = s.Value
					}
				}
			})
			if ok != tc.wantOK {
				t.Fatalf("ReadSettings ok = %t, want %t (keys=%v headings=%v)", ok, tc.wantOK, keys, headings)
			}
			if !tc.wantOK {
				return
			}
			if !slices.Equal(headings, tc.wantHeadings) {
				t.Errorf("headings = %v, want %v", headings, tc.wantHeadings)
			}
			if !slices.Equal(keys, tc.wantKeys) {
				t.Errorf("keys = %v, want %v", keys, tc.wantKeys)
			}
			if gotAsync != tc.wantAsync {
				t.Errorf("asyncio_mode = %q, want %q", gotAsync, tc.wantAsync)
			}
		})
	}
}

func TestReadSettingsINIIndentationPreserved(t *testing.T) {
	t.Parallel()
	const ini = "[pytest]\naddopts = -q\n  --cov\nasyncio_mode = auto\n"
	got := map[string]string{}
	ok := syntax.ReadSettings([]byte(ini), false, func(s syntax.Setting) {
		if s.Key != "" {
			got[s.Key] = s.Value
		}
	})
	if !ok {
		t.Fatal("ReadSettings INI returned false")
	}
	if got["addopts"] != "-q\n--cov" || got["asyncio_mode"] != "auto" {
		t.Fatalf("INI settings = %v", got)
	}
}
