package graph

import (
	"path/filepath"
	"slices"
	"strings"
)

// The adapter recognizes only known read, conversion and path operations.
// Resolution uses the tracked path index and never opens the subject file.
func pathPart(v *Value, budget *int, readDir string) (string, bool) {
	*budget--
	if *budget < 0 {
		return "", false
	}
	if v == nil || v.Unknown {
		return "", false
	}
	if value, ok := v.StringValue(); ok {
		return value, value != "" && !filepath.IsAbs(value)
	}
	if v.Kind == "id" && len(v.Args) == 1 {
		return pathPart(v.Args[0], budget, readDir)
	}
	ad := adapterForPath(v.Path)
	if v.Kind == "path" || v.Kind == "member" && v.Name == "parent" && ad != nil && ad.hasPathParent {
		switch v.Name {
		case "alternatives":
			if len(v.Args) != 2 {
				return "", false
			}
			a, ok := pathPart(v.Args[0], budget, readDir)
			b, valid := pathPart(v.Args[1], budget, readDir)
			return a, ok && valid && a == b
		case "node.resolve":
			if len(v.Args) != 1 || v.Args[0].Kind != "path" {
				return "", false
			}
			return pathPart(v.Args[0], budget, readDir)
		case "node.dirname", "node.fileURLToPath":
			if len(v.Args) != 1 {
				return "", false
			}
			path, ok := pathPart(v.Args[0], budget, readDir)
			if v.Name == "node.dirname" {
				path = filepath.Dir(path)
			}
			return path, ok
		case "node.join":
			if len(v.Args) == 0 {
				return "", false
			}
			var parts []string
			for _, arg := range v.Args {
				part, ok := pathPart(arg, budget, readDir)
				if !ok {
					return "", false
				}
				parts = append(parts, part)
			}
			return filepath.Join(parts...), true
		case "__file__":
			path, err := filepath.Rel(readDir, v.Span.Path)
			return path, err == nil
		case "__dirname":
			path, err := filepath.Rel(readDir, filepath.Dir(v.Span.Path))
			return path, err == nil
		case "resolve", "parent":
			if len(v.Args) != 1 {
				return "", false
			}
			base, ok := pathPart(v.Args[0], budget, readDir)
			if v.Name == "parent" {
				base = filepath.Dir(base)
			}
			return base, ok
		case "join":
			if len(v.Args) != 2 || v.Args[0].Kind == "text" {
				return "", false
			}
			base, ok := pathPart(v.Args[0], budget, readDir)
			part, valid := pathPart(v.Args[1], budget, readDir)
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
			part, ok := pathPart(a, budget, readDir)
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
	if v.Kind == "call" && len(v.Args) > 0 {
		switch v.Name {
		case "os.ReadFile", "ioutil.ReadFile", "fs.readFileSync", "readFileSync", "readFile", "fs.readFile", "std::fs::read_to_string", "fs::read_to_string", ".read_text", ".read_bytes":
			budget := 128
			name, ok := pathPart(v.Args[0], &budget, filepath.Dir(v.Span.Path))
			if !ok {
				return "", Span{}
			}
			p := filepath.ToSlash(filepath.Join(filepath.Dir(v.Span.Path), name))
			if !strings.HasPrefix(p, "../") && tracked[p] {
				return p, v.Span
			}
		}
	}
	return "", Span{}
}

func propagateReads(v *Value) {
	if len(v.Reads) == 0 && len(v.Args) > 0 && !v.Unknown {
		switch v.Kind {
		case "call":
			switch v.Name {
			case "string", "str", "bytes", "String", "[]byte", "await", "?", ".encode", ".decode", "strings.TrimSpace", "strings.ToLower", "strings.ToUpper", "bytes.TrimSpace", ".strip", ".lower", ".upper", ".casefold", ".to_lowercase", ".to_uppercase", ".unwrap", ".expect", ".slice", ".substring", ".substr", ".trim", ".trimStart", ".trimEnd", ".toLowerCase", ".toUpperCase", ".match", ".matchAll", ".split", ".join", ".regexpExec":
				v.Reads = v.Args[0].Reads
			}
		case "expression":
			if v.Name == "+" && len(v.Args) == 2 && len(v.Args[0].Reads) > 0 && len(v.Args[1].Reads) > 0 {
				v.Reads = mergeReads(v.Args[0].Reads, v.Args[1].Reads)
			}
			if v.Name == "slice" || v.Name == "index" && textIndex(v.Args) || v.Name == "??" && emptyFallback(v.Args) {
				v.Reads = v.Args[0].Reads
			}
		}
	}
	if len(v.Reads) > 0 {
		v.Tracked = v.Reads[0].Source
	}
}

// A nullish fallback to empty text or an empty array adds no new text.
func emptyFallback(args []*Value) bool {
	if len(args) != 2 {
		return false
	}
	value, ok := args[1].StringValue()
	return ok && value == "" || args[1].Kind == "collection" && args[1].Raw == "[]"
}

func textIndex(args []*Value) bool {
	if len(args) != 2 {
		return false
	}
	i := args[1]
	if i.Kind == "number" {
		return true
	}
	if i.Kind != "expression" || i.Name != "-" || len(i.Args) != 2 || i.Args[1].Kind != "number" {
		return false
	}
	base := i.Args[0]
	return base.Kind == "member" && base.Name == "length" && len(base.Args) == 1 && base.Args[0] == args[0]
}

// Bound converging paths and never alias an earlier value's read set.
func mergeReads(left, right []Read) []Read {
	out := slices.Clone(left)
	for _, r := range right {
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
		if len(out) > 64 {
			return nil
		}
	}
	return out
}
