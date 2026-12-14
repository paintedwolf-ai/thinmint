package analyze

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"sync"
)

type Report struct {
	Flagged      int       `json:"flagged_tests"`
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
func Scan(paths []string, base string) (Report, error) { return Default.Scan(paths, base) }
func (catalog *Catalog) Scan(paths []string, base string) (Report, error) {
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
					b.diff, b.warning = catalog.changes(p, base, s, b.units)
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
	catalog.evaluate(&report, units, tracked)
	return report, nil
}
func (catalog *Catalog) evaluate(report *Report, units []unit, tracked map[string]bool) {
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
	replacements := families{}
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
		c := candidate{u: u, catalog: catalog}
		f := flow{helpers: helpers, vars: map[string]term{}, active: map[string]bool{}, tracked: tracked, scope: u.scope}
		f.run(u, &c, nil)
		report.Checks += c.checks
		if c.checks == 0 {
			report.Unrecognized++
		}
		assess(report, groups, c)
		replacements.inspect(report, c)
	}
	catalog.clusters(report, groups)
	replacements.compare(report)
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
