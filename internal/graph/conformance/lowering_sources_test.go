package conformance_test

import (
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// marked is a small source whose checks have names. ran lists those that run
// when the source is executed, which was done apart from this test.
type marked struct {
	name  string
	ran   []string
	files map[string]string
}

var (
	markedHead = regexp.MustCompile(`^== (\S+) : (.*)$`)
	markedFile = regexp.MustCompile(`^-- (\S+) --$`)
	markIn     = regexp.MustCompile(`(?i)mark\("([^"]+)"\)`)
	markRules  = []string{"T404", "T405", "T406", "T408", "T409", "T621", "T622", "T623", "T625", "T626", "T627", "T702", "T703"}
)

func markedSources(t *testing.T) (out []marked) {
	data, err := os.ReadFile("testdata/lowering-sources.txt")
	if err != nil {
		t.Fatal(err)
	}
	path := ""
	for _, l := range strings.SplitAfter(string(data), "\n") {
		line := strings.TrimSuffix(l, "\n")
		if m := markedHead.FindStringSubmatch(line); m != nil {
			out, path = append(out, marked{name: m[1], ran: strings.Split(m[2], ", "), files: map[string]string{}}), ""
		} else if m := markedFile.FindStringSubmatch(line); m != nil {
			path = m[1]
		} else if path != "" {
			out[len(out)-1].files[path] += l
		}
	}
	for _, m := range out {
		if strings.HasPrefix(m.name, "go-") {
			m.files["go.mod"] = "module example.com/shop\n\ngo 1.26\n"
		}
	}
	return out
}

// keeping leaves out the marks of one kind. It says whether any is left.
func (m marked) keeping(ran bool) (files map[string]string, some bool) {
	files = map[string]string{}
	for p, src := range m.files {
		lines := strings.Split(src, "\n")
		for i, l := range lines {
			at := markIn.FindStringSubmatch(l)
			if at == nil {
				continue
			}
			if slices.Contains(m.ran, at[1]) == ran {
				some = true
				continue
			}
			with := "pass"
			if strings.HasPrefix(m.name, "go-") {
				with = "_ = 0"
			}
			lines[i] = l[:len(l)-len(strings.TrimLeft(l, " \t"))] + with
		}
		files[p] = strings.Join(lines, "\n")
	}
	return files, some
}

func (m marked) asked(plan query.Plan, files map[string]string) string {
	surface, _, _ := strings.Cut(m.name, "-")
	var out []string
	for _, rule := range markRules {
		got, detail, _ := answer(plan, pair{Surface: surface, Rule: rule}, &pairCase{Expect: []string{"clear"}, files: files})
		if got == "clear" {
			continue
		}
		if got != "unknown" {
			got += fmt.Sprintf("(%.160s)", strings.ReplaceAll(detail, "\n", " "))
		}
		out = append(out, rule+"="+got)
	}
	return strings.Join(out, " ")
}

// follows says whether a path has just the marks that run, and which of them no
// path has.
func (m marked) follows(tests []*graph.Test) (verdict string, paths []string) {
	seen, exact := map[string]bool{}, false
	for _, x := range tests {
		for _, p := range x.Paths {
			on := map[string]bool{}
			for _, c := range p.Checks {
				lines := strings.Split(m.files[c.Span.Path], "\n")
				if at := markIn.FindStringSubmatch(lines[max(0, min(c.Span.Line, len(lines))-1)]); at != nil {
					on[at[1]], seen[at[1]] = true, true
				}
			}
			has := slices.Sorted(maps.Keys(on))
			exact = exact || slices.Equal(has, m.ran)
			paths = append(paths, fmt.Sprintf("%v%s", has, map[bool]string{true: "?"}[p.Unknown]))
		}
	}
	verdict = "no path with just these"
	if exact {
		verdict = "ok"
	}
	for _, k := range m.ran {
		if !seen[k] {
			verdict = "HIDDEN " + k
		}
	}
	slices.Sort(paths)
	return verdict, slices.Compact(paths)
}

// TestLoweringSources prints what the lowering and the rules say of each source.
func TestLoweringSources(t *testing.T) {
	plan, begun, wrong := *pairPlan(t), time.Now(), 0
	for _, m := range markedSources(t) {
		r, err := readCore(m.files)
		if err != nil {
			t.Errorf("SRC %s | %v", m.name, err)
			continue
		}
		verdict, paths := m.follows(r.all())
		if verdict != "ok" {
			wrong++
		}
		line := fmt.Sprintf("SRC %s | ran %v | %s | paths %v | open: %s", m.name, m.ran, verdict, paths, r.reasons())
		if time.Since(begun) > 6*time.Minute {
			fmt.Println(line, "| rules not asked")
			continue
		}
		live, _ := m.keeping(true)
		line += " | LIVE " + m.asked(plan, live)
		if dead, some := m.keeping(false); some {
			line += " | DEAD " + m.asked(plan, dead)
		}
		fmt.Println(line)
	}
	if wrong > 0 {
		t.Errorf("%d sources have no path with just the checks that run", wrong)
	}
}
