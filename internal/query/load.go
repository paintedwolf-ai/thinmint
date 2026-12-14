package query

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
	"go.yaml.in/yaml/v4/plugin/loaderlimits"
)

const maxFile = 1 << 20
const maxBundle = 8 << 20
const maxModules = 128

func supported(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".json", ".yaml", ".yml":
		return true
	}
	return false
}

// Load reads only explicitly selected regular files, without descending into subdirectories.
func Load(path string) ([]Source, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	names := []string{path}
	if info.IsDir() {
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		names = nil
		for _, e := range entries {
			if e.Type()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("symlink in rule bundle: %s", e.Name())
			}
			if !e.IsDir() && supported(e.Name()) {
				names = append(names, filepath.Join(path, e.Name()))
			}
		}
	}
	if len(names) == 0 || len(names) > maxModules {
		return nil, errors.New("bundle needs 1 to 128 modules")
	}
	total := 0
	var out []Source
	for _, name := range names {
		info, err := os.Lstat(name)
		if err != nil {
			return nil, err
		}
		if !supported(name) || !info.Mode().IsRegular() || info.Size() > maxFile {
			return nil, fmt.Errorf("%s: expected regular .json, .yaml or .yml module up to 1 MiB", name)
		}
		f, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		after, err := f.Stat()
		if err != nil || !os.SameFile(info, after) {
			f.Close()
			return nil, fmt.Errorf("%s: module changed while loading", name)
		}
		data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
		f.Close()
		if err != nil {
			return nil, err
		}
		total += len(data)
		if len(data) > maxFile || total > maxBundle {
			return nil, fmt.Errorf("%s: module or bundle too large", name)
		}
		out = append(out, Source{name, data})
	}
	return out, nil
}

// Both decoders produce the same lossless syntax with source positions.
type syntax struct {
	Span
	object map[string]*syntax
	list   []*syntax
	scalar any
}

func (s *syntax) plain() any {
	if s.object != nil {
		m := map[string]any{}
		for k, v := range s.object {
			m[k] = v.plain()
		}
		return m
	}
	if s.list != nil {
		v := make([]any, len(s.list))
		for i, x := range s.list {
			v[i] = x.plain()
		}
		return v
	}
	return s.scalar
}

type issue struct {
	Span
	msg string
}

func (s *syntax) fail(format string, args ...any) { panic(issue{s.Span, fmt.Sprintf(format, args...)}) }
func (s *syntax) put(key string, v *syntax) {
	if s.object[key] != nil {
		v.fail("duplicate key %q", key)
	}
	s.object[key] = v
}

// A timestamp with a lowercase timezone is not resolved by every YAML
// decoder. Make the scalar profile independent of that resolution choice.
var timestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}([Tt ]+[0-9]{1,2}:[0-9]{2}:[0-9]{2}([.][0-9]+)?([ ]*([Zz]|[+-][0-9]{1,2}(:[0-9]{2})?))?)?$`)

var decimal = regexp.MustCompile("^(0|[1-9][0-9]*)$")

func (s *syntax) count(value string) {
	n, err := strconv.ParseUint(value, 10, 31)
	if err != nil || !decimal.MatchString(value) {
		s.fail("expected unsigned 31-bit count")
	}
	s.scalar = int(n)
}
func (s *syntax) text(value string) {
	if len(value) > 16384 || strings.Contains(value, "${") {
		s.fail("oversized or interpolated scalar")
	}
	s.scalar = value
}

type reader struct {
	Source
	nodes             int
	offset, line, col int
	d                 *json.Decoder
}

func (r *reader) at(line, col, depth int) *syntax {
	s := &syntax{Span: Span{r.Name, line, col}}
	r.nodes++
	if depth > 32 || r.nodes > 50000 {
		s.fail("document exceeds depth or node budget")
	}
	return s
}
func (r *reader) parse() *syntax {
	pos := r.at(1, 1, 0)
	if !utf8.Valid(r.Data) || len(r.Data) > maxFile || !supported(r.Name) {
		pos.fail("invalid module encoding, extension or size")
	}
	if strings.ToLower(filepath.Ext(r.Name)) == ".json" {
		r.line, r.col = 1, 1
		r.d = json.NewDecoder(bytes.NewReader(r.Data))
		r.d.UseNumber()
		root := r.jsonNode(1)
		if _, err := r.d.Token(); err != io.EOF {
			r.jsonPos(0).fail("trailing JSON input")
		}
		return root
	}
	for i, line := range bytes.Split(r.Data, []byte("\n")) {
		if bytes.HasPrefix(bytes.TrimPrefix(line, []byte("\xef\xbb\xbf")), []byte("%")) {
			r.at(i+1, 1, 0).fail("YAML directives are forbidden")
		}
	}
	loader, err := yaml.NewLoader(bytes.NewReader(r.Data), yaml.WithPlugin(loaderlimits.New(loaderlimits.DepthValue(32))))
	if err != nil {
		pos.fail("%v", err)
	}
	var doc yaml.Node
	if err = loader.Load(&doc); err != nil || len(doc.Content) != 1 {
		pos.fail("invalid YAML: %v", err)
	}
	if loader.Load(&yaml.Node{}) != io.EOF {
		pos.fail("expected exactly one YAML document")
	}
	return r.yamlNode(doc.Content[0], 1)
}
func (r *reader) yamlNode(n *yaml.Node, depth int) *syntax {
	s := r.at(n.Line, n.Column, depth)
	if n.Anchor != "" || n.Tag == "!" || n.Kind == yaml.AliasNode || n.Style&yaml.TaggedStyle != 0 {
		s.fail("anchors, aliases and tags are forbidden")
	}
	switch n.Kind {
	case yaml.MappingNode:
		s.object = map[string]*syntax{}
		for i := 0; i < len(n.Content); i += 2 {
			k := r.yamlNode(n.Content[i], depth+1)
			key, ok := k.scalar.(string)
			if !ok || key == "<<" {
				k.fail("expected string key, no merge keys")
			}
			s.put(key, r.yamlNode(n.Content[i+1], depth+1))
		}
	case yaml.SequenceNode:
		s.list = []*syntax{}
		for _, v := range n.Content {
			s.list = append(s.list, r.yamlNode(v, depth+1))
		}
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!str":
			if n.Style == 0 {
				if timestamp.MatchString(n.Value) {
					s.fail("quote timestamps")
				}
				switch strings.ToLower(n.Value) {
				case "yes", "no", "y", "n", "on", "off":
					s.fail("quote ambiguous text")
				}
			}
			s.text(n.Value)
		case "!!int":
			s.count(n.Value)
		case "!!bool":
			if n.Value != "true" && n.Value != "false" {
				s.fail("expected lowercase boolean")
			}
			s.scalar = n.Value == "true"
		default:
			s.fail("unsupported YAML scalar type %s", n.ShortTag())
		}
	default:
		s.fail("unsupported YAML node")
	}
	return s
}

func (r *reader) jsonPos(depth int) *syntax {
	i := int(r.d.InputOffset())
	for i < len(r.Data) && strings.ContainsRune(" \r\n\t,:", rune(r.Data[i])) {
		i++
	}
	// Decoder offsets are monotone. Do not rescan a minified JSON line per token.
	for r.offset < i {
		ch, size := utf8.DecodeRune(r.Data[r.offset:])
		r.offset += size
		if ch == '\n' {
			r.line++
			r.col = 1
		} else {
			r.col++
		}
	}
	return r.at(r.line, r.col, depth)
}

// encoding/json would otherwise replace an unpaired UTF-16 surrogate with U+FFFD.
func validPairs(raw []byte) bool {
	high := false
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			if high {
				return false
			}
			continue
		}
		i++
		if i >= len(raw) || raw[i] != 'u' {
			if high {
				return false
			}
			continue
		}
		if i+4 >= len(raw) {
			return false
		}
		n, err := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		if (n >= 0xdc00 && n <= 0xdfff) != high {
			return false
		}
		high = n >= 0xd800 && n <= 0xdbff
		i += 4
	}
	return !high
}
func (r *reader) jsonNode(depth int) *syntax {
	s := r.jsonPos(depth)
	begin := r.d.InputOffset()
	t, err := r.d.Token()
	if err != nil {
		s.fail("invalid JSON: %v", err)
	}
	switch v := t.(type) {
	case json.Delim:
		switch v {
		case '{':
			s.object = map[string]*syntax{}
			for r.d.More() {
				k := r.jsonNode(depth + 1)
				key, ok := k.scalar.(string)
				if !ok {
					k.fail("expected string key")
				}
				value := r.jsonNode(depth + 1)
				s.put(key, value)
			}
		case '[':
			s.list = []*syntax{}
			for r.d.More() {
				s.list = append(s.list, r.jsonNode(depth+1))
			}
		default:
			s.fail("unexpected delimiter")
		}
		if _, err = r.d.Token(); err != nil {
			s.fail("invalid JSON: %v", err)
		}
	case string:
		if strings.ContainsRune(v, utf8.RuneError) && !validPairs(r.Data[begin:r.d.InputOffset()]) {
			s.fail("unpaired surrogate")
		}
		s.text(v)
	case json.Number:
		s.count(string(v))
	case bool:
		s.scalar = v
	default:
		s.fail("unsupported JSON token")
	}
	return s
}
