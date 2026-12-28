package lower

import (
	"fmt"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestShallowRangeStorage(t *testing.T) {
	for _, pair := range []struct{ before, after, unchanged, changed string }{
		{"False", "True", never, always},
		{"True", "False", always, never},
	} {
		for _, tc := range []struct{ write, read, want string }{
			{"box['ok'] = %s", "box['ok']", pair.changed},
			{"tail[0] = {'ok': %s}", "box['ok']", pair.unchanged},
			{"tail[0]['ok'] = %s", "box['ok']", maybe},
			{"copy = tail[:]\ncopy[0] = {'ok': %s}", "box['ok']", pair.unchanged},
			{"copy = tail[:]\ncopy[0]['ok'] = %s", "box['ok']", maybe},
			{"alias = tail[0]\nalias['ok'] = %s", "box['ok']", maybe},
			{"tail[0]['ok'] = %s", "saved", pair.unchanged},
			{"tail[0]['ok'] = %s", "other['ok']", pair.unchanged},
			{"publish(tail[0], %s)", "box['ok']", maybe},
			{"source[0] = other\ntail[0]['ok'] = %s", "box['ok']", maybe},
			{"source[0] = other\ntail[0]['ok'] = %s", "other['ok']", pair.unchanged},
			{"source[0] = other\nbox['n'] = 2\ntail[0]['ok'] = %s", "box['ok']", maybe},
			{"box['n'] = 2\nsource[0] = other\ntail[0]['ok'] = %s", "box['ok']", maybe},
			{"box['n'] = 2\ntail[0]['ok'] = %s", "box['ok']", maybe},
		} {
			body := fmt.Sprintf(`box = {'ok': %[1]s}
other = {'ok': %[1]s}
saved = box['ok']
source = [box]
tail = source[:]
%[2]s
if %[3]s:
    return
assert saved`, pair.before, fmt.Sprintf(tc.write, pair.after), tc.read)
			for _, before := range []string{"", "box['n'] = 1\n"} {
				input := strings.Replace(body, "tail =", before+"tail =", 1)
				g := testOf(t, "py", input, "")
				if got := returned(g); got != tc.want || len(g.Paths) == 0 || len(g.Cost.Limits) != 0 {
					t.Errorf("%s\nreturned %s, want %s, limits %v", input, got, tc.want, g.Cost.Limits)
				}
			}
		}
	}
}

func TestListSelectionAcrossBranches(t *testing.T) {
	for _, setup := range []string{
		`if choose():
    source[0] = other
elif choose():
    part = source[:]
else:
    part = source[:]
    box['n'] = 1
    %s
    if box['ok']:
        return`,
		`if choose():
    source[0] = other
    raise Exception()
if choose():
    part = source[:]
part = source[:]
box['n'] = 1
%s
if box['ok']:
    return`,
	} {
		for _, tc := range []struct{ write, want string }{
			{"part[0]['ok'] = True", maybe},
			{"part[0] = other", never},
		} {
			body := "box = {'ok': False}\nother = {'ok': True}\nsource = [box]\n" +
				fmt.Sprintf(setup, tc.write)
			if got := returned(testOf(t, "py", body, "")); got != tc.want {
				t.Errorf("%s\nreturned %s, want %s", body, got, tc.want)
			}
		}
	}
}

func TestLateLiteralSlot(t *testing.T) {
	w, slot := newWalk()
	old, newValue := w.keep(&graph.Value{}), w.keep(&graph.Value{})
	call := w.keep(&graph.Value{Origin: &graph.Operation{}})
	base := w.now.env
	w.now.env = base.push()
	w.loseAt(slot.losses, call)
	lost := w.now.env
	w.now.env = base.push()
	w.set(slot, newValue)
	w.initial(slot, old, 0)
	if base.get(slot) != old || w.now.env.get(slot) != newValue {
		t.Fatal("the initial value displaced a path-local write")
	}
	if got := lost.get(slot); got == nil || !got.Unknown || got.PossibleWriter != call.Origin {
		t.Fatalf("lost member no longer depends on its writer: %+v", got)
	}
}

func TestProjectedElementWrite(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "objects.test." + ext
		for _, tc := range []struct{ read, want string }{
			{"box.ok", maybe}, {"saved", never}, {"other.ok", never},
		} {
			src := `test("projected", () => {
				const box = {ok:false}, other = {ok:false};
				const saved = box.ok;
				const rows = [[box]];
				const row = rows[choose()];
				row[0].ok = true;
				if (` + tc.read + `) return;
				expect(saved).toBe(false);
			});`
			g := lowerFiles(t, map[string]string{path: src}, path)
			if got := returned(g); got != tc.want || len(g.Paths) == 0 || len(g.Cost.Limits) != 0 {
				t.Errorf("%s reading %s returned %s, want %s, limits %v", ext, tc.read, got, tc.want, g.Cost.Limits)
			}
		}
	}
}

func TestRepeatedSelectionsShareElementSlots(t *testing.T) {
	work := func(width, count int) int {
		body := "items = [" + strings.Repeat("{'ok': True},", width) + "]\n" +
			strings.Repeat("part = items[:]\n", count) + "assert part"
		g := testOf(t, "py", body, "")
		if len(g.Cost.Limits) != 0 || len(g.Checks) != 1 {
			t.Fatalf("width %d, count %d: limits %v, checks %d", width, count, g.Cost.Limits, len(g.Checks))
		}
		return g.Cost.Work
	}
	narrow := work(1, 16) - work(1, 1)
	wide := work(64, 16) - work(64, 1)
	if wide > narrow {
		t.Errorf("additional slices charged work by width: %d vs %d", wide, narrow)
	}
}

func TestSelectionSurvivesSourceOverwrite(t *testing.T) {
	for _, setup := range []string{
		"part = [seed]",
		"part = [seed][:]",
		"part = [seed][:][:]",
		"part = fetch()",
	} {
		next, replace := never, never
		if setup == "part = fetch()" {
			// No proof that indexing the fetched value copies its slots.
			next, replace = maybe, maybe
		}
		for _, tc := range []struct{ steps, read, want string }{
			{"part[0] = other\ncopy[0]['ok'] = True", "box", maybe},
			{"part[0] = other\ncopy[0]['ok'] = True", "other", next},
			{"part[0] = other\ncopy[0]['ok'] = True", "unrelated", never},
			{"part[0] = other\ncopy[0] = unrelated", "box", replace},
			{"part[0] = other\nbox['ok'] = False\ncopy[0]['ok'] = True", "box", maybe},
			{"alias = copy[0]\npart[0] = other\nalias['ok'] = True", "box", maybe},
			{"part[0] = other\nalias = copy[0]\nalias['ok'] = True", "box", maybe},
			{"part[0] = other\nfresh = part[:]\nfresh[0]['ok'] = True", "other", maybe},
			{"part[0] = other\npart[0]['ok'] = True", "box", never},
			{"part[0] = other\npublish([part, copy])", "box", maybe},
			{"part[0] = other\npublish([copy, part])", "box", maybe},
			{"part[0] = other\npublish(part)", "box", never},
		} {
			body := fmt.Sprintf(`seed = {'ok': False}
box = {'ok': False}
other = {'ok': False}
unrelated = {'ok': False}
%s
part[0] = box
copy = part[:]
%s
if %s['ok']:
    return
assert unrelated`, setup, tc.steps, tc.read)
			g := testOf(t, "py", body, "")
			if got := returned(g); got != tc.want || len(g.Paths) == 0 || len(g.Cost.Limits) != 0 {
				t.Errorf("%s\nreturned %s, want %s, limits %v", body, got, tc.want, g.Cost.Limits)
			}
		}
	}
}

func TestRepeatedDisplacementOfTheSameAliases(t *testing.T) {
	work := func(repeats int) int {
		body := "a = {'ok': False}\nb = {'ok': False}\nsource = fetch()\nsource[0] = a\npart = source[:]\n" +
			strings.Repeat("source[0] = b\nsource[0] = a\n", repeats) +
			"source[0] = b\npart[0]['ok'] = True\nif a['ok']:\n    return\nassert b"
		g := testOf(t, "py", body, "")
		if returned(g) != maybe || len(g.Cost.Limits) != 0 {
			t.Fatalf("%d repetitions: paths %s, limits %v", repeats, returned(g), g.Cost.Limits)
		}
		return g.Cost.Work
	}
	start, middle, end := work(4), work(12), work(20)
	if end-middle > middle-start {
		t.Fatalf("successive overwrites of the same aliases increased the work per store: %d, %d, %d", start, middle, end)
	}
}

func TestKeywordProjectionSharesOnlyTheSelectedObject(t *testing.T) {
	for _, tc := range []struct{ formals, use string }{
		{"box, other", "box"},
		{"**fields", "fields['box']"},
	} {
		helpers := fmt.Sprintf(`def change(item):
    item['ok'] = True
def forward(fn, %s):
    fn(%s)`, tc.formals, tc.use)
		for _, read := range []struct{ name, want string }{{"selected", maybe}, {"sibling", never}} {
			body := fmt.Sprintf(`selected = {'ok': False}
sibling = {'ok': False}
forward(change, other=sibling, box=selected)
if %s['ok']:
    return
assert True`, read.name)
			g := testOf(t, "py", body, helpers)
			if got := returned(g); got != read.want {
				t.Errorf("%s\n%s\nreturns %s, want %s", helpers, body, got, read.want)
			}
		}
	}
}
