package analyze

import (
	"path/filepath"
	"strings"
)

type flow struct {
	vars    map[string]term
	helpers map[string]*unit
	active  map[string]bool
	tracked map[string]bool
	scope   string
}

func (f flow) resolve(t term) term {
	if t.kind == "id" {
		if v, ok := f.vars[t.raw]; ok && v.raw != "" {
			return v
		}
	}
	if t.kind == "call" {
		args := make([]term, len(t.args))
		for i, a := range t.args {
			args[i] = f.resolve(a)
		}
		t.args = args
	}
	return t
}
func (f flow) run(u *unit, c *candidate, via *location) {
	if f.active[u.name] || len(f.active) >= 6 || u.broken {
		c.unknown = true
		return
	}
	c.unknown = c.unknown || u.unknown
	f.active[u.name] = true
	defer delete(f.active, u.name)
	for _, e := range u.events {
		switch e.op {
		case "bind":
			if _, exists := f.vars[e.name]; exists {
				f.vars[e.name] = term{}
				continue
			}
			value := f.resolve(e.args[0])
			if value.size(4096) {
				f.vars[e.name] = value
			} else {
				c.unknown = true
			}
		case "call":
			helper := f.helpers[f.scope+"\x00"+e.name]
			if helper == nil || len(helper.params) != len(e.args) {
				c.unknown = true
				continue
			}
			child := f
			child.vars = map[string]term{}
			for i, p := range helper.params {
				child.vars[p] = f.resolve(e.args[i])
			}
			loc := e.at
			if via != nil {
				loc = *via
			}
			child.run(helper, c, &loc)
		case "check":
			c.checks++
			expanded := e
			expanded.args = nil
			for _, arg := range e.args {
				v := f.resolve(arg)
				if !v.size(4096) {
					v = arg
					c.unknown = true
				}
				expanded.args = append(expanded.args, v)
			}
			if via != nil {
				expanded.at = *via
			}
			c.observations = append(c.observations, inspect(e, expanded, f.tracked))
		}
	}
}

// Bound materialization when the same local is repeated in nested expressions.
func (t term) size(limit int) bool {
	var consume func(term) bool
	consume = func(v term) bool {
		limit -= len(v.raw) + 1
		if limit < 0 {
			return false
		}
		for _, arg := range v.args {
			if !consume(arg) {
				return false
			}
		}
		return true
	}
	return consume(t)
}

func trackedRead(v term, tracked map[string]bool) (string, location) {
	for v.kind == "call" && len(v.args) > 0 {
		switch v.name {
		case "string", "str", "bytes", "String", "[]byte", "await":
			v = v.args[0]
			continue
		case "os.ReadFile", "ioutil.ReadFile", "fs.readFileSync", "readFileSync", "readFile", "fs.readFile", "std::fs::read_to_string", "fs::read_to_string", ".read_text", ".read_bytes":
			path := v.args[0]
			if path.kind == "call" && (path.name == "Path" || path.name == "pathlib.Path") && len(path.args) == 1 {
				path = path.args[0]
			}
			name, ok := path.stringValue()
			if !ok || filepath.IsAbs(name) {
				return "", location{}
			}
			p := filepath.ToSlash(filepath.Join(filepath.Dir(v.at.Path), name))
			if !strings.HasPrefix(p, "../") && tracked[p] {
				return p, v.at
			}
		}
		break
	}
	return "", location{}
}
