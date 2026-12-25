package lifecycle

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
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
	heading        = regexp.MustCompile(`^\[+([^\[\]]+)\]+\s*(?:[#;].*)?$`)
	tomlAssignment = regexp.MustCompile(`^(?:[^="'#]|"(?:[^"\\]|\\.)*"|'[^']*')+=`)
	tomlText       = regexp.MustCompile(`^(?:"([^"\\]*)"|'([^']*)')\s*(?:#.*)?$`)
	remark         = regexp.MustCompile(`(?:^|\s)[#;].*$`)
	quotes         = strings.NewReplacer(`"`, "", `'`, "", " ", "")
)

// readOptions reads a TOML or INI file. It is false if a line fits neither form.
func readOptions(name string, data []byte) (options, bool) {
	out := options{values: map[string]option{}, toml: path.Ext(name) == ".toml"}
	if !utf8.Valid(data) {
		return out, false
	}
	toml, section, last := out.toml, "", ""
	for _, line := range strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
		text := strings.TrimSpace(line)
		if last != "" && continues(out.values[last].text, line, toml) {
			out.values[last] = option{text: out.values[last].text + "\n" + text}
			continue
		}
		if text == "" || text[0] == '#' || text[0] == ';' && !toml {
			continue
		}
		if m := heading.FindStringSubmatch(text); m != nil {
			section, last = m[1], ""
			if toml {
				section = quotes.Replace(section)
			}
			out.sections = append(out.sections, section)
			continue
		}
		at := strings.IndexByte(text, '=')
		if toml {
			// A quoted key may contain '=', and values may have more.
			at = len(tomlAssignment.FindString(text)) - 1
		} else if colon := strings.IndexByte(text, ':'); colon >= 0 && (at < 0 || colon < at) {
			at = colon
		}
		if at <= 0 {
			return out, false
		}
		key, value := strings.TrimSpace(text[:at]), strings.TrimSpace(text[at+1:])
		read := option{strings.TrimSpace(remark.ReplaceAllString(value, "")), true}
		if toml {
			key, read = quotes.Replace(key), option{text: value}
			if m := tomlText.FindStringSubmatch(value); m != nil {
				read = option{m[1] + m[2], true}
			}
		}
		last = strings.TrimPrefix(section+"."+key, ".")
		out.values[last] = read
	}
	return out, true
}

// continues reports whether a line belongs to the value before it: in TOML while
// a list or a long text is open, and else if it is indented.
func continues(value, line string, toml bool) bool {
	if !toml {
		return strings.TrimSpace(line) != "" && (line[0] == ' ' || line[0] == '\t')
	}
	for _, long := range []string{`"""`, `'''`} {
		if strings.HasPrefix(value, long) {
			return strings.Count(value, long) < 2
		}
	}
	return strings.HasPrefix(value, "[") && strings.Count(value, "[") > strings.Count(value, "]")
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

// sets says whether the sections give an option this value. An option that starts
// with a dash stands in the text of another one, and the last one counts.
func (o options) sets(sections []string, name, value string) (is answer, found bool) {
	if !strings.HasPrefix(name, "-") {
		for _, s := range sections {
			if v, ok := o.values[s+"."+name]; ok {
				if !v.fixed {
					return unsettled, true
				}
				return settled(v.text == value), true
			}
		}
		return no, false
	}
	form := regexp.MustCompile(`(?:^|[\s"',\[])` + regexp.QuoteMeta(name) + `(?:=|["']?[\s,]+["']?|$)([\w-]*)`)
	for _, s := range sections {
		for key, v := range o.values {
			if !strings.HasPrefix(key, s+".") {
				continue
			}
			for _, m := range form.FindAllStringSubmatch(v.text, -1) {
				is, found = settled(m[1] == value), true
				if m[1] == "" {
					is = unsettled
				}
			}
		}
	}
	return is, found
}

// given says whether the settings of a runner put a mark on every async test of a
// file. The nearest directory with a file that counts decides. alone is false if a
// directory further out would decide otherwise.
func (p *project) given(file, framework string, by map[string]string) (is answer, alone bool) {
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

func (p *project) givenIn(dir string, files []frameworks.SettingsFile, by map[string]string) (is answer, counts bool) {
	set, sections, counts := p.settingsIn(dir, files)
	switch {
	case !counts:
		return no, false
	case set.values == nil:
		return unsettled, true
	}
	var plain answer = no
	for option, value := range by {
		switch here, found := set.sets(sections, option, value); {
		case found && strings.HasPrefix(option, "-"):
			return here, true // the command line wins over the file
		case found:
			plain = here
		}
	}
	return plain, true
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
