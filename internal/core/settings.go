package core

import (
	"embed"
	"encoding/json"
	"path"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
	"github.com/paintedwolf-ai/thinmint/internal/language"
)

//go:embed runners.yaml
var runnersFS embed.FS

// RunnerTable describes the documented test-file collection rules for one surface.
type RunnerTable struct {
	Surface        string   `doc:"surface,required"`
	Name           string   `doc:"name,required"`
	DocURL         string   `doc:"doc_url,required"`
	CaseSensitive  bool     `doc:"case_sensitive"`
	BasePatterns   []string `doc:"base_patterns"`
	ExcludeBases   []string `doc:"exclude_bases"`
	DirMarkers     []string `doc:"dir_markers"`
	ScanAllContent bool     `doc:"scan_all_content"`
}

type runnersDoc struct {
	Runners []RunnerTable `doc:"runners,required"`
}

var (
	runnersOnce  sync.Once
	runnersByExt map[string]RunnerTable
)

func loadRunners() map[string]RunnerTable {
	runnersOnce.Do(func() {
		data, err := runnersFS.ReadFile("runners.yaml")
		if err != nil {
			panic(err)
		}
		node, err := docload.Decode(docload.Source{Name: "internal/core/runners.yaml", Data: data})
		if err != nil {
			panic(err)
		}
		var doc runnersDoc
		if err := docload.Into(node, &doc); err != nil {
			panic(err)
		}
		runnersByExt = make(map[string]RunnerTable, len(doc.Runners))
		for _, r := range doc.Runners {
			runnersByExt[r.Surface] = r
		}
	})
	return runnersByExt
}

// RepoSettings holds parsed runner settings (e.g. pytest python_files, mocha spec)
// and any concise notice about a known runner whose patterns cannot be read.
type RepoSettings struct {
	PytestPatterns    []string
	HasPytestPatterns bool
	PytestNotice      *Unread
	MochaPatterns     []string
	Notices           []Unread
	NoWebRunnerNotice *Unread
}

// loadRepoSettings reads runner configuration files from root using the
// protected regular-file reader.
func loadRepoSettings(root string) RepoSettings {
	var rs RepoSettings
	rs.PytestPatterns, rs.HasPytestPatterns, rs.PytestNotice = loadPytestSettings(root)
	mochaPats, webNotices, noWebRunner := loadWebRunnerNotices(root)
	rs.MochaPatterns = mochaPats
	rs.Notices = append(rs.Notices, webNotices...)
	rs.NoWebRunnerNotice = noWebRunner
	return rs
}

// loadWebRunnerNotices inspects Mocha configuration and package.json using the
// protected regular-file reader, returning supported Mocha spec patterns, any
// Mocha notices, and an optional notice when package.json exists without any
// supported JS/TS runner configured (jest, vitest, or mocha).
func loadWebRunnerNotices(root string) ([]string, []Unread, *Unread) {
	var mochaPatterns []string
	var notices []Unread
	mochaKnown := false
	for _, name := range []string{".mocharc.json", ".mocharc.yaml", ".mocharc.yml"} {
		data, err := readRegularFile(root, name)
		if err != nil {
			continue
		}
		if pats := parseMochaSpec(name, data); len(pats) > 0 {
			mochaKnown = true
			for _, p := range pats {
				if !supportedMochaPattern(p) {
					notices = append(notices, Unread{
						Path:   name,
						Reason: "mocha spec pattern " + p + " cannot be matched",
					})
					continue
				}
				mochaPatterns = append(mochaPatterns, p)
			}
			break
		}
	}
	data, err := readRegularFile(root, "package.json")
	if err != nil {
		return mochaPatterns, notices, nil
	}
	var pkg struct {
		Jest            any               `json:"jest"`
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return mochaPatterns, notices, nil
	}
	_, hasMochaDep := pkg.Dependencies["mocha"]
	_, hasMochaDev := pkg.DevDependencies["mocha"]
	if hasMochaDep || hasMochaDev {
		if !mochaKnown {
			notices = append(notices, Unread{
				Path:   "package.json",
				Reason: "mocha test runner patterns are not modeled; tests without .test./.spec. in their name may be skipped",
			})
		}
		return mochaPatterns, notices, nil
	}
	if mochaKnown {
		return mochaPatterns, notices, nil
	}
	webCfg := detectWebConfig(root)
	if webCfg.HasJest || webCfg.HasVitest {
		return mochaPatterns, notices, nil
	}
	return mochaPatterns, notices, &Unread{
		Path:   "package.json",
		Reason: "no supported test runner found, JavaScript and TypeScript tests may be skipped",
	}
}

func parseMochaSpec(name string, data []byte) []string {
	node, err := docload.Decode(docload.Source{Name: name, Data: data})
	if err != nil || node == nil || node.Object == nil {
		return nil
	}
	specNode := node.Object["spec"]
	if specNode == nil {
		return nil
	}
	if s, ok := specNode.Scalar.(string); ok && strings.TrimSpace(s) != "" {
		return []string{strings.TrimSpace(s)}
	}
	if specNode.List != nil {
		var out []string
		for _, item := range specNode.List {
			if s, ok := item.Scalar.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	}
	return nil
}

// matchFnmatch matches pat against s with Python fnmatch semantics:
// '*', '?', '[seq]', '[!seq]', unclosed '[' as literal '[', and literal '\'.
// '*' matches any sequence including '/'; '?' and classes match one rune.
func matchFnmatch(pat, s string) bool {
	pr := []rune(pat)
	sr := []rune(s)
	pi, si := 0, 0
	starIdx, matchIdx := -1, 0
	for si < len(sr) {
		if pi < len(pr) && pr[pi] == '*' {
			starIdx = pi
			matchIdx = si
			pi++
			continue
		}
		if pi < len(pr) {
			if nextPI, ok := matchFnmatchAtom(pr, pi, sr[si]); ok {
				pi = nextPI
				si++
				continue
			}
		}
		if starIdx != -1 {
			pi = starIdx + 1
			matchIdx++
			si = matchIdx
		} else {
			return false
		}
	}
	for pi < len(pr) && pr[pi] == '*' {
		pi++
	}
	return pi == len(pr)
}

// matchFnmatchAtom matches one non-'*' atom of pat starting at pi against ch.
func matchFnmatchAtom(pat []rune, pi int, ch rune) (int, bool) {
	switch pat[pi] {
	case '?':
		return pi + 1, true
	case '[':
		j := pi + 1
		negate := false
		if j < len(pat) && pat[j] == '!' {
			negate = true
			j++
		}
		if j < len(pat) && pat[j] == ']' {
			j++
		}
		for j < len(pat) && pat[j] != ']' {
			j++
		}
		if j >= len(pat) {
			return pi + 1, ch == '['
		}
		start := pi + 1
		if negate {
			start++
		}
		hit := false
		for k := start; k < j; {
			if k+2 < j && pat[k+1] == '-' {
				if ch >= pat[k] && ch <= pat[k+2] {
					hit = true
				}
				k += 3
			} else {
				if ch == pat[k] {
					hit = true
				}
				k++
			}
		}
		if negate {
			hit = !hit
		}
		return j + 1, hit
	default:
		return pi + 1, pat[pi] == ch
	}
}

// isCollectedByRunner reports whether relSlash should be read/judged for surf,
// honoring the YAML runner table and project RepoSettings.
func (rs RepoSettings) isCollectedByRunner(relSlash string, surf *language.Surface) bool {
	if surf == nil {
		return false
	}
	tbl, ok := loadRunners()[surf.Name]
	if !ok {
		return false
	}
	if tbl.ScanAllContent {
		return true
	}
	base := path.Base(relSlash)
	matchBase := base
	if !tbl.CaseSensitive {
		matchBase = strings.ToLower(base)
	}
	for _, ex := range tbl.ExcludeBases {
		if ex == matchBase {
			return false
		}
	}
	// If pytest.ini / pyproject.toml / setup.cfg / tox.ini defines python_files, use it.
	patterns := tbl.BasePatterns
	if surf.Name == "py" && rs.HasPytestPatterns {
		patterns = rs.PytestPatterns
	}
	for _, pat := range patterns {
		if !tbl.CaseSensitive {
			pat = strings.ToLower(pat)
		}
		if strings.Contains(pat, "/") {
			target := relSlash
			if !tbl.CaseSensitive {
				target = strings.ToLower(relSlash)
			}
			if strings.HasPrefix(pat, "/") {
				if matchFnmatch(pat, target) {
					return true
				}
			} else if matchFnmatch("*/"+pat, "/\x00/"+target) {
				return true
			}
			continue
		}
		if surf.Name == "py" {
			if matchFnmatch(pat, matchBase) {
				return true
			}
			continue
		}
		if matched, err := path.Match(pat, matchBase); err == nil && matched {
			return true
		}
	}
	for _, dm := range tbl.DirMarkers {
		if strings.HasPrefix(relSlash, dm+"/") || strings.Contains(relSlash, "/"+dm+"/") {
			return true
		}
	}
	// Mocha spec patterns from .mocharc.{json,yaml,yml}.
	if (surf.Name == "js" || surf.Name == "ts" || surf.Name == "tsx") && len(rs.MochaPatterns) > 0 {
		for _, pat := range rs.MochaPatterns {
			if matchMochaPattern(pat, relSlash) {
				return true
			}
		}
	}
	return false
}

func supportedMochaPattern(pat string) bool {
	trimmed := strings.TrimSpace(pat)
	if trimmed == "" || strings.ContainsAny(trimmed, "{}") || strings.HasPrefix(trimmed, "!") {
		return false
	}
	for _, ext := range []string{"@(", "+(", "?(", "!(", "*("} {
		if strings.Contains(trimmed, ext) {
			return false
		}
	}
	p := strings.TrimSuffix(strings.TrimPrefix(trimmed, "./"), "/")
	for _, seg := range strings.Split(p, "/") {
		if seg == "**" {
			continue
		}
		if _, err := path.Match(seg, ""); err != nil {
			return false
		}
	}
	return true
}

// matchMochaPattern matches pat against relSlash segment by segment.
// "**" matches zero or more path segments; every other segment uses path.Match.
// A pattern without wildcards matches a file or a directory with everything below it.
func matchMochaPattern(pat, relSlash string) bool {
	trimmed := strings.TrimSpace(pat)
	if trimmed == "" {
		return false
	}
	p := strings.TrimPrefix(trimmed, "./")
	rel := strings.TrimPrefix(relSlash, "./")
	if strings.HasSuffix(p, "/") {
		return strings.HasPrefix(rel, p)
	}
	if !strings.ContainsAny(p, "*?[") {
		return rel == p || strings.HasPrefix(rel, p+"/")
	}
	return matchSegments(strings.Split(p, "/"), strings.Split(rel, "/"))
}

func matchSegments(patSegs, pathSegs []string) bool {
	if len(patSegs) == 0 {
		return len(pathSegs) == 0
	}
	if patSegs[0] == "**" {
		if matchSegments(patSegs[1:], pathSegs) {
			return true
		}
		return len(pathSegs) > 0 && matchSegments(patSegs, pathSegs[1:])
	}
	if len(pathSegs) == 0 {
		return false
	}
	matched, err := path.Match(patSegs[0], pathSegs[0])
	if err != nil || !matched {
		return false
	}
	return matchSegments(patSegs[1:], pathSegs[1:])
}
