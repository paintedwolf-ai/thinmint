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

// RunnerTable describes the documented test-file collection rules for one surface (588.4, 588.5).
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
// and any concise notice about a known runner whose patterns cannot be read (588.2, 588.3, 591.5).
type RepoSettings struct {
	PytestPatterns []string
	MochaPatterns  []string
	Notices        []Unread
}

// loadRepoSettings reads runner configuration files from root using the
// protected regular-file reader (582.8, 588.2, 588.3, 591.5).
func loadRepoSettings(root string) RepoSettings {
	var rs RepoSettings
	// Python: pytest.ini, pyproject.toml, setup.cfg, tox.ini in pytest's documented order.
	for _, cfgName := range []string{"pytest.ini", "pyproject.toml", "setup.cfg", "tox.ini"} {
		data, err := readRegularFile(root, cfgName)
		if err != nil {
			continue
		}
		pats, ok := parsePytestPythonFiles(cfgName, data)
		if ok {
			rs.PytestPatterns = pats
			break
		}
	}
	// Mocha: read a literal `spec` entry from .mocharc.{json,yaml,yml} if present;
	// keep a notice for any pattern that cannot be matched (589.C, 591.5, 593.1).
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
					rs.Notices = append(rs.Notices, Unread{
						Path:   name,
						Reason: "mocha spec pattern " + p + " cannot be matched",
					})
					continue
				}
				rs.MochaPatterns = append(rs.MochaPatterns, p)
			}
			break
		}
	}
	if !mochaKnown {
		if data, err := readRegularFile(root, "package.json"); err == nil {
			var pkg struct {
				Dependencies    map[string]string `json:"dependencies"`
				DevDependencies map[string]string `json:"devDependencies"`
			}
			if json.Unmarshal(data, &pkg) == nil {
				_, hasMochaDep := pkg.Dependencies["mocha"]
				_, hasMochaDev := pkg.DevDependencies["mocha"]
				if hasMochaDep || hasMochaDev {
					rs.Notices = append(rs.Notices, Unread{
						Path:   "package.json",
						Reason: "mocha test runner patterns are not modeled; tests without .test./.spec. in their name may be skipped",
					})
				}
			}
		}
	}
	return rs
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
// honoring the YAML runner table and project RepoSettings (587, 588.1–588.5).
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
	// If pytest.ini / pyproject.toml / setup.cfg / tox.ini defines python_files, use it (588.3).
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
	// Mocha spec patterns from .mocharc.{json,yaml,yml} (593.1).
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
	if strings.ContainsAny(pat, "{}") || strings.HasPrefix(pat, "!") {
		return false
	}
	return strings.TrimSpace(pat) != ""
}

// matchMochaPattern matches literal paths, directory prefixes (e.g. "test/",
// "test"), and patterns containing "**" (e.g. "tests/lib/**", "tests/**/*.js").
func matchMochaPattern(pat, relSlash string) bool {
	p := strings.TrimPrefix(strings.TrimSpace(pat), "./")
	rel := strings.TrimPrefix(relSlash, "./")
	if p == "" {
		return false
	}
	if strings.HasSuffix(p, "/") {
		return strings.HasPrefix(rel, p)
	}
	if prefix, ok := strings.CutSuffix(p, "/**"); ok {
		return rel == prefix || strings.HasPrefix(rel, prefix+"/")
	}
	if prefix, rest, ok := strings.Cut(p, "/**/"); ok {
		if !strings.HasPrefix(rel, prefix+"/") {
			return false
		}
		sub := strings.TrimPrefix(rel, prefix+"/")
		base := path.Base(sub)
		if m, err := path.Match(rest, sub); err == nil && m {
			return true
		}
		if m, err := path.Match(rest, base); err == nil && m {
			return true
		}
		return false
	}
	if !strings.ContainsAny(p, "*?[") {
		return rel == p || strings.HasPrefix(rel, p+"/")
	}
	if m, err := path.Match(p, rel); err == nil && m {
		return true
	}
	return false
}
