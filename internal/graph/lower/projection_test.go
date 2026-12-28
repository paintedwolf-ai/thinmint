package lower

import (
	"fmt"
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
			g := testOf(t, "py", body, "")
			if got := returned(g); got != tc.want || len(g.Paths) == 0 || len(g.Cost.Limits) != 0 {
				t.Errorf("%s\nreturned %s, want %s, limits %v", body, got, tc.want, g.Cost.Limits)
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
