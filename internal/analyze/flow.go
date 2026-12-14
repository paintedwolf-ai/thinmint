package analyze

import (
	"path/filepath"
	"regexp"
	"strings"
)

var (
	word         = regexp.MustCompile(`[A-Za-z_]\w*`)
	literal      = regexp.MustCompile("\x22(?:\\\\.|[^\x22\\\\])*\x22|'(?:\\\\.|[^'\\\\])*'|\x60[^\x60]*\x60")
	callName     = regexp.MustCompile(`\b([A-Za-z_]\w*(?:(?:\.|::)[A-Za-z_]\w*)*)\s*\(`)
	completeCall = regexp.MustCompile(`(?s)^([A-Za-z_]\w*)\((.*)\)$`)
	read         = regexp.MustCompile(`\b(?:ReadFile|readFileSync|readFile|read_text|read_bytes|read_to_string|open|include_str!)\s*\(`)
	sourcePath   = regexp.MustCompile(`\.(?:go|py|[cm]?[jt]sx?|rs|sh|css|java|c|cpp)$`)
	writes       = regexp.MustCompile(`\b(?:WriteFile|writeFileSync|writeFile|write_text|write_bytes|TempDir|tempdir|mkdtemp|tmp_path|tmpdir|NamedTemporaryFile)\b`)
)

type flow struct {
	vars    map[string]string
	mocks   map[string]string
	helpers map[string]*unit
	active  map[string]bool
	tracked map[string]bool
	scope   string
}

func (f flow) helper(name string) *unit { return f.helpers[f.scope+"\x00"+name] }
func (f flow) expand(v string) string {
	if len(v) > 4096 {
		return v[:4096]
	}
	// Preserve quoted text and member names. Bindings already contain their inputs.
	var b strings.Builder
	last := 0
	for _, ix := range tokens.FindAllStringIndex(v, -1) {
		i, j := ix[0], ix[1]
		k := v[i:j]
		if sub, ok := f.vars[k]; ok && (i == 0 || v[i-1] != '.') && len(sub)+b.Len() < 4096 {
			b.WriteString(v[last:i])
			b.WriteString(sub)
			last = j
		}
	}
	b.WriteString(v[last:])
	return b.String()
}

var tokens = regexp.MustCompile(literal.String() + "|" + word.String())

func (f flow) bind(name, value string) {
	v := f.expand(value)
	if m := completeCall.FindStringSubmatch(v); m != nil {
		if h := f.helper(m[1]); h != nil && len(h.events) > 0 {
			args := splitArgs(m[2])
			if len(args) == len(h.params) {
				sub := flow{vars: map[string]string{}}
				for i, k := range h.params {
					sub.vars[k] = args[i]
				}
				var ret string
				for _, e := range h.events {
					if e.op == "bind" {
						sub.vars[e.name] = sub.expand(e.args[0])
					}
					if e.op == "return" {
						if ret != "" {
							ret = ""
							break
						}
						ret = sub.expand(e.args[0])
					}
				}
				if ret != "" {
					v = ret
				}
			}
		}
	}
	if len(v) > 4096 {
		v = v[:4096]
	}
	f.vars[name] = v
}
func (f flow) sourceFile(path, v string) string {
	if !read.MatchString(v) || writes.MatchString(v) {
		return ""
	}
	var parts []string
	for _, l := range literal.FindAllString(v, -1) {
		p := trim(l)
		parts = append(parts, p)
		if !sourcePath.MatchString(p) {
			continue
		}
		for _, c := range []string{filepath.Join(filepath.Dir(path), filepath.Join(parts...)), filepath.Clean(p), filepath.Join(filepath.Dir(path), p)} {
			if f.tracked[filepath.ToSlash(c)] {
				return c
			}
		}
	}
	return ""
}
func (f flow) run(u *unit, c *candidate, via *location) {
	if f.active[u.name] || len(f.active) >= 5 || c.checks > 500 {
		return
	}
	f.active[u.name] = true
	defer delete(f.active, u.name)
	for _, e := range u.events {
		switch e.op {
		case "bind":
			f.bind(e.name, e.args[0])
		case "mock":
			if len(e.args) > 0 {
				f.mocks[e.name] = f.expand(e.args[0])
			}
		case "call":
			h := f.helper(e.name)
			if h == nil || h.broken || len(h.params) != len(e.args) {
				continue
			}
			sub := f
			sub.vars = map[string]string{}
			for i, p := range h.params {
				sub.vars[p] = f.expand(e.args[i])
			}
			at := e.at
			if via != nil {
				at = *via
			}
			sub.run(h, c, &at)
		case "check":
			if len(e.args) == 0 {
				continue
			}
			c.checks++
			a := inspect(f, e)
			if via != nil {
				a.at = *via
				a.detail += " Helper at " + where(e.at) + "."
			}
			c.observations = append(c.observations, a)
		}
	}
}
