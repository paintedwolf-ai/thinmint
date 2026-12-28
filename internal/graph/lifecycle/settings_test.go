package lifecycle

import (
	"fmt"
	"maps"
	"strings"
	"testing"
)

// A setting can have a plugin run every async test, as asyncio_mode does. Only the
// file that the runner takes counts.
func TestAsyncTestsBySetting(t *testing.T) {
	t.Parallel()
	const test = "async def test_a():\n    pass\n"
	const ini = "[tool.pytest.ini_options]\nasyncio_mode = "
	const none, open = "nothing found runs the body of an async test", "whether the configuration has something run async tests is not known"
	for name, c := range map[string]struct {
		files map[string]string
		runs  bool
		gap   string
	}{
		"auto":                                 {map[string]string{"pyproject.toml": ini + "\"auto\"\n"}, true, ""},
		"auto, as INI":                         {map[string]string{"pytest.ini": "[pytest]\naddopts = -q\n  --cov\nasyncio_mode = auto  # all\n"}, true, ""},
		"auto, in the new form":                {map[string]string{"pytest.toml": "[pytest]\nasyncio_mode = 'auto'\n"}, true, ""},
		"auto, for the other":                  {map[string]string{"tox.ini": "[pytest]\nanyio_mode = auto\n"}, true, ""},
		"strict":                               {map[string]string{"pyproject.toml": ini + "\"strict\"\n"}, false, none},
		"another option":                       {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\nasyncio_modes = \"auto\"\n"}, false, none},
		"in another section":                   {map[string]string{"pyproject.toml": "[tool.shop]\nasyncio_mode = \"auto\"\n"}, false, none},
		"in a comment":                         {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\n# asyncio_mode = \"auto\"\n"}, false, none},
		"in a list":                            {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\nmarkers = [\n  \"asyncio_mode = auto\",\n]\n"}, false, none},
		"no constant":                          {map[string]string{"pyproject.toml": ini + "[\"auto\"]\n"}, false, open},
		"a file with errors":                   {map[string]string{"pytest.ini": "[pytest]\nasyncio_mode auto\n"}, false, open},
		"no file":                              {nil, false, none},
		"on the command line":                  {map[string]string{"pytest.ini": "[pytest]\naddopts = -q --asyncio-mode=auto\n"}, true, ""},
		"there in a list":                      {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\naddopts = [\"--asyncio-mode\", \"auto\"]\n"}, true, ""},
		"the command line wins":                {map[string]string{"pytest.ini": "[pytest]\nasyncio_mode = auto\naddopts = --asyncio-mode=strict\n"}, false, none},
		"marker describes auto":                {map[string]string{"pytest.ini": "[pytest]\nasyncio_mode = strict\nmarkers = example: use --asyncio-mode=auto\n"}, false, none},
		"strict beside marker":                 {map[string]string{"pytest.ini": "[pytest]\naddopts = --asyncio-mode=strict\nmarkers = example: use --asyncio-mode=auto\n"}, false, none},
		"unrelated setting":                    {map[string]string{"setup.cfg": "[tool:pytest]\nfilterwarnings = ignore: --asyncio-mode=auto\n"}, false, none},
		"argument in a description":            {map[string]string{"tox.ini": "[pytest]\naddopts = -k 'foo or --asyncio-mode=auto'\n"}, false, none},
		"one list item":                        {map[string]string{"pytest.toml": "[pytest]\naddopts = ['--asyncio-mode auto']\n"}, false, none},
		"list comment":                         {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\naddopts = [\n  '-q', # --asyncio-mode=auto\n]\n"}, false, none},
		"quoted assignment":                    {map[string]string{"pytest.ini": "[pytest]\naddopts = --asyncio-mode='auto'\n"}, true, ""},
		"multiline last wins":                  {map[string]string{"pytest.ini": "[pytest]\naddopts = --asyncio-mode=strict\n  --asyncio-mode auto\n"}, true, ""},
		"list last wins":                       {map[string]string{"pytest.toml": "[pytest]\nasyncio_mode = 'auto'\naddopts = ['--asyncio-mode=auto', '--asyncio-mode', 'strict']\n"}, false, none},
		"more than one token":                  {map[string]string{"pytest.ini": "[pytest]\naddopts = --asyncio-mode=auto.extra\n"}, false, none},
		"separator":                            {map[string]string{"pytest.ini": "[pytest]\naddopts = -- --asyncio-mode=auto\n"}, false, none},
		"missing value":                        {map[string]string{"pytest.ini": "[pytest]\nasyncio_mode = auto\naddopts = --asyncio-mode\n"}, false, open},
		"incomplete quote":                     {map[string]string{"pytest.ini": "[pytest]\naddopts = '--asyncio-mode=auto\n"}, false, open},
		"non-string element":                   {map[string]string{"pytest.toml": "[pytest]\naddopts = ['--asyncio-mode=auto', 3]\n"}, false, open},
		"a file that loses":                    {map[string]string{"pytest.ini": "[pytest]\n", "pyproject.toml": ini + "\"auto\"\n"}, false, none},
		"a file that wins":                     {map[string]string{"pytest.ini": "[pytest]\nasyncio_mode = auto\n", "pyproject.toml": ini + "\"strict\"\n"}, true, ""},
		"a file without section":               {map[string]string{"tox.ini": "[tox]\nenvlist = py\n", "setup.cfg": "[tool:pytest]\nasyncio_mode = auto\n"}, true, ""},
		"quoted bracket in list":               {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\nmarkers = [\"slow: [network\", \"say \\\"[hi\\\"\"]\nasyncio_mode = \"auto\"\n"}, true, ""},
		"comment bracket in list":              {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\nmarkers = [\n  \"slow\", # [todo\n]\nasyncio_mode = \"auto\"\n"}, true, ""},
		"quoted close in list":                 {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\nmarkers = [\n  \"a]b\",\n  \"c\",\n]\nasyncio_mode = \"auto\"\n"}, true, ""},
		"unclosed list is open":                {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\nmarkers = [\n  \"slow\"\nasyncio_mode = \"auto\"\n"}, false, open},
		"valid auto before unclosed list":      {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\nasyncio_mode = \"auto\"\nmarkers = [\n  \"slow\"\n"}, false, open},
		"multiline addopts quoted bracket":     {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\naddopts = [\n  \"-k\", \"a[b\",\n  \"--asyncio-mode\", \"auto\",\n]\n"}, true, ""},
		"quoted dotted section stays distinct": {map[string]string{"pyproject.toml": "[\"tool.pytest.ini_options\"]\nasyncio_mode = \"auto\"\n"}, false, none},
		"escaped NUL in quoted section":        {map[string]string{"pyproject.toml": "[\"tool\\u0000pytest\\u0000ini_options\"]\nasyncio_mode = \"auto\"\n"}, false, none},
		"individually quoted segments match":   {map[string]string{"pyproject.toml": "[\"tool\".\"pytest\".'ini_options']\nasyncio_mode = \"auto\"\n"}, true, ""},
		"quoted key with space stays distinct": {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\n\"asyncio mode\" = \"auto\"\n"}, false, none},
		"unclosed basic scalar after valid":    {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\nasyncio_mode = \"auto\"\nmarkers = \"unclosed\n"}, false, open},
		"unclosed literal scalar after valid":  {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\nasyncio_mode = \"auto\"\nmarkers = 'unclosed\n"}, false, open},
		"legal escape and comment preserved":   {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\nmarkers = \"say \\\"hi\\\"\" # note\nasyncio_mode = \"auto\"\n"}, true, ""},
		"array-of-tables runner section":       {map[string]string{"pyproject.toml": "[[tool.pytest.ini_options]]\nasyncio_mode = \"auto\"\n"}, false, open},
		"ancestor array tool.pytest":           {map[string]string{"pyproject.toml": "[[tool.pytest]]\n[tool.pytest.ini_options]\nasyncio_mode = \"auto\"\n"}, false, open},
		"ancestor array tool":                  {map[string]string{"pyproject.toml": "[[tool]]\n[tool.pytest.ini_options]\nasyncio_mode = \"auto\"\n"}, false, open},
		"quoted dotted array does not taint":   {map[string]string{"pyproject.toml": "[[\"tool.pytest\"]]\n[tool.pytest.ini_options]\nasyncio_mode = \"auto\"\n"}, true, ""},
		"unrelated array keeps ordinary table": {map[string]string{"pyproject.toml": "[[tool.other.items]]\nname = \"x\"\n[tool.pytest.ini_options]\nasyncio_mode = \"auto\"\n"}, true, ""},
		"multiline inline table fails closed":  {map[string]string{"pyproject.toml": "metadata = { note = \"\"\"\n[tool.pytest.ini_options]\nasyncio_mode = \"auto\"\n# \"\"\" }\n"}, false, open},
		"valid auto before bad inline table":   {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\nasyncio_mode = \"auto\"\nmetadata = { note = \"\"\"\n# \"\"\" }\n"}, false, open},
		"closed inline table keeps runner":     {map[string]string{"pyproject.toml": "metadata = { note = \"a } # b\" } # trailing\n[tool.pytest.ini_options]\nasyncio_mode = \"auto\"\n"}, true, ""},
	} {
		files := map[string]string{"test_a.py": test}
		maps.Copy(files, c.files)
		x := read(t, files)[0]
		if x.Runs.Runs != c.runs || strings.Contains(gaps(x), "async") != (c.gap != "") || !strings.Contains(gaps(x), c.gap) {
			t.Errorf("%s: runs is %t, gaps %q", name, x.Runs.Runs, gaps(x))
		}
	}
}

// Each project in a larger one has its own settings, and which of them counts
// depends on where the tests are started.
func TestSettingsOfANestedProject(t *testing.T) {
	t.Parallel()
	const auto, strict = "[pytest]\nasyncio_mode = auto\n", "[pytest]\nasyncio_mode = strict\n"
	for name, c := range map[string]struct {
		files   map[string]string
		runs    bool
		assumed bool
	}{
		"its own":              {map[string]string{"till/pytest.ini": auto}, true, false},
		"its own, both alike":  {map[string]string{"till/pytest.ini": auto, "pytest.ini": auto}, true, false},
		"its own, not alike":   {map[string]string{"till/pytest.ini": auto, "pytest.ini": strict}, true, true},
		"its own is strict":    {map[string]string{"till/pytest.ini": strict, "pytest.ini": auto}, false, false},
		"none of its own":      {map[string]string{"pytest.ini": auto}, true, false},
		"another project's":    {map[string]string{"shop/pytest.ini": auto}, false, false},
		"its own does not say": {map[string]string{"till/pyproject.toml": "[project]\nname = \"till\"\n", "pytest.ini": auto}, true, false},
	} {
		files := map[string]string{"till/tests/test_a.py": "async def test_a():\n    pass\n"}
		maps.Copy(files, c.files)
		if x := read(t, files)[0]; x.Runs.Runs != c.runs || (len(x.Assumed) > 0) != c.assumed {
			t.Errorf("%s: runs is %t, assumed %v, gaps %q", name, x.Runs.Runs, x.Assumed, gaps(x))
		}
	}
}

// The setting gives nothing to a test that is not async or that another runner
// takes, and an explicit mark needs no setting.
func TestWhatASettingLeavesAlone(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		mode, source string
		runs         bool
		result       Result
	}{
		"not async":            {"auto", "def test_a():\n    pass\n", true, ""},
		"async":                {"auto", "async def test_a():\n    pass\n", true, ResultSettles},
		"a mark, and strict":   {"strict", "import pytest\n\n@pytest.mark.asyncio\nasync def test_a():\n    pass\n", true, ResultSettles},
		"a class of unittest":  {"auto", "import unittest\n\nclass A(unittest.TestCase):\n    async def test_a(self):\n        pass\n", false, ResultIgnored},
		"a mark that is read":  {"strict", "import pytest\n\ndef pytest_runtest_setup(item):\n    return item.get_closest_marker('asyncio')\n\n@pytest.mark.asyncio\nasync def test_a():\n    pass\n", false, ResultSettles},
		"another mark is read": {"strict", "import pytest\n\ndef pytest_runtest_setup(item):\n    return item.get_closest_marker('slow')\n\n@pytest.mark.asyncio\nasync def test_a():\n    pass\n", true, ResultSettles},
	} {
		x := read(t, map[string]string{"test_a.py": c.source, "pytest.ini": "[pytest]\nasyncio_mode = " + c.mode + "\n"})[0]
		if x.Runs.Runs != c.runs || x.Result != c.result {
			t.Errorf("%s: runs is %t, result %q, gaps %q", name, x.Runs.Runs, x.Result, gaps(x))
		}
	}
}

func TestTOMLQuotedSectionMarkSelectionInteraction(t *testing.T) {
	t.Parallel()
	const marked = "import pytest\n\n@pytest.mark.slow\ndef test_a():\n    pass\n"
	for name, tc := range map[string]struct {
		toml string
		want string
	}{
		"plain legitimate section addopts active":    {"[tool.pytest.ini_options]\naddopts = [\"-mslow\"]\n", "test_a unknown"},
		"quoted dotted section addopts ignored":      {"[\"tool.pytest.ini_options\"]\naddopts = [\"-mslow\"]\n", "test_a runs"},
		"escaped NUL section addopts ignored":        {"[\"tool\\u0000pytest\\u0000ini_options\"]\naddopts = [\"-mslow\"]\n", "test_a runs"},
		"nested subsection addopts ignored":          {"[tool.pytest.ini_options.nested]\naddopts = [\"-mslow\"]\n", "test_a runs"},
		"individually quoted section addopts active": {"[\"tool\".\"pytest\".'ini_options']\naddopts = [\"-mslow\"]\n", "test_a unknown"},
		"quoted dotted key inside section ignored":   {"[tool.pytest.ini_options]\n\"add.opts\" = [\"-mslow\"]\n", "test_a runs"},
		"unclosed basic scalar makes marks unknown":  {"[tool.pytest.ini_options]\naddopts = [\"-mnet\"]\nnote = \"unclosed\n", "test_a unknown"},
		"array-of-tables runner makes marks unknown": {"[[tool.pytest.ini_options]]\naddopts = [\"-mnet\"]\n", "test_a unknown"},
		"ancestor array makes marks unknown":         {"[[tool.pytest]]\n[tool.pytest.ini_options]\naddopts = [\"-mnet\"]\n", "test_a unknown"},
		"quoted dotted array keeps marks active":     {"[[\"tool.pytest\"]]\n[tool.pytest.ini_options]\naddopts = [\"-mnet\"]\n", "test_a runs"},
		"unrelated array keeps plain addopts active": {"[[tool.other.items]]\nname = \"x\"\n[tool.pytest.ini_options]\naddopts = [\"-mnet\"]\n", "test_a runs"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := under(read(t, map[string]string{"test_a.py": marked, "pyproject.toml": tc.toml}))
			if got != tc.want {
				t.Errorf("%s: got %q, want %q", name, got, tc.want)
			}
		})
	}
}

func TestToxCommandMarkSelectionAndMetadataScope(t *testing.T) {
	t.Parallel()
	const marked = "import pytest\n\n@pytest.mark.slow\ndef test_a():\n    pass\n"
	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"attached -mslow in commands": {
			files: map[string]string{"tox.ini": "[testenv]\ncommands =\n    python -m pytest -mslow\n"},
			want:  "test_a unknown",
		},
		"separated -m slow in commands": {
			files: map[string]string{"tox.ini": "[testenv]\ncommands =\n    python -m pytest -m slow\n"},
			want:  "test_a unknown",
		},
		"equal -m=slow in commands": {
			files: map[string]string{"tox.ini": "[testenv]\ncommands =\n    python -m pytest -m=slow\n"},
			want:  "test_a unknown",
		},
		"attached -mnet selects other mark": {
			files: map[string]string{"tox.ini": "[testenv]\ncommands =\n    python -m pytest -mnet\n"},
			want:  "test_a runs",
		},
		"per-line terminator blocks trailing attached flag": {
			files: map[string]string{"tox.ini": "[testenv]\ncommands =\n    python -m pytest -- -mslow\n"},
			want:  "test_a runs",
		},
		"per-line terminator on earlier line does not mask next command": {
			files: map[string]string{"tox.ini": "[testenv]\ncommands =\n    echo setup --\n    python -m pytest -mslow\n"},
			want:  "test_a unknown",
		},
		"python module named like mark stays clear": {
			files: map[string]string{"tox.ini": "[testenv]\ncommands =\n    python -m slow\n"},
			want:  "test_a runs",
		},
		"uncertain command quoting stays conservative": {
			files: map[string]string{"tox.ini": "[testenv]\ncommands =\n    python -m pytest -m \"unclosed\n"},
			want:  "test_a unknown",
		},
		"named testenv commands_pre selects attached mark": {
			files: map[string]string{"tox.ini": "[testenv:py312]\ncommands_pre =\n    python -m pytest -mslow\n"},
			want:  "test_a unknown",
		},
		"unsupported section commands ignored": {
			files: map[string]string{"tox.ini": "[other]\ncommands =\n    python -m pytest -mslow\n"},
			want:  "test_a runs",
		},
		"description metadata alone does not select": {
			files: map[string]string{"tox.ini": "[testenv]\ndescription = use -m slow to run slow tests\ncommands =\n    python -m pytest\n"},
			want:  "test_a runs",
		},
		"markers metadata alone does not select": {
			files: map[string]string{"tox.ini": "[pytest]\nmarkers =\n    slow: use -m slow to run slow tests\n"},
			want:  "test_a runs",
		},
		"identical selector text in addopts selects": {
			files: map[string]string{"tox.ini": "[pytest]\naddopts = -m slow\n"},
			want:  "test_a unknown",
		},
		"combined metadata and other-mark command stays clear": {
			files: map[string]string{"tox.ini": "[testenv]\ndescription = use -m slow\ncommands =\n    python -m pytest -mnet\n[pytest]\nmarkers =\n    slow: use -m slow\n"},
			want:  "test_a runs",
		},
		"combined metadata and matching command selects": {
			files: map[string]string{"tox.ini": "[testenv]\ndescription = use -m net\ncommands =\n    python -m pytest -mslow\n"},
			want:  "test_a unknown",
		},
		"pytest -k python -m slow keeps mark selector": {
			files: map[string]string{"tox.ini": "[testenv]\ncommands =\n    pytest -k python -m slow\n"},
			want:  "test_a unknown",
		},
		"python -m pytest -k python -m slow keeps mark selector": {
			files: map[string]string{"tox.ini": "[testenv]\ncommands =\n    python -m pytest -k python -m slow\n"},
			want:  "test_a unknown",
		},
		"pytest -k python -m slow with unclosed quote stays uncertain": {
			files: map[string]string{"tox.ini": "[testenv]\ncommands =\n    pytest -k python -m slow \"unclosed\n"},
			want:  "test_a unknown",
		},
		"nested pytest.metadata addopts in tox.ini ignored": {
			files: map[string]string{"tox.ini": "[pytest.metadata]\naddopts = -m slow\n"},
			want:  "test_a runs",
		},
		"misplaced testenv commands in pytest.ini ignored": {
			files: map[string]string{"pytest.ini": "[testenv]\ncommands =\n    python -m pytest -mslow\n"},
			want:  "test_a runs",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{"test_a.py": marked}
			maps.Copy(files, tc.files)
			if got := under(read(t, files)); got != tc.want {
				t.Errorf("%s: got %q, want %q", name, got, tc.want)
			}
		})
	}
}

func TestTOMLArrayOfTablesPythonFilesUnknown(t *testing.T) {
	t.Parallel()
	const plain = "def test_a():\n    pass\n"
	for name, tc := range map[string]struct {
		toml string
		want string
	}{
		"ordinary table excludes default": {
			toml: "[tool.pytest.ini_options]\npython_files = [\"other_*.py\"]\n",
			want: "",
		},
		"unrelated array preserves ordinary exclusion": {
			toml: "[[tool.other.items]]\nname = \"x\"\n[tool.pytest.ini_options]\npython_files = [\"other_*.py\"]\n",
			want: "",
		},
		"array-of-tables runner leaves default uncertain": {
			toml: "[[tool.pytest.ini_options]]\npython_files = [\"other_*.py\"]\n",
			want: "test_a unknown",
		},
		"ancestor array tool.pytest leaves default uncertain": {
			toml: "[[tool.pytest]]\n[tool.pytest.ini_options]\npython_files = [\"other_*.py\"]\n",
			want: "test_a unknown",
		},
		"ancestor array tool leaves default uncertain": {
			toml: "[[tool]]\n[tool.pytest.ini_options]\npython_files = [\"other_*.py\"]\n",
			want: "test_a unknown",
		},
		"quoted dotted array preserves ordinary exclusion": {
			toml: "[[\"tool.pytest\"]]\n[tool.pytest.ini_options]\npython_files = [\"other_*.py\"]\n",
			want: "",
		},
		"inline ini_options under tool.pytest leaves default uncertain": {
			toml: "[tool.pytest]\nini_options = { python_files = [\"other_*.py\"] }\n",
			want: "test_a unknown",
		},
		"inline pytest under tool leaves default uncertain": {
			toml: "[tool]\npytest = { ini_options = { python_files = [\"other_*.py\"] } }\n",
			want: "test_a unknown",
		},
		"dotted inline tool.pytest.ini_options leaves default uncertain": {
			toml: "tool.pytest.ini_options = { python_files = [\"other_*.py\"] }\n",
			want: "test_a unknown",
		},
		"root inline tool with pytest leaves default uncertain": {
			toml: "tool = { pytest = { ini_options = { python_files = [\"other_*.py\"] } } }\n",
			want: "test_a unknown",
		},
		"root inline tool with unrelated key keeps default active": {
			toml: "tool = { other = { python_files = [\"other_*.py\"] } }\n",
			want: "test_a runs",
		},
		"unrelated inline table under tool.other keeps default active": {
			toml: "[tool.other]\nmeta = { python_files = [\"other_*.py\"] }\n",
			want: "test_a runs",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := under(read(t, map[string]string{"test_a.py": plain, "pyproject.toml": tc.toml}))
			if got != tc.want {
				t.Errorf("%s: got %q, want %q", name, got, tc.want)
			}
		})
	}
}

func TestTOMLManyUnrelatedArraysAndDuplicates(t *testing.T) {
	t.Parallel()
	const plain = "def test_a():\n    pass\n"
	var unrelated strings.Builder
	for i := range 250 {
		fmt.Fprintf(&unrelated, "[[tool.other.item_%d]]\nname = \"x\"\n[[tool.other.dup]]\nname = \"d%d\"\n[tool.other.table_%d]\nk = \"v\"\n", i, i, i)
	}
	for name, tc := range map[string]struct {
		suffix string
		want   string
	}{
		"ordinary runner after many unrelated arrays and duplicates": {
			suffix: "[tool.pytest.ini_options]\npython_files = [\"other_*.py\"]\n",
			want:   "",
		},
		"ancestor array after many unrelated arrays taints runner": {
			suffix: "[[tool.pytest]]\n[tool.pytest.ini_options]\npython_files = [\"other_*.py\"]\n",
			want:   "test_a unknown",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := under(read(t, map[string]string{
				"test_a.py":      plain,
				"pyproject.toml": unrelated.String() + tc.suffix,
			}))
			if got != tc.want {
				t.Errorf("%s: got %q, want %q", name, got, tc.want)
			}
		})
	}
}
