package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

type fixtureRepo struct {
	t   *testing.T
	dir string
}

// newFixtureRepo creates an inert repository in a private directory and makes
// it the working directory. Git runs with no user configuration or hooks.
func newFixtureRepo(t *testing.T) *fixtureRepo {
	t.Helper()
	dir := t.TempDir()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(wd); err != nil {
			t.Error(err)
		}
	})
	t.Setenv("GIT_DIR", filepath.Join(dir, ".git"))
	t.Setenv("GIT_WORK_TREE", dir)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(dir, ".git", "index"))
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	r := &fixtureRepo{t, dir}
	r.git("init", "--quiet")
	return r
}

func (r *fixtureRepo) git(args ...string) string {
	r.t.Helper()
	return r.gitInput("", args...)
}

func (r *fixtureRepo) gitInput(input string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid"}, args...)...)
	cmd.Stdin = strings.NewReader(input)
	data, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v: %s", args, err, data)
	}
	return strings.TrimSpace(string(data))
}

func (r *fixtureRepo) write(files map[string]string) {
	r.t.Helper()
	for name, content := range files {
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0600); err != nil {
			r.t.Fatal(err)
		}
	}
}

func (r *fixtureRepo) commit(files map[string]string) string {
	r.t.Helper()
	r.write(files)
	r.git("add", "--all")
	r.git("commit", "--quiet", "--allow-empty", "-m", "fixture")
	return r.git("rev-parse", "HEAD")
}

// scanBytes renders the JSON report, inventory and diagnostics exactly as the
// command line encodes them.
func scanBytes(t *testing.T, o engine.Options) []byte {
	t.Helper()
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	o.Severity, o.All = "low", true
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	r, err := engine.Scan(plan, o)
	if err != nil {
		t.Fatal(err)
	}
	if err := enc.Encode(r); err != nil {
		t.Fatal(err)
	}
	for _, u := range r.Inventory {
		if err := enc.Encode(u); err != nil {
			t.Fatal(err)
		}
	}
	o.Diagnostics = true
	d, err := engine.Scan(plan, o)
	if err != nil {
		t.Fatal(err)
	}
	if err := enc.Encode(d.Breakdown()); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

var atFirst = map[string]string{
	"lib.py":       "def compute(x):\n    return x + 1\n",
	"test_calc.py": "from lib import compute\n\ndef test_strict():\n    assert compute(4) == 5\n",
}

var atParent = map[string]string{
	"test_calc.py": `from lib import compute

def test_strict():
    assert compute(4) == 5

def test_partial():
    assert compute(1) == 2
    assert compute(4) == 5

def test_loop():
    for item in []:
        assert compute(item) == item + 1
`,
	"calc.go":      "package calc\n\nfunc Double(x int) int { return x * 2 }\n",
	"calc_test.go": "package calc\n\nimport \"testing\"\n\nfunc TestDouble(t *testing.T) {\n\tif Double(2) != 4 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n",
}

var atChild = map[string]string{
	"test_calc.py": `from lib import compute

def test_strict():
    assert compute(4) is not None

def test_partial():
    assert compute(1) == 2

def test_loop():
    for item in []:
        assert compute(item) == item + 1

def test_added():
    assert compute(0) == 1
`,
	"calc_test.go": "package calc\n\nimport \"testing\"\n\nfunc TestDouble(t *testing.T) {\n\tfor _, x := range []int{} {\n\t\tif Double(x) != x*2 {\n\t\t\tt.Fatal(\"bad\")\n\t\t}\n\t}\n}\n",
}

func TestScanAtMatchesCleanCheckout(t *testing.T) {
	r := newFixtureRepo(t)
	first := r.commit(atFirst)
	parent := r.commit(atParent)
	// An oversized source must produce the same warning and digest whether it
	// is read from a blob or from the working tree.
	r.write(map[string]string{"big_test.py": "# " + strings.Repeat("x", 4<<20) + "\n"})
	child := r.commit(atChild)
	for _, workers := range []int{1, 6} {
		r.git("checkout", "--quiet", "--force", "--detach", child)
		want := scanBytes(t, engine.Options{Base: parent, Workers: workers})
		if !bytes.Contains(want, []byte(`"change":"modified"`)) || !bytes.Contains(want, []byte(`"findings":[{`)) || !bytes.Contains(want, []byte(`big_test.py: larger than 4 MiB`)) {
			t.Fatalf("fixture produced no modified findings: %s", want)
		}

		// Move the checkout elsewhere and disturb every input a working
		// tree scan reads: tracked edits, staged edits and untracked files.
		r.git("checkout", "--quiet", "--force", "--detach", first)
		r.write(map[string]string{"lib.py": "def compute(x):\n    return 0\n"})
		r.git("add", "lib.py")
		r.write(map[string]string{
			"test_calc.py":      "def test_dirty():\n    for x in []:\n        assert x\n",
			"test_untracked.py": "def test_untracked():\n    assert 1 == 1\n",
		})
		got := scanBytes(t, engine.Options{At: child, Base: parent, Workers: workers})
		if !bytes.Equal(got, want) {
			t.Fatalf("workers %d: --at report differs from a clean checkout\nwant %s\ngot  %s", workers, want, got)
		}
		if got := scanBytes(t, engine.Options{At: "HEAD~0", Base: parent, Workers: workers}); bytes.Equal(got, want) {
			t.Fatalf("workers %d: a different revision reproduced the child report", workers)
		}
		r.git("reset", "--quiet", "--hard")
		r.git("clean", "--quiet", "-fdx")
	}
}

func TestScanAtSelectsPathsFromTheRevision(t *testing.T) {
	r := newFixtureRepo(t)
	r.commit(atFirst)
	parent := r.commit(atParent)
	r.git("rm", "--quiet", "calc_test.go")
	r.commit(nil)
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := engine.Scan(plan, engine.Options{At: parent, Paths: []string{"calc_test.go"}, Severity: "low", All: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Run.Tests != 1 || len(rep.Inventory) != 1 || rep.Inventory[0].Path != "calc_test.go" {
		t.Fatalf("expected the one Go declaration of the revision, got %d tests %+v", rep.Run.Tests, rep.Inventory)
	}
}

func TestScanAtIgnoresUnmergedIndex(t *testing.T) {
	r := newFixtureRepo(t)
	r.commit(atFirst)
	parent := r.commit(atParent)
	blob := r.git("hash-object", "-w", "lib.py")
	r.gitInput("0 0000000000000000000000000000000000000000\tlib.py\n100644 "+blob+" 1\tlib.py\n100644 "+blob+" 2\tlib.py\n", "update-index", "--index-info")
	if !strings.Contains(r.git("ls-files", "--stage"), " 2\tlib.py") {
		t.Fatal("fixture has no unmerged entry")
	}
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Scan(plan, engine.Options{Severity: "low"}); err == nil || !strings.Contains(err.Error(), "unmerged") {
		t.Fatalf("working tree scan should refuse unmerged entries, got %v", err)
	}
	rep, err := engine.Scan(plan, engine.Options{At: parent, Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Run.Tests != 4 {
		t.Fatalf("expected the parent's four declarations, got %d", rep.Run.Tests)
	}
}

func TestScanAtRefusesInvalidRequests(t *testing.T) {
	r := newFixtureRepo(t)
	head := r.commit(atFirst)
	tree := r.git("rev-parse", head+"^{tree}")
	blob := r.git("rev-parse", head+":lib.py")
	cases := map[string][]string{
		"unknown revision": {"scan", "--at", "no-such-revision"},
		"tree object":      {"scan", "--at", tree},
		"blob object":      {"scan", "--at", blob},
		"outside path":     {"scan", "--at", head, "../outside.py"},
		"absolute outside": {"scan", "--at", head, os.TempDir()},
	}
	for name, args := range cases {
		if err := run(args); err == nil {
			t.Errorf("%s: expected refusal", name)
		}
	}
	if err := run([]string{"scan", "--at", head, "--format", "inventory", "test_calc.py"}); err != nil {
		t.Errorf("control: a valid revision and path should scan: %v", err)
	}
}
