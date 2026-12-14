package analyze

import (
	"path/filepath"
	"strings"
)

// The adapter recognizes only known read, conversion and path operations.
// Resolution uses the tracked path index and never opens the subject file.
func relativePath(v term) (string, bool) {
	if value, ok := v.stringValue(); ok {
		return value, value != "" && !filepath.IsAbs(value)
	}
	if v.kind == "path" {
		switch v.name {
		case "__file__":
			return filepath.Base(v.at.Path), true
		case "__dirname":
			return ".", true
		case "resolve", "parent":
			base, ok := relativePath(v.args[0])
			if v.name == "parent" {
				base = filepath.Dir(base)
			}
			return base, ok
		case "join":
			if v.args[0].kind == "text" {
				return "", false
			}
			base, ok := relativePath(v.args[0])
			part, valid := relativePath(v.args[1])
			return filepath.Join(base, part), ok && valid
		}
	}
	if v.kind != "call" || len(v.args) == 0 {
		return "", false
	}
	switch v.name {
	case "Path", "pathlib.Path", "path.join", "filepath.Join", "os.path.join":
		parts := make([]string, len(v.args))
		for i, a := range v.args {
			part, ok := relativePath(a)
			if !ok {
				return "", false
			}
			parts[i] = part
		}
		return filepath.Join(parts...), true
	}
	return "", false
}

func trackedRead(v term, tracked map[string]bool) (string, location) {
	for v.kind == "call" && len(v.args) > 0 {
		switch v.name {
		case "string", "str", "bytes", "String", "[]byte", "await":
			v = v.args[0]
			continue
		case "os.ReadFile", "ioutil.ReadFile", "fs.readFileSync", "readFileSync", "readFile", "fs.readFile", "std::fs::read_to_string", "fs::read_to_string", ".read_text", ".read_bytes":
			name, ok := relativePath(v.args[0])
			if !ok {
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
