package lifecycle

import (
	"path"
	"regexp"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
)

type fileRule struct {
	path       string
	convention *frameworks.Convention
}

// candidate keeps default matches for analysis when the setting is unknown.
// Their registration remains unproven.
func (p *project) candidate(file string, r provision) (match, known bool) {
	selected := p.inConvention(file, r)
	if selected == unsettled {
		return inFiles(file, r.row.Convention.Files), false
	}
	return selected == yes, true
}

// inConvention uses the same runner settings for discovery, code classification
// and fixture injection. A provider search can cross file boundaries.
func (p *project) inConvention(file string, r provision) answer {
	c := r.row.Convention
	if c.FileOption == "" {
		return settled(inFiles(file, c.Files))
	}
	key := fileRule{file, c}
	if v, ok := p.matches[key]; ok {
		return v
	}
	if p.matches == nil {
		p.matches = map[fileRule]answer{}
	}
	fallback := settled(inFiles(file, c.Files))
	files := p.Settings(r.origin.Framework)
	var result answer
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if set, sections, ok := p.settingsIn(dir, files); ok {
			here := set.selects(file, sections, c.FileOption, fallback)
			if here == unsettled || (result != unsettled && result != here) {
				result = unsettled
				break
			}
			result = here
		}
		if dir == "." || dir == "/" {
			if result == unsettled {
				result = fallback
			}
			break
		}
	}
	p.matches[key] = result
	return result
}

const globText = `(?:"[^"\\\n]*"|'[^'\n]*')`

var (
	plainGlob = regexp.MustCompile(`^[-a-zA-Z0-9_./*?]+$`)
	globList  = regexp.MustCompile(`^\[\s*(?:` + globText + `\s*,\s*)*(?:` + globText + `\s*)?\]$`)
)

func (o options) selects(file string, sections []string, name string, fallback answer) answer {
	if o.values == nil {
		return unsettled
	}
	found := false
	result := no
	for _, section := range sections {
		v, ok := o.values[section+"."+name]
		if !ok {
			continue
		}
		if found {
			return unsettled
		}
		found = true
		var patterns []string
		switch {
		case !o.toml || v.fixed:
			if strings.ContainsAny(v.text, "'\"\\#;") {
				return unsettled
			}
			patterns = strings.Fields(v.text)
		case globList.MatchString(v.text):
			patterns = o.lines([]string{section}, name)
		default:
			return unsettled
		}
		if len(patterns) > 128 {
			return unsettled
		}
		for _, pattern := range patterns {
			if len(pattern) > 512 || !plainGlob.MatchString(pattern) || path.IsAbs(pattern) || path.Clean(pattern) != pattern || strings.HasPrefix(pattern, "../") {
				if result != yes {
					result = unsettled
				}
				continue
			}
			if matchesFile(pattern, file) {
				result = yes
			}
		}
	}
	if !found {
		return fallback
	}
	return result
}

// A pattern with a directory matches a suffix of the full path. Its
// wildcards can span separators. Other patterns see only the basename.
func matchesFile(pattern, file string) bool {
	if !strings.Contains(pattern, "/") {
		return inFiles(file, []string{pattern})
	}
	// Hide separators from path.Match. NUL cannot occur in a Git path.
	flatten := func(s string) string { return strings.ReplaceAll(s, "/", "\x00") }
	matched, err := path.Match(flatten("*/"+pattern), flatten("/"+file))
	return err == nil && matched
}
