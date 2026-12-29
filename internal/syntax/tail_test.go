package syntax_test

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func TestBlockTailTerminators(t *testing.T) {
	for _, tc := range []struct {
		body    string
		discard bool
	}{
		{"[7; 2]", false},
		{"[7; 2];", true},
		{"{ 7 }", false},
		{"{ 7 };", true},
		{"let x = 7;", true},
	} {
		t.Run(tc.body, func(t *testing.T) {
			tree, err := syntax.Parse("src/lib.rs", syntaxtest.Surface(t, "rs"), []byte("fn f() { "+tc.body+" /* end */ }"))
			if err != nil {
				t.Fatal(err)
			}
			block := tree.Root().One(syntax.PartItems).One(syntax.PartBody)
			if block.Kind() != syntax.Block || block.Has(syntax.DiscardsTail) != tc.discard {
				t.Errorf("got %s, discarded %t", block.Kind(), block.Has(syntax.DiscardsTail))
			}
		})
	}
}

func TestReadSettingsTOMLInlineTablesAndINIControl(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		toml         bool
		src          string
		wantOK       bool
		wantHeadings int
	}{
		"closed single-line inline table preserves following heading": {
			toml:         true,
			src:          "metadata = { note = \"a } # b\", nested = { x = 1 }, list = [1, 2] } # trailing\n[project]\nname = \"shop\"\n",
			wantOK:       true,
			wantHeadings: 1,
		},
		"nested multiline string inside inline table rejected": {
			toml:   true,
			src:    "metadata = { note = \"\"\"\n[project]\n[tool.pytest.ini_options]\nasyncio_mode = \"auto\"\n# \"\"\" }\n",
			wantOK: false,
		},
		"valid heading before multiline inline table rejected": {
			toml:   true,
			src:    "[project]\nname = \"shop\"\nmetadata = { note = \"\"\"\n# \"\"\" }\n",
			wantOK: false,
		},
		"unclosed inline table rejected": {
			toml:   true,
			src:    "metadata = { note = \"ok\"\n[project]\n",
			wantOK: false,
		},
		"unclosed quoted string inside inline table rejected": {
			toml:   true,
			src:    "metadata = { note = \"ok }\n[project]\n",
			wantOK: false,
		},
		"INI value starting with brace stays accepted": {
			toml:         false,
			src:          "[pytest]\naddopts = {not-toml\nasyncio_mode = auto\n",
			wantOK:       true,
			wantHeadings: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			headings := 0
			ok := syntax.ReadSettings([]byte(tc.src), tc.toml, func(s syntax.Setting) {
				if s.Heading != "" {
					headings++
				}
			})
			if ok != tc.wantOK {
				t.Fatalf("ReadSettings ok = %t, want %t", ok, tc.wantOK)
			}
			if tc.wantOK && headings != tc.wantHeadings {
				t.Errorf("headings = %d, want %d", headings, tc.wantHeadings)
			}
		})
	}
}
