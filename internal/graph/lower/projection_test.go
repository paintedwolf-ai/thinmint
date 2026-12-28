package lower

import (
	"fmt"
	"strings"
	"testing"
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
