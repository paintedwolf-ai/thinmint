package lifecycle

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// options is what a configuration file says, by section and name with a dot
// between them.
type options struct {
	toml     bool
	values   map[string]option
	sections []string
}

type option struct {
	text  string // as written, or the value if it is constant
	fixed bool
}

var (
	tomlText = regexp.MustCompile(`^(?:"([^"\\]*)"|'([^']*)')\s*(?:#.*)?$`)
	remark   = regexp.MustCompile(`(?:^|\s)[#;].*$`)
	quotes   = strings.NewReplacer(`"`, "", `'`, "", " ", "")
)

// readOptions reads a TOML or INI file. It is false if a line fits neither form.
func readOptions(name string, data []byte) (options, bool) {
	out := options{values: map[string]option{}, toml: path.Ext(name) == ".toml"}
	section := ""
	ok := syntax.ReadSettings(data, out.toml, func(s syntax.Setting) {
		if s.Heading != "" {
			section = strings.Trim(s.Heading, "[]")
			if out.toml {
				section = quotes.Replace(section)
			}
			out.sections = append(out.sections, section)
			return
		}
		key, value := s.Key, s.Value
		read := option{strings.TrimSpace(remark.ReplaceAllString(value, "")), true}
		if out.toml {
			key, read = quotes.Replace(key), option{text: value}
			if m := tomlText.FindStringSubmatch(value); m != nil {
				read = option{m[1] + m[2], true}
			}
		}
		if strings.Contains(value, "\n") {
			read = option{text: value}
		}
		out.values[strings.TrimPrefix(section+"."+key, ".")] = read
	})
	return out, ok
}

func (o options) has(section string) bool {
	if slices.Contains(o.sections, section) {
		return true
	}
	for name := range o.values {
		if strings.HasPrefix(name, section+".") {
			return true
		}
	}
	return false
}

func (o options) lookup(sections []string, name string) (option, bool) {
	for _, section := range sections {
		if v, ok := o.values[section+"."+name]; ok {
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

// settingsIn reads the first file of a directory that counts, with the sections
// that hold the options. A file that cannot be read has no values.
func (p *project) settingsIn(dir string, files []frameworks.SettingsFile) (set options, sections []string, counts bool) {
	for _, f := range files {
		name := path.Join(dir, f.File)
		set, ok := p.scan.settings[name]
		if !ok {
			continue
		}
		if set.values == nil {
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
		v, ok := o.values[s+"."+name]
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
