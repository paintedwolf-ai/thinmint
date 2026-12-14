package graph

import (
	"path/filepath"
	"strings"
)

// The adapter recognizes only known read, conversion and path operations.
// Resolution uses the tracked path index and never opens the subject file.
func relativePath(v *Value) (string, bool) {
	if v == nil || v.Unknown {
		return "", false
	}
	if value, ok := v.StringValue(); ok {
		return value, value != "" && !filepath.IsAbs(value)
	}
	if v.Kind == "path" {
		switch v.Name {
		case "__file__":
			return filepath.Base(v.Span.Path), true
		case "__dirname":
			return ".", true
		case "resolve", "parent":
			if len(v.Args) != 1 {
				return "", false
			}
			base, ok := relativePath(v.Args[0])
			if v.Name == "parent" {
				base = filepath.Dir(base)
			}
			return base, ok
		case "join":
			if len(v.Args) != 2 || v.Args[0].Kind == "text" {
				return "", false
			}
			base, ok := relativePath(v.Args[0])
			part, valid := relativePath(v.Args[1])
			return filepath.Join(base, part), ok && valid
		}
	}
	if v.Kind != "call" || len(v.Args) == 0 {
		return "", false
	}
	switch v.Name {
	case "Path", "pathlib.Path", "path.join", "filepath.Join", "os.path.join":
		parts := make([]string, len(v.Args))
		for i, a := range v.Args {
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

func trackedRead(v *Value, tracked map[string]bool) (string, Span) {
	for v.Kind == "call" && len(v.Args) > 0 {
		switch v.Name {
		case "string", "str", "bytes", "String", "[]byte", "await":
			v = v.Args[0]
			continue
		case "os.ReadFile", "ioutil.ReadFile", "fs.readFileSync", "readFileSync", "readFile", "fs.readFile", "std::fs::read_to_string", "fs::read_to_string", ".read_text", ".read_bytes":
			name, ok := relativePath(v.Args[0])
			if !ok {
				return "", Span{}
			}
			p := filepath.ToSlash(filepath.Join(filepath.Dir(v.Span.Path), name))
			if !strings.HasPrefix(p, "../") && tracked[p] {
				return p, v.Span
			}
		}
		break
	}
	return "", Span{}
}
