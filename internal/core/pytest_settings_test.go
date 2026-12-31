package core

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

const weakPyTest = "def test_weak():\n    assert len([1]) >= 0\n"

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPytestSettingsFormsThroughRun(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		cfgFile  string
		matchCfg string
		missCfg  string
		testFile string
	}{
		{
			name:     "pyproject_string_comment",
			cfgFile:  "pyproject.toml",
			matchCfg: "[tool.pytest.ini_options]\npython_files = \"check_*.py\"  # ours\n",
			missCfg:  "[tool.pytest.ini_options]\npython_files = \"other_*.py\"  # ours\n",
			testFile: "check_a.py",
		},
		{
			name:     "pyproject_list_comment_with_bracket",
			cfgFile:  "pyproject.toml",
			matchCfg: "[tool.pytest.ini_options] # header\npython_files = [\n  \"check_*.py\", # item ]\n] # end ]\n",
			missCfg:  "[tool.pytest.ini_options] # header\npython_files = [\n  \"other_*.py\", # item ]\n] # end ]\n",
			testFile: "check_a.py",
		},
		{
			name:     "pyproject_dotted_ini_options",
			cfgFile:  "pyproject.toml",
			matchCfg: "[tool.pytest]\nini_options.python_files = \"check_*.py\"\n",
			missCfg:  "[tool.pytest]\nini_options.python_files = \"other_*.py\"\n",
			testFile: "check_a.py",
		},
		{
			name:     "pyproject_inline_table_ini_options",
			cfgFile:  "pyproject.toml",
			matchCfg: "[tool.pytest]\nini_options = { python_files = \"check_*.py\" }\n",
			missCfg:  "[tool.pytest]\nini_options = { python_files = \"other_*.py\" }\n",
			testFile: "check_a.py",
		},
		{
			name:     "pyproject_tool_pytest_list",
			cfgFile:  "pyproject.toml",
			matchCfg: "[tool.pytest]\npython_files = [\"check_*.py\"]\n",
			missCfg:  "[tool.pytest]\npython_files = [\"other_*.py\"]\n",
			testFile: "check_a.py",
		},
		{
			name:     "pyproject_both_tables_ini_options_wins",
			cfgFile:  "pyproject.toml",
			matchCfg: "[tool.pytest]\npython_files = [\"other_*.py\"]\n[tool.pytest.ini_options]\npython_files = \"check_*.py\"\n",
			missCfg:  "[tool.pytest]\npython_files = [\"check_*.py\"]\n[tool.pytest.ini_options]\npython_files = \"other_*.py\"\n",
			testFile: "check_a.py",
		},
		{
			name:     "pyproject_minversion_beside_filled_ini_options",
			cfgFile:  "pyproject.toml",
			matchCfg: "[tool.pytest]\nminversion = \"9.0\"\n[tool.pytest.ini_options]\npython_files = \"check_*.py\"\n",
			missCfg:  "[tool.pytest]\nminversion = \"9.0\"\n[tool.pytest.ini_options]\npython_files = \"other_*.py\"\n",
			testFile: "check_a.py",
		},
		{
			name:     "pytest_toml_list",
			cfgFile:  "pytest.toml",
			matchCfg: "[pytest]\npython_files = [\"check_*.py\"]\n",
			missCfg:  "[pytest]\npython_files = [\"other_*.py\"]\n",
			testFile: "check_a.py",
		},
		{
			name:     "dot_pytest_toml_list",
			cfgFile:  ".pytest.toml",
			matchCfg: "[pytest]\npython_files = [\"check_*.py\"]\n",
			missCfg:  "[pytest]\npython_files = [\"other_*.py\"]\n",
			testFile: "check_a.py",
		},
		{
			name:     "pytest_ini_colon_and_header_comment",
			cfgFile:  "pytest.ini",
			matchCfg: "[pytest] # header\npython_files: check_*.py\n",
			missCfg:  "[pytest] # header\npython_files: other_*.py\n",
			testFile: "check_a.py",
		},
		{
			name:     "dot_pytest_ini_continuation",
			cfgFile:  ".pytest.ini",
			matchCfg: "[pytest]\npython_files =\n    other_*.py\n    check_*.py\n",
			missCfg:  "[pytest]\npython_files =\n    other_*.py\n    nope_*.py\n",
			testFile: "check_a.py",
		},
		{
			name:     "tox_ini_beats_nothing",
			cfgFile:  "tox.ini",
			matchCfg: "[pytest] # comment\npython_files = check_*.py\n",
			missCfg:  "[pytest] # comment\npython_files = other_*.py\n",
			testFile: "check_a.py",
		},
		{
			name:     "setup_cfg_colon",
			cfgFile:  "setup.cfg",
			matchCfg: "[tool:pytest]\npython_files: check_*.py\n",
			missCfg:  "[tool:pytest]\npython_files: other_*.py\n",
			testFile: "check_a.py",
		},
		{
			name:     "fnmatch_negated_class",
			cfgFile:  "pyproject.toml",
			matchCfg: "[tool.pytest.ini_options]\npython_files = [\"[!x]est_*.py\"]\n",
			missCfg:  "[tool.pytest.ini_options]\npython_files = [\"[!t]est_*.py\"]\n",
			testFile: "test_a.py",
		},
		{
			name:     "fnmatch_class_with_folder",
			cfgFile:  "pyproject.toml",
			matchCfg: "[tool.pytest.ini_options]\npython_files = [\"tests/[tT]est_*.py\"]\n",
			missCfg:  "[tool.pytest.ini_options]\npython_files = [\"tests/[xX]est_*.py\"]\n",
			testFile: "tests/test_a.py",
		},
		{
			name:     "fnmatch_range",
			cfgFile:  "pytest.ini",
			matchCfg: "[pytest]\npython_files = [a-c]heck_*.py\n",
			missCfg:  "[pytest]\npython_files = [x-z]heck_*.py\n",
			testFile: "check_a.py",
		},
		{
			name:     "fnmatch_leading_closing_bracket",
			cfgFile:  "pytest.ini",
			matchCfg: "[pytest]\npython_files = []x]check.py\n",
			missCfg:  "[pytest]\npython_files = []x]other.py\n",
			testFile: "]check.py",
		},
		{
			name:     "fnmatch_negated_leading_closing_bracket",
			cfgFile:  "pytest.ini",
			matchCfg: "[pytest]\npython_files = [!]x]check.py\n",
			missCfg:  "[pytest]\npython_files = [!]z]check.py\n",
			testFile: "zcheck.py",
		},
		{
			name:     "fnmatch_unclosed_bracket_literal",
			cfgFile:  "pytest.ini",
			matchCfg: "[pytest]\npython_files = [check.py\n",
			missCfg:  "[pytest]\npython_files = [other.py\n",
			testFile: "[check.py",
		},
		{
			name:     "fnmatch_double_star_and_question",
			cfgFile:  "pytest.ini",
			matchCfg: "[pytest]\npython_files = **/check_?.py\n",
			missCfg:  "[pytest]\npython_files = **/other_?.py\n",
			testFile: "pkg/check_a.py",
		},
		{
			name:     "fnmatch_double_star_root_file",
			cfgFile:  "pytest.ini",
			matchCfg: "[pytest]\npython_files = **/check_*.py\n",
			missCfg:  "[pytest]\npython_files = **/other_*.py\n",
			testFile: "check_top.py",
		},
		{
			name:     "fnmatch_question_unicode_rune",
			cfgFile:  "pytest.ini",
			matchCfg: "[pytest]\npython_files = test_?.py\n",
			missCfg:  "[pytest]\npython_files = other_?.py\n",
			testFile: "test_é.py",
		},
		{
			name:     "shlex_backslash_outside_quotes",
			cfgFile:  "pytest.ini",
			matchCfg: "[pytest]\npython_files = a\\b.py\n",
			missCfg:  "[pytest]\npython_files = a\\c.py\n",
			testFile: "ab.py",
		},
		{
			name:     "ini_indented_addopts_keeps_defaults",
			cfgFile:  "pytest.ini",
			matchCfg: "[pytest]\naddopts = -q\n    python_files = spec_*.py\n",
			missCfg:  "[pytest]\npython_files = spec_*.py\n",
			testFile: "test_a.py",
		},
		{
			name:     "ini_indented_header_under_filterwarnings",
			cfgFile:  "pytest.ini",
			matchCfg: "[pytest]\nfilterwarnings =\n    [custom]\npython_files = check_*.py\n",
			missCfg:  "[pytest]\nfilterwarnings =\n    [custom]\npython_files = other_*.py\n",
			testFile: "check_a.py",
		},
		{
			name:     "ini_indented_colon_under_markers_keeps_defaults",
			cfgFile:  "pytest.ini",
			matchCfg: "[pytest]\nmarkers =\n    python_files: spec_*.py\n",
			missCfg:  "[pytest]\npython_files: spec_*.py\n",
			testFile: "test_a.py",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			matchDir := t.TempDir()
			writeFile(t, matchDir, tc.cfgFile, tc.matchCfg)
			writeFile(t, matchDir, tc.testFile, weakPyTest)
			res, err := Run(Options{Root: matchDir, Gate: true})
			if err != nil {
				t.Fatalf("match Run: %v", err)
			}
			t405 := 0
			for _, f := range res.Report.Findings {
				if f.RuleID == "T405" {
					t405++
				}
			}
			if res.ExitCode != 1 || res.Report.FilesScanned != 1 || t405 != 1 {
				t.Fatalf("match: exit=%d scanned=%d findings=%+v unread=%+v, want exit=1 scanned=1 T405=1",
					res.ExitCode, res.Report.FilesScanned, res.Report.Findings, res.Report.Unread)
			}

			missDir := t.TempDir()
			writeFile(t, missDir, tc.cfgFile, tc.missCfg)
			writeFile(t, missDir, tc.testFile, weakPyTest)
			mres, err := Run(Options{Root: missDir, Gate: true})
			if err != nil {
				t.Fatalf("miss Run: %v", err)
			}
			want := Unread{Path: ".", Reason: "not judged: no test files found", NotJudged: true}
			if mres.ExitCode != 2 || mres.Report.FilesScanned != 0 || !slices.Equal(mres.Report.Unread, []Unread{want}) {
				t.Fatalf("miss: exit=%d scanned=%d unread=%+v, want exit=2 scanned=0 and only the empty root notice",
					mres.ExitCode, mres.Report.FilesScanned, mres.Report.Unread)
			}
		})
	}
}

func TestPytestSettingsPrecedencePairs(t *testing.T) {
	t.Parallel()
	ordered := []struct {
		name string
		win  string
		lose string
	}{
		{"pytest.toml", "[pytest]\npython_files = [\"win_*.py\"]\n", "[pytest]\npython_files = [\"lose_*.py\"]\n"},
		{".pytest.toml", "[pytest]\npython_files = [\"win_*.py\"]\n", "[pytest]\npython_files = [\"lose_*.py\"]\n"},
		{"pytest.ini", "[pytest]\npython_files = win_*.py\n", "[pytest]\npython_files = lose_*.py\n"},
		{".pytest.ini", "[pytest]\npython_files = win_*.py\n", "[pytest]\npython_files = lose_*.py\n"},
		{"pyproject.toml", "[tool.pytest.ini_options]\npython_files = [\"win_*.py\"]\n", "[tool.pytest.ini_options]\npython_files = [\"lose_*.py\"]\n"},
		{"tox.ini", "[pytest]\npython_files = win_*.py\n", "[pytest]\npython_files = lose_*.py\n"},
		{"setup.cfg", "[tool:pytest]\npython_files = win_*.py\n", "[tool:pytest]\npython_files = lose_*.py\n"},
	}

	for i := 0; i+1 < len(ordered); i++ {
		hi, lo := ordered[i], ordered[i+1]
		t.Run(hi.name+"_over_"+lo.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeFile(t, dir, hi.name, hi.win)
			writeFile(t, dir, lo.name, lo.lose)
			writeFile(t, dir, "win_a.py", weakPyTest)
			writeFile(t, dir, "lose_a.py", weakPyTest)
			res, err := Run(Options{Root: dir, Gate: true})
			if err != nil {
				t.Fatal(err)
			}
			if res.ExitCode != 1 || res.Report.FilesScanned != 1 || res.Report.Findings[0].Path != "win_a.py" {
				t.Fatalf("%s over %s: exit=%d scanned=%d findings=%+v, want only win_a.py",
					hi.name, lo.name, res.ExitCode, res.Report.FilesScanned, res.Report.Findings)
			}
		})
	}

	t.Run("first_without_python_files_uses_defaults", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeFile(t, dir, "pytest.ini", "[pytest]\n")
		writeFile(t, dir, "pyproject.toml", "[tool.pytest.ini_options]\npython_files = [\"custom_*.py\"]\n")
		writeFile(t, dir, "test_default.py", weakPyTest)
		writeFile(t, dir, "custom_ignored.py", weakPyTest)
		res, err := Run(Options{Root: dir, Gate: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.ExitCode != 1 || res.Report.FilesScanned != 1 || res.Report.Findings[0].Path != "test_default.py" {
			t.Fatalf("empty pytest.ini: exit=%d scanned=%d findings=%+v, want only test_default.py",
				res.ExitCode, res.Report.FilesScanned, res.Report.Findings)
		}
	})

	t.Run("empty_tool_pytest_falls_through_to_tox_ini", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeFile(t, dir, "pyproject.toml", "[tool.pytest]\n")
		writeFile(t, dir, "tox.ini", "[pytest]\npython_files = win_*.py\n")
		writeFile(t, dir, "win_a.py", weakPyTest)
		writeFile(t, dir, "test_ignored.py", weakPyTest)
		res, err := Run(Options{Root: dir, Gate: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.ExitCode != 1 || res.Report.FilesScanned != 1 || res.Report.Findings[0].Path != "win_a.py" {
			t.Fatalf("empty [tool.pytest]: exit=%d scanned=%d findings=%+v, want only win_a.py",
				res.ExitCode, res.Report.FilesScanned, res.Report.Findings)
		}
	})

	t.Run("both_pyproject_tables_ini_options_wins", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeFile(t, dir, "pyproject.toml", "[tool.pytest.individual_coverage]\nenabled = true\n[tool.pytest.ini_options]\npython_files = [\"win_*.py\"]\n")
		writeFile(t, dir, "win_a.py", weakPyTest)
		writeFile(t, dir, "test_ignored.py", weakPyTest)
		res, err := Run(Options{Root: dir, Gate: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.ExitCode != 1 || res.Report.FilesScanned != 1 || res.Report.Findings[0].Path != "win_a.py" || len(res.Report.Unread) != 0 {
			t.Fatalf("both tables: exit=%d scanned=%d findings=%+v unread=%+v, want only win_a.py and no unread",
				res.ExitCode, res.Report.FilesScanned, res.Report.Findings, res.Report.Unread)
		}
	})

	t.Run("empty_ini_options_with_tool_pytest_content", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeFile(t, dir, "pyproject.toml", "[tool.pytest]\npython_files = [\"win_*.py\"]\n[tool.pytest.ini_options]\n")
		writeFile(t, dir, "win_a.py", weakPyTest)
		writeFile(t, dir, "test_ignored.py", weakPyTest)
		res, err := Run(Options{Root: dir, Gate: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.ExitCode != 1 || res.Report.FilesScanned != 1 || res.Report.Findings[0].Path != "win_a.py" || len(res.Report.Unread) != 0 {
			t.Fatalf("empty ini_options with [tool.pytest]: exit=%d scanned=%d findings=%+v unread=%+v, want only win_a.py and no unread",
				res.ExitCode, res.Report.FilesScanned, res.Report.Findings, res.Report.Unread)
		}
	})

	t.Run("empty_ini_options_alone_uses_defaults", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeFile(t, dir, "pyproject.toml", "[tool.pytest.ini_options]\n")
		writeFile(t, dir, "tox.ini", "[pytest]\npython_files = custom_*.py\n")
		writeFile(t, dir, "test_default.py", weakPyTest)
		writeFile(t, dir, "custom_ignored.py", weakPyTest)
		res, err := Run(Options{Root: dir, Gate: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.ExitCode != 1 || res.Report.FilesScanned != 1 || res.Report.Findings[0].Path != "test_default.py" {
			t.Fatalf("empty ini_options alone: exit=%d scanned=%d findings=%+v, want only test_default.py",
				res.ExitCode, res.Report.FilesScanned, res.Report.Findings)
		}
	})

	t.Run("python_files_in_both_tables_ini_options_wins", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeFile(t, dir, "pyproject.toml", "[tool.pytest]\npython_files = [\"lose_*.py\"]\n[tool.pytest.ini_options]\npython_files = \"win_*.py\"\n")
		writeFile(t, dir, "win_a.py", weakPyTest)
		writeFile(t, dir, "lose_a.py", weakPyTest)
		res, err := Run(Options{Root: dir, Gate: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.ExitCode != 1 || res.Report.FilesScanned != 1 || res.Report.Findings[0].Path != "win_a.py" || len(res.Report.Unread) != 0 {
			t.Fatalf("both python_files: exit=%d scanned=%d findings=%+v unread=%+v, want only win_a.py and no unread",
				res.ExitCode, res.Report.FilesScanned, res.Report.Findings, res.Report.Unread)
		}
	})

	t.Run("minversion_in_tool_pytest_beside_filled_ini_options", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeFile(t, dir, "pyproject.toml", "[tool.pytest]\nminversion = \"9.0\"\n[tool.pytest.ini_options]\npython_files = \"win_*.py\"\n")
		writeFile(t, dir, "win_a.py", weakPyTest)
		writeFile(t, dir, "test_ignored.py", weakPyTest)
		res, err := Run(Options{Root: dir, Gate: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.ExitCode != 1 || res.Report.FilesScanned != 1 || res.Report.Findings[0].Path != "win_a.py" || len(res.Report.Unread) != 0 {
			t.Fatalf("minversion beside ini_options: exit=%d scanned=%d findings=%+v unread=%+v, want only win_a.py and no unread",
				res.ExitCode, res.Report.FilesScanned, res.Report.Findings, res.Report.Unread)
		}
	})

	t.Run("trimmed_section_name_does_not_match", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeFile(t, dir, "tox.ini", "[ pytest ]\npython_files = custom_*.py\n")
		writeFile(t, dir, "test_default.py", weakPyTest)
		writeFile(t, dir, "custom_ignored.py", weakPyTest)
		res, err := Run(Options{Root: dir, Gate: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.ExitCode != 1 || res.Report.FilesScanned != 1 || res.Report.Findings[0].Path != "test_default.py" {
			t.Fatalf("[ pytest ]: exit=%d scanned=%d findings=%+v, want only test_default.py",
				res.ExitCode, res.Report.FilesScanned, res.Report.Findings)
		}
	})
}

func TestPytestSettingsEmptyPythonFilesSelectsNothing(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		cfgFile string
		cfg     string
	}{
		{
			name:    "ini_empty_value",
			cfgFile: "pytest.ini",
			cfg:     "[pytest]\npython_files =\n",
		},
		{
			name:    "pytest_toml_empty_list",
			cfgFile: "pytest.toml",
			cfg:     "[pytest]\npython_files = []\n",
		},
		{
			name:    "dot_pytest_toml_empty_list",
			cfgFile: ".pytest.toml",
			cfg:     "[pytest]\npython_files = []\n",
		},
		{
			name:    "pyproject_tool_pytest_empty_list",
			cfgFile: "pyproject.toml",
			cfg:     "[tool.pytest]\npython_files = []\n",
		},
		{
			name:    "pyproject_ini_options_empty_list",
			cfgFile: "pyproject.toml",
			cfg:     "[tool.pytest.ini_options]\npython_files = []\n",
		},
		{
			name:    "pyproject_ini_options_empty_string",
			cfgFile: "pyproject.toml",
			cfg:     "[tool.pytest.ini_options]\npython_files = \"\"\n",
		},
		{
			name:    "pyproject_ini_options_whitespace_string",
			cfgFile: "pyproject.toml",
			cfg:     "[tool.pytest.ini_options]\npython_files = \"   \\t  \"\n",
		},
	}

	want := Unread{Path: ".", Reason: "not judged: no test files found", NotJudged: true}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeFile(t, dir, tc.cfgFile, tc.cfg)
			writeFile(t, dir, "test_a.py", weakPyTest)
			res, err := Run(Options{Root: dir, Gate: true})
			if err != nil {
				t.Fatalf("empty Run: %v", err)
			}
			if res.ExitCode != 2 || res.Report.FilesScanned != 0 || !slices.Equal(res.Report.Unread, []Unread{want}) {
				t.Fatalf("empty %s: exit=%d scanned=%d unread=%+v, want exit=2 scanned=0 and only the empty root notice",
					tc.cfgFile, res.ExitCode, res.Report.FilesScanned, res.Report.Unread)
			}
		})
	}

	// Control: absent python_files still uses pytest defaults.
	t.Run("control_absent_uses_defaults", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeFile(t, dir, "pytest.ini", "[pytest]\n")
		writeFile(t, dir, "test_a.py", weakPyTest)
		res, err := Run(Options{Root: dir, Gate: true})
		if err != nil {
			t.Fatalf("absent Run: %v", err)
		}
		if res.ExitCode != 1 || res.Report.FilesScanned != 1 || res.Report.Findings[0].Path != "test_a.py" {
			t.Fatalf("absent python_files: exit=%d scanned=%d findings=%+v, want exit=1 scanned=1 test_a.py",
				res.ExitCode, res.Report.FilesScanned, res.Report.Findings)
		}
	})
}

func TestPytestSettingsINILineEndings(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		cfg  string
	}{
		{
			name: "lf",
			cfg:  "[pytest]\npython_files = check_*.py\n",
		},
		{
			name: "crlf",
			cfg:  "[pytest]\r\npython_files = check_*.py\r\n",
		},
		{
			name: "bare_cr",
			cfg:  "[pytest]\rpython_files = check_*.py\r",
		},
		{
			name: "utf8_bom",
			cfg:  "\xef\xbb\xbf[pytest]\npython_files = check_*.py\n",
		},
		{
			name: "form_feed_blank_line",
			cfg:  "[pytest]\n \t\x0c \npython_files = check_*.py\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeFile(t, dir, "pytest.ini", tc.cfg)
			writeFile(t, dir, "check_a.py", weakPyTest)
			writeFile(t, dir, "test_ignored.py", weakPyTest)
			res, err := Run(Options{Root: dir, Gate: true})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if res.ExitCode != 1 || res.Report.FilesScanned != 1 || res.Report.Findings[0].Path != "check_a.py" || len(res.Report.Unread) != 0 {
				t.Fatalf("%s: exit=%d scanned=%d findings=%+v unread=%+v, want only check_a.py and no unread",
					tc.name, res.ExitCode, res.Report.FilesScanned, res.Report.Findings, res.Report.Unread)
			}
		})
	}
}

func TestPytestSettingsNotJudgedErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		setup    func(t *testing.T, dir string)
		wantFile string
		wantSub  string
	}{
		{
			name: "broken_toml",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "pyproject.toml", "[tool.pytest.ini_options]\npython_files = [\n")
			},
			wantFile: "pyproject.toml",
			wantSub:  "invalid TOML",
		},
		{
			name: "wrong_type_int",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "pyproject.toml", "[tool.pytest.ini_options]\npython_files = 123\n")
			},
			wantFile: "pyproject.toml",
			wantSub:  "string or list",
		},
		{
			name: "wrong_type_string_in_tool_pytest",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "pyproject.toml", "[tool.pytest]\npython_files = \"test_*.py\"\n")
			},
			wantFile: "pyproject.toml",
			wantSub:  "list of strings",
		},
		{
			name: "unreadable_nonregular_config",
			setup: func(t *testing.T, dir string) {
				if err := os.Mkdir(filepath.Join(dir, "pytest.ini"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			wantFile: "pytest.ini",
			wantSub:  "cannot read pytest settings",
		},
		{
			name: "ini_line_without_separator",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "setup.cfg", "[other]\nbad line without sep\n[tool:pytest]\npython_files = check_*.py\n")
			},
			wantFile: "setup.cfg",
			wantSub:  "expected '=' or ':'",
		},
		{
			name: "ini_indented_before_key",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "pytest.ini", "[pytest]\n    python_files = check_*.py\n")
			},
			wantFile: "pytest.ini",
			wantSub:  "unexpected value continuation",
		},
		{
			name: "ini_duplicate_section",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "pytest.ini", "[pytest]\n[pytest]\n")
			},
			wantFile: "pytest.ini",
			wantSub:  "duplicate section",
		},
		{
			name: "ini_duplicate_key",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "pytest.ini", "[pytest]\npython_files = check_*.py\npython_files = other_*.py\n")
			},
			wantFile: "pytest.ini",
			wantSub:  "duplicate key",
		},
		{
			name: "non_utf8_ini",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "pytest.ini", "[pytest]\npython_files = \xff.py\n")
			},
			wantFile: "pytest.ini",
			wantSub:  "invalid UTF-8",
		},
		{
			name: "ini_sep_vt",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "pytest.ini", "[pytest]\naddopts = -q\x0bpython_files = check_*.py\n")
			},
			wantFile: "pytest.ini",
			wantSub:  "U+000B",
		},
		{
			name: "ini_sep_ff",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "pytest.ini", "[pytest]\naddopts = -q\x0cpython_files = check_*.py\n")
			},
			wantFile: "pytest.ini",
			wantSub:  "U+000C",
		},
		{
			name: "ini_sep_fs",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "pytest.ini", "[pytest]\naddopts = -q\x1cpython_files = check_*.py\n")
			},
			wantFile: "pytest.ini",
			wantSub:  "U+001C",
		},
		{
			name: "ini_sep_gs",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "pytest.ini", "[pytest]\naddopts = -q\x1dpython_files = check_*.py\n")
			},
			wantFile: "pytest.ini",
			wantSub:  "U+001D",
		},
		{
			name: "ini_sep_rs",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "pytest.ini", "[pytest]\naddopts = -q\x1epython_files = check_*.py\n")
			},
			wantFile: "pytest.ini",
			wantSub:  "U+001E",
		},
		{
			name: "ini_sep_nel",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "pytest.ini", "[pytest]\naddopts = -q\u0085python_files = check_*.py\n")
			},
			wantFile: "pytest.ini",
			wantSub:  "U+0085",
		},
		{
			name: "ini_sep_ls",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "pytest.ini", "[pytest]\naddopts = -q\u2028python_files = check_*.py\n")
			},
			wantFile: "pytest.ini",
			wantSub:  "U+2028",
		},
		{
			name: "ini_sep_ps",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "pytest.ini", "[pytest]\naddopts = -q\u2029python_files = check_*.py\n")
			},
			wantFile: "pytest.ini",
			wantSub:  "U+2029",
		},
		{
			name: "absolute_pattern_ini",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "pytest.ini", "[pytest]\npython_files = /abs/check_*.py\n")
			},
			wantFile: "pytest.ini",
			wantSub:  "absolute python_files pattern",
		},
		{
			name: "absolute_pattern_toml",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "pyproject.toml", "[tool.pytest.ini_options]\npython_files = [\"/abs/check_*.py\"]\n")
			},
			wantFile: "pyproject.toml",
			wantSub:  "absolute python_files pattern",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/full_and_changed", func(t *testing.T) {
			t.Parallel()
			// Full scan with a Python file -> exit 2 and named notice.
			dir := t.TempDir()
			tc.setup(t, dir)
			writeFile(t, dir, "test_a.py", weakPyTest)
			res, err := Run(Options{Root: dir, Gate: true})
			if err != nil {
				t.Fatalf("full Run: %v", err)
			}
			if res.ExitCode != 2 {
				t.Fatalf("full: exit=%d, want 2 (unread=%+v)", res.ExitCode, res.Report.Unread)
			}
			matched := false
			for _, u := range res.Report.Unread {
				if u.NotJudged && u.Path == tc.wantFile && strings.Contains(u.Reason, tc.wantSub) {
					matched = true
				}
			}
			if !matched {
				t.Fatalf("full: missing not-judged notice for %s containing %q: %+v", tc.wantFile, tc.wantSub, res.Report.Unread)
			}

			// --changed with only a Go file changed -> exit 0, no pytest notice.
			repo := t.TempDir()
			testgit.Run(t, repo, "init", "-q")
			testgit.Run(t, repo, "config", "user.name", "Test")
			testgit.Run(t, repo, "config", "user.email", "test@example.com")
			writeFile(t, repo, "main.go", "package p\n")
			testgit.Run(t, repo, "add", ".")
			testgit.Run(t, repo, "commit", "-q", "-m", "init")
			base := strings.TrimSpace(testgit.Run(t, repo, "rev-parse", "HEAD"))
			tc.setup(t, repo)
			writeFile(t, repo, "main.go", "package p\nvar x = 1\n")

			goRes, err := Run(Options{Root: repo, Changed: base, Gate: true})
			if err != nil {
				t.Fatalf("changed go Run: %v", err)
			}
			if goRes.ExitCode != 0 || len(goRes.Report.Unread) != 0 {
				t.Fatalf("changed go: exit=%d unread=%+v, want exit=0 and no unread", goRes.ExitCode, goRes.Report.Unread)
			}

			// --changed with a Python file changed -> exit 2.
			writeFile(t, repo, "helper.py", "x = 1\n")
			pyRes, err := Run(Options{Root: repo, Changed: base, Gate: true})
			if err != nil {
				t.Fatalf("changed py Run: %v", err)
			}
			if pyRes.ExitCode != 2 {
				t.Fatalf("changed py: exit=%d, want 2 (unread=%+v)", pyRes.ExitCode, pyRes.Report.Unread)
			}
			pyMatched := false
			for _, u := range pyRes.Report.Unread {
				if u.NotJudged && u.Path == tc.wantFile && strings.Contains(u.Reason, tc.wantSub) {
					pyMatched = true
				}
			}
			if !pyMatched {
				t.Fatalf("changed py: missing not-judged notice for %s containing %q: %+v", tc.wantFile, tc.wantSub, pyRes.Report.Unread)
			}
		})
	}
}

func TestPytestSettingsNamedTargetIgnored(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFile(t, dir, "pyproject.toml", "[tool.pytest.ini_options]\npython_files = [\n")
	writeFile(t, dir, "check_a.py", weakPyTest)
	res, err := Run(Options{Root: dir, Paths: []string{"check_a.py"}, Gate: true})
	if err != nil {
		t.Fatalf("named target Run: %v", err)
	}
	if res.ExitCode != 1 || res.Report.FilesScanned != 1 || len(res.Report.Unread) != 0 {
		t.Fatalf("named target: exit=%d scanned=%d unread=%+v, want exit=1 scanned=1 unread=[]",
			res.ExitCode, res.Report.FilesScanned, res.Report.Unread)
	}
}
