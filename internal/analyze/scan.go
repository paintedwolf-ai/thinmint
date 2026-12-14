package analyze

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

type Report struct {
	Files        int       `json:"files"`
	Tests        int       `json:"tests"`
	Checks       int       `json:"checks"`
	Unrecognized int       `json:"tests_without_recognized_checks"`
	Skipped      int       `json:"skipped_tests"`
	Warnings     []string  `json:"warnings"`
	Findings     []Finding `json:"findings"`
}

func git(args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	v, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, v)
	}
	return v, nil
}
func Scan(paths []string, base string) (Report, error) {
	var report Report
	tracked := map[string]bool{}
	data, err := git("ls-files", "-z", "--cached")
	if err != nil {
		return report, err
	}
	for _, p := range strings.Split(string(data), "\x00") {
		if p != "" {
			tracked[p] = true
		}
	}
	selected := maps.Clone(tracked)
	if len(paths) > 0 {
		b, err := git(append([]string{"ls-files", "-z", "--"}, paths...)...)
		if err != nil {
			return report, err
		}
		selected = map[string]bool{}
		for _, p := range strings.Split(string(b), "\x00") {
			selected[p] = true
		}
	}
	if base != "" {
		if strings.HasPrefix(base, "-") {
			return report, fmt.Errorf("invalid base")
		}
		ref, err := git("rev-parse", "--verify", "--end-of-options", base+"^{commit}")
		if err != nil {
			return report, err
		}
		base = strings.TrimSpace(string(ref))
		b, err := git("diff", "--relative", "--name-only", "-z", "--diff-filter=ACMRT", base, "--")
		if err != nil {
			return report, err
		}
		changed := map[string]bool{}
		for _, p := range strings.Split(string(b), "\x00") {
			changed[p] = true
		}
		for p := range selected {
			if !changed[p] {
				delete(selected, p)
			}
		}
	}
	var files []string
	for p := range tracked {
		if language(p) == "" {
			continue
		}
		if !selected[p] && (len(paths) > 0 || base != "") {
			continue
		}
		skip := false
		for _, part := range strings.Split(p, "/") {
			switch part {
			case "third_party", "node_modules", "vendor", "testdata", ".venv", "target":
				skip = true
			}
		}
		if !skip {
			files = append(files, p)
		}
	}
	sort.Strings(files)
	type batch struct {
		diff    []Finding
		units   []unit
		warning string
	}
	batches := make([]batch, len(files))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(6, runtime.GOMAXPROCS(0)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := parsers{}
			defer p.close()
			for i := range jobs {
				path := files[i]
				b := &batches[i]
				info, err := os.Lstat(path)
				if err != nil || !info.Mode().IsRegular() || info.Size() > 4<<20 {
					b.warning = path + ": unavailable, nonregular or exceeds 4 MiB"
					continue
				}
				data, err := os.ReadFile(path)
				if err != nil {
					b.warning = err.Error()
					continue
				}
				s := source{path, language(path), data}
				if s.lang == "rs" && !bytes.Contains(data, []byte("test")) {
					continue
				}
				tree, err := p.parse(s)
				if err != nil {
					b.warning = err.Error()
					continue
				}
				root := tree.RootNode()
				if root.HasError() {
					b.warning = path + ": incomplete parse"
				}
				b.units = s.discover(root)
				if base != "" && b.warning == "" {
					b.diff, b.warning = changes(p, base, s, b.units)
				}
				tree.Close()
			}
		}()
	}
	for i := range files {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	report.Files = len(files)
	var units []unit
	for _, b := range batches {
		if b.warning != "" {
			report.Warnings = append(report.Warnings, b.warning)
		}
		units = append(units, b.units...)
		report.Findings = append(report.Findings, b.diff...)
	}
	report.evaluate(units, tracked)
	return report, nil
}
func (report *Report) evaluate(units []unit, tracked map[string]bool) {
	helpers := map[string]*unit{}
	for i := range units {
		u := &units[i]
		if strings.HasPrefix(u.name, "@") {
			k := u.scope + "\x00" + u.name[1:]
			if _, exists := helpers[k]; exists {
				helpers[k] = nil
			} else {
				helpers[k] = u
			}
		}
	}
	groups := map[string][]member{}
	for i := range units {
		u := &units[i]
		if strings.HasPrefix(u.name, "@") {
			continue
		}
		if u.broken {
			report.Skipped++
			continue
		}
		report.Tests++
		c := candidate{u: u}
		f := flow{map[string]string{}, map[string]string{}, helpers, map[string]bool{}, tracked, u.scope}
		f.run(u, &c, nil)
		report.Checks += c.checks
		if c.checks == 0 {
			report.Unrecognized++
		}
		assess(report, groups, c)
	}
	clusters(report, groups)
	sort.SliceStable(report.Findings, func(i, j int) bool {
		a, b := report.Findings[i], report.Findings[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Rule < b.Rule
	})
}

type member struct {
	u      *unit
	a      observation
	checks int
}

func assess(r *Report, groups map[string][]member, c candidate) {
	useful := 0
	for _, a := range c.observations {
		if !guard(a.expr) {
			useful++
		}
	}
	for _, a := range c.observations {
		if a.rule != "" {
			if (a.rule == "T103" || a.rule == "T304") && useful != 1 {
				continue
			}
			if useful == 1 && a.rule == "T301" && strings.HasPrefix(a.expr, "failIf(!strings.Contains(") && strings.Count(a.expanded, "(") <= 3 {
				a.level = "high"
			}
			r.Findings = append(r.Findings, c.finding(a))
		}
		if useful != 1 || guard(a.expr) {
			continue
		}
		if c.u.incident && !c.u.loop {
			x := a
			x.rule = "T401"
			x.level = "low"
			x.detail = "Incident marker and one recognized non-guard check. This is a review hint."
			r.Findings = append(r.Findings, c.finding(x))
		}
		if strings.HasPrefix(a.subject, "errors.") || strings.HasPrefix(a.subject, "screen.") || a.subject == "" || len(a.expanded) > 300 || len(a.shape) > 240 || strings.Count(a.expr, "||")+strings.Count(a.expr, "&&") > 0 {
			continue
		}
		scope := filepath.Dir(c.u.Path)
		if strings.Contains(a.subject, ".") && a.rule == "T301" {
			scope = c.u.lang
		}
		key := scope + "|" + a.subject + "|" + a.shape
		groups[key] = append(groups[key], member{c.u, a, c.checks})
	}
}
func guard(s string) bool {
	v := strings.ReplaceAll(s, " ", "")
	return v == "failIf(err!=nil)" || strings.HasPrefix(v, "NoError(") || strings.HasPrefix(v, "NoErrorf(")
}
func clusters(r *Report, groups map[string][]member) {
	var keys []string
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		g := groups[key]
		if len(g) < 2 {
			continue
		}
		exact := map[string][]member{}
		var order []string
		for _, m := range g {
			v := m.a.expanded
			if len(exact[v]) == 0 {
				order = append(order, v)
			}
			exact[v] = append(exact[v], m)
		}
		emit := func(id string, v []member) {
			m := v[0]
			a := m.a
			a.rule = id
			a.level = "medium"
			a.detail = fmt.Sprintf("%d tests share a check shape involving %s. Symbol identity and setup require review.", len(v), a.subject)
			if id == "T402" {
				a.detail = fmt.Sprintf("%d tests repeat the same expanded check on %s.", len(v), a.subject)
			}
			x := candidate{u: m.u, checks: m.checks}.finding(a)
			for _, other := range v[1:] {
				x.Related = append(x.Related, where(other.a.at)+" "+other.u.name+" "+other.a.expanded)
			}
			r.Findings = append(r.Findings, x)
		}
		for _, k := range order {
			if len(exact[k]) > 1 {
				emit("T402", exact[k])
			}
		}
		if len(order) >= 3 {
			emit("T403", g)
		}
	}
}
