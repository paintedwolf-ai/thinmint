package lifecycle

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/pelletier/go-toml/v2"
)

// options is what a configuration file says, by section and name with a dot
// between them.
type options struct {
	toml         bool
	values       map[string]option
	sections     []string
	arrayPaths   map[string]bool
	inlineTables map[string]inlineTable
}

// maxInlineTableBytes bounds inline TOML table decoding per assignment; larger
// inline tables stay opaque and fail closed if they sit at or above a runner section.
const maxInlineTableBytes = 16 << 10

type inlineTable struct {
	entries map[string]any
	opaque  bool
}

type option struct {
	text  string // as written, or the value if it is constant
	fixed bool
}

var (
	tomlText = regexp.MustCompile(`^(?:"([^"\\]*)"|'([^']*)')\s*(?:#.*)?$`)
	remark   = regexp.MustCompile(`(?:^|\s)[#;].*$`)
)

func writeTOMLSegment(b *strings.Builder, s string) {
	b.WriteString(strconv.Itoa(len(s)))
	b.WriteByte(':')
	b.WriteString(s)
	b.WriteByte(';')
}

func tomlPathKey(segs []string) string {
	var b strings.Builder
	for _, s := range segs {
		writeTOMLSegment(&b, s)
	}
	return b.String()
}

func (o options) hasArrayPrefix(segs []string) bool {
	if len(o.arrayPaths) == 0 {
		return false
	}
	var b strings.Builder
	for _, s := range segs {
		writeTOMLSegment(&b, s)
		if o.arrayPaths[b.String()] {
			return true
		}
	}
	return false
}

func (o options) sectionKey(section string) string {
	if o.toml {
		return tomlPathKey(strings.Split(section, "."))
	}
	return section
}

func (o options) optionKey(section, name string) string {
	if o.toml {
		return tomlPathKey(append(strings.Split(section, "."), name))
	}
	return section + "." + name
}

// isRunnerOptionKey checks exact membership of key as an active option
// (addopts or opts) directly under one of sections, excluding nested
// subsections and metadata keys.
func (o options) isRunnerOptionKey(key string, sections []string) (isAddopts, ok bool) {
	for _, s := range sections {
		if key == o.optionKey(s, "addopts") {
			return true, true
		}
		if key == o.optionKey(s, "opts") {
			return false, true
		}
	}
	return false, false
}

// readOptions reads a TOML or INI file. It is false if a line fits neither form.
func readOptions(name string, data []byte) (options, bool) {
	out := options{values: map[string]option{}, toml: path.Ext(name) == ".toml"}
	section := ""
	var sectionPath []string
	inArray := false
	ok := syntax.ReadSettings(data, out.toml, func(s syntax.Setting) {
		if s.Heading != "" {
			if out.toml {
				sectionPath = slices.Clone(s.Path)
				if strings.HasPrefix(s.Heading, "[[") {
					inArray = true
					if out.arrayPaths == nil {
						out.arrayPaths = map[string]bool{}
					}
					out.arrayPaths[tomlPathKey(sectionPath)] = true
					return
				}
				inArray = out.hasArrayPrefix(sectionPath)
				if inArray {
					return
				}
				out.sections = append(out.sections, tomlPathKey(sectionPath))
				return
			}
			inArray = false
			section = strings.Trim(s.Heading, "[]")
			out.sections = append(out.sections, section)
			return
		}
		if inArray {
			return
		}
		key, value := s.Key, s.Value
		read := option{strings.TrimSpace(remark.ReplaceAllString(value, "")), true}
		if out.toml {
			read = option{text: value}
			if m := tomlText.FindStringSubmatch(value); m != nil {
				read = option{m[1] + m[2], true}
			}
		}
		if strings.Contains(value, "\n") {
			read = option{text: value}
		}
		if out.toml {
			full := append(slices.Clone(sectionPath), s.Path...)
			pathKey := tomlPathKey(full)
			out.values[pathKey] = read
			if raw := strings.TrimSpace(value); strings.HasPrefix(raw, "{") {
				if out.inlineTables == nil {
					out.inlineTables = map[string]inlineTable{}
				}
				out.inlineTables[pathKey] = parseInlineTable(raw)
			}
			return
		}
		out.values[strings.TrimPrefix(section+"."+key, ".")] = read
	})
	return out, ok
}

func (o options) has(section string) bool {
	secKey := o.sectionKey(section)
	if slices.Contains(o.sections, secKey) {
		return true
	}
	prefix := secKey
	if !o.toml {
		prefix += "."
	}
	for name := range o.values {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func (o options) lookup(sections []string, name string) (option, bool) {
	for _, section := range sections {
		if v, ok := o.values[o.optionKey(section, name)]; ok {
			return v, true
		}
	}
	return option{}, false
}

// given says whether the settings of a runner put a mark on every async test of a
// file. The nearest directory with a file that counts decides. alone is false if a
// directory further out would decide otherwise.
func (p *project) given(file, framework string, by *frameworks.MarkSetting) (is answer, alone bool) {
	is, alone = no, true
	decided := false
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if here, counts := p.givenIn(dir, p.Settings(framework), by); counts && !decided {
			is, decided = here, true
		} else if counts && here != is {
			alone = false
		}
		if dir == "." || dir == "/" {
			return is, alone
		}
	}
}

func (p *project) givenIn(dir string, files []frameworks.SettingsFile, by *frameworks.MarkSetting) (is answer, counts bool) {
	set, sections, counts := p.settingsIn(dir, files)
	switch {
	case !counts:
		return no, false
	case set.values == nil:
		return unsettled, true
	}
	if override := by.Override; override != nil {
		if v, ok := set.lookup(sections, override.Arguments); ok {
			args, known := set.arguments(v)
			if !known {
				return unsettled, true
			}
			if here, found := flagValue(args, override.Flag, by.Value); found {
				return here, true
			}
		}
	}
	v, found := set.lookup(sections, by.Option)
	if found && !v.fixed {
		return unsettled, true
	}
	return settled(found && v.text == by.Value), true
}

func (o options) hasArray(sections []string) bool {
	return o.toml && len(o.arrayPaths) > 0 && slices.ContainsFunc(sections, func(section string) bool {
		return o.hasArrayPrefix(strings.Split(section, "."))
	})
}

func parseInlineTable(raw string) inlineTable {
	if len(raw) > maxInlineTableBytes {
		return inlineTable{opaque: true}
	}
	var doc map[string]any
	if err := toml.Unmarshal([]byte("v = "+raw), &doc); err != nil {
		return inlineTable{opaque: true}
	}
	entries, ok := doc["v"].(map[string]any)
	if !ok {
		return inlineTable{opaque: true}
	}
	return inlineTable{entries: entries}
}

func (it inlineTable) touches(rest []string) bool {
	if len(rest) == 0 || it.opaque {
		return true
	}
	var cur any = it.entries
	for _, seg := range rest {
		m, ok := cur.(map[string]any)
		if !ok {
			return false
		}
		next, ok := m[seg]
		if !ok {
			return false
		}
		cur = next
	}
	return true
}

func (o options) hasInlineSection(sections []string) bool {
	if !o.toml || len(o.inlineTables) == 0 {
		return false
	}
	for _, section := range sections {
		segs := strings.Split(section, ".")
		for i := 1; i <= len(segs); i++ {
			if it, ok := o.inlineTables[tomlPathKey(segs[:i])]; ok && it.touches(segs[i:]) {
				return true
			}
		}
	}
	return false
}

// settingsIn reads the first file of a directory that counts, with the sections
// that hold the options. A file that cannot be read has no values.
func (p *project) settingsIn(dir string, files []frameworks.SettingsFile) (set options, sections []string, counts bool) {
	for _, f := range files {
		name := path.Join(dir, f.File)
		set, ok := p.scan.settings[name]
		if !ok {
			continue
		}
		if set.values == nil || set.hasArray(f.Sections) || set.hasInlineSection(f.Sections) {
			return options{}, nil, true
		}
		if !f.Needed || slices.ContainsFunc(f.Sections, set.has) {
			return set, f.Sections, true
		}
	}
	return options{}, nil, false
}

// UnreadSettings lists the configuration files of a runner whose form is not
// understood. What they may set stays unknown.
func (s *Scan) UnreadSettings() []string {
	var out []string
	for name, set := range s.settings {
		if set.values == nil && s.support[name] != nil {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// listText is a text in a TOML list, or a remark, whose quotes are none.
var listText = regexp.MustCompile(`"((?:[^"\\\n]|\\.)*)"|'([^'\n]*)'|#[^\n]*`)

// lines reads an option that holds one entry to a line, or a TOML list of them.
func (o options) lines(sections []string, name string) []string {
	for _, s := range sections {
		v, ok := o.values[o.optionKey(s, name)]
		switch {
		case !ok:
			continue
		case !strings.HasPrefix(v.text, "["):
			return strings.Split(strings.Trim(v.text, `"'`), "\n")
		}
		var out []string
		for _, m := range listText.FindAllStringSubmatch(v.text, -1) {
			out = append(out, m[1]+m[2])
		}
		return out
	}
	return nil
}
