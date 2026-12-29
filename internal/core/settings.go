package core

import (
	"embed"
	"encoding/json"
	"path"
	"slices"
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
	SettingsFiles  []string `doc:"settings_files"`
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
	MochaPatterns     []string
	HasJest           bool
	HasVitest         bool
	HasMocha          bool
	Notices           []Unread
	NoWebRunnerNotice *Unread
}

func loadRepoSettings(root string) RepoSettings {
	return loadRepoSettingsWithReader(func(name string) ([]byte, error) {
		return readRegularFile(root, name)
	}, func() WebConfig {
		return detectWebConfig(root)
	})
}

func loadRepoSettingsWithReader(readFile func(string) ([]byte, error), webCfgFn func() WebConfig) RepoSettings {
	var rs RepoSettings
	// Python: pytest.ini, pyproject.toml, setup.cfg, tox.ini in pytest's documented order.
	for _, cfgName := range []string{"pytest.ini", "pyproject.toml", "setup.cfg", "tox.ini"} {
		data, err := readFile(cfgName)
		if err != nil {
			continue
		}
		pats, ok := parsePytestPythonFiles(cfgName, data)
		if ok {
			rs.PytestPatterns = pats
			break
		}
	}
	mochaPats, webNotices, noWebRunner, webCfg, hasMocha := loadWebRunnerNoticesWithReader(readFile, webCfgFn)
	rs.MochaPatterns = mochaPats
	rs.HasJest = webCfg.HasJest
	rs.HasVitest = webCfg.HasVitest
	rs.HasMocha = hasMocha
	rs.Notices = append(rs.Notices, webNotices...)
	rs.NoWebRunnerNotice = noWebRunner
	return rs
}

// loadWebRunnerNotices inspects Mocha configuration and package.json using the
// provided file reader, returning supported Mocha spec patterns, any Mocha
// notices, an optional notice when package.json exists without any supported
// JS/TS runner configured (jest, vitest, or mocha), the web config flags, and
// whether mocha is present.
func loadWebRunnerNoticesWithReader(readFile func(string) ([]byte, error), webCfgFn func() WebConfig) ([]string, []Unread, *Unread, WebConfig, bool) {
	var mochaPatterns []string
	var notices []Unread
	mochaKnown := false
	for _, name := range []string{".mocharc.json", ".mocharc.yaml", ".mocharc.yml"} {
		data, err := readFile(name)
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
	webCfg := webCfgFn()
	data, err := readFile("package.json")
	if err != nil {
		return mochaPatterns, notices, nil, webCfg, mochaKnown
	}
	var pkg struct {
		Jest            any               `json:"jest"`
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return mochaPatterns, notices, nil, webCfg, mochaKnown
	}
	_, hasMochaDep := pkg.Dependencies["mocha"]
	_, hasMochaDev := pkg.DevDependencies["mocha"]
	hasMocha := mochaKnown || hasMochaDep || hasMochaDev
	if hasMochaDep || hasMochaDev {
		if !mochaKnown {
			notices = append(notices, Unread{
				Path:   "package.json",
				Reason: "mocha test runner patterns are not modeled; tests without .test./.spec. in their name may be skipped",
			})
		}
		return mochaPatterns, notices, nil, webCfg, hasMocha
	}
	if mochaKnown || webCfg.HasJest || webCfg.HasVitest {
		return mochaPatterns, notices, nil, webCfg, hasMocha
	}
	return mochaPatterns, notices, &Unread{
		Path:   "package.json",
		Reason: "no supported test runner found, JavaScript and TypeScript tests may be skipped",
	}, webCfg, false
}

// runnerSettingsChanged reports the first root runner config path if the
// effective runner settings (pytest patterns, mocha patterns, jest/vitest/mocha
// presence) differ between baseTree and head.
func runnerSettingsChanged(c checkout, baseTree map[string]treeEntry, head RepoSettings) string {
	cfgNames := []string{
		"pytest.ini", "pyproject.toml", "setup.cfg", "tox.ini",
		"package.json",
		".mocharc.json", ".mocharc.yaml", ".mocharc.yml",
		"jest.config.js", "jest.config.ts", "jest.config.cjs", "jest.config.mjs", "jest.config.json",
		"vitest.config.js", "vitest.config.ts", "vitest.config.cjs", "vitest.config.mjs",
	}
	changedPath := ""
	for _, name := range cfgNames {
		baseEnt, hasBase := baseTree[name]
		headData, headErr := c.workingFile(name)
		headOID := ""
		if headErr == nil {
			headOID = blobOID(c.objectFormat, headData)
		}
		if hasBase != (headErr == nil) || (hasBase && headErr == nil && baseEnt.oid != headOID) {
			if changedPath == "" {
				changedPath = name
			}
		}
	}
	if changedPath == "" {
		return ""
	}
	readBase := func(name string) ([]byte, error) {
		ent, ok := baseTree[name]
		if !ok || ent.err != nil {
			return nil, errMissing
		}
		var data []byte
		err := readBlobs(c.dir, 1, func(int) (string, int) { return ent.oid, ent.size }, func(_ int, b []byte) error {
			data = b
			return nil
		})
		return data, err
	}
	baseWebCfg := func() WebConfig {
		var cfg WebConfig
		for name := range baseTree {
			low := strings.ToLower(name)
			if strings.HasPrefix(low, "jest.config.") {
				cfg.HasJest = true
			}
			if strings.HasPrefix(low, "vitest.config.") {
				cfg.HasVitest = true
			}
		}
		if data, err := readBase("package.json"); err == nil {
			var pkg struct {
				Jest            any               `json:"jest"`
				Dependencies    map[string]string `json:"dependencies"`
				DevDependencies map[string]string `json:"devDependencies"`
			}
			if json.Unmarshal(data, &pkg) == nil {
				if pkg.Jest != nil {
					cfg.HasJest = true
				}
				for _, m := range []map[string]string{pkg.Dependencies, pkg.DevDependencies} {
					if _, ok := m["jest"]; ok {
						cfg.HasJest = true
					}
					if _, ok := m["vitest"]; ok {
						cfg.HasVitest = true
					}
				}
			}
		}
		return cfg
	}
	base := loadRepoSettingsWithReader(readBase, baseWebCfg)
	if !slices.Equal(base.PytestPatterns, head.PytestPatterns) ||
		!slices.Equal(base.MochaPatterns, head.MochaPatterns) ||
		base.HasJest != head.HasJest ||
		base.HasVitest != head.HasVitest ||
		base.HasMocha != head.HasMocha {
		return changedPath
	}
	return ""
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

// parsePytestPythonFiles extracts `python_files` from pytest.ini, pyproject.toml,
// setup.cfg, or tox.ini. Returns (patterns, true) when the option is explicitly set.
func parsePytestPythonFiles(filename string, data []byte) ([]string, bool) {
	lines := strings.Split(string(data), "\n")
	section := ""
	targetSection := ""
	switch strings.ToLower(filename) {
	case "pytest.ini":
		targetSection = "pytest"
	case "setup.cfg":
		targetSection = "tool:pytest"
	case "tox.ini":
		targetSection = "pytest"
	case "pyproject.toml":
		targetSection = "tool.pytest.ini_options"
	default:
		return nil, false
	}
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		if section != targetSection {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != "python_files" {
			continue
		}
		val = strings.TrimSpace(val)
		if filename == "pyproject.toml" && strings.HasPrefix(val, "[") {
			// Collect multi-line TOML string array if needed.
			buf := val
			for !strings.Contains(buf, "]") && i+1 < len(lines) {
				i++
				buf += " " + strings.TrimSpace(lines[i])
			}
			inner := strings.TrimSuffix(strings.TrimPrefix(buf, "["), "]")
			var pats []string
			for _, item := range strings.Split(inner, ",") {
				p := strings.Trim(strings.TrimSpace(item), `"'`)
				if p != "" {
					pats = append(pats, p)
				}
			}
			return pats, len(pats) > 0
		}
		val = strings.Trim(val, `"'`)
		pats := strings.Fields(val)
		return pats, len(pats) > 0
	}
	return nil, false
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
	if surf.Name == "py" && len(rs.PytestPatterns) > 0 {
		patterns = rs.PytestPatterns
	}
	for _, pat := range patterns {
		if !tbl.CaseSensitive {
			pat = strings.ToLower(pat)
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
