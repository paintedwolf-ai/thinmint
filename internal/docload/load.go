// Package docload reads and decodes neutral YAML and JSON document bundles
// with source locations and resource limits. Policy and framework validation
// live in their owning packages.
package docload

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
	"go.yaml.in/yaml/v4/plugin/loaderlimits"
)

// Span locates a decoded node in its source file (1-based line and column).
type Span struct {
	File   string
	Line   int
	Column int
}

// Source holds one raw YAML or JSON module.
type Source struct {
	Name string
	Data []byte
}

// Limits bounds bundle and document size during loading and decoding.
type Limits struct {
	MaxFile    int
	MaxBundle  int
	MaxModules int
	MaxDepth   int
	MaxNodes   int
}

// DefaultLimits returns the standard resource bounds for trusted bundles.
func DefaultLimits() Limits {
	return Limits{
		MaxFile:    1 << 20,
		MaxBundle:  8 << 20,
		MaxModules: 128,
		MaxDepth:   32,
		MaxNodes:   50000,
	}
}

// Error reports a source-located loading or decoding failure.
type Error struct {
	Span
	Message string
}

func (e Error) Error() string {
	return fmt.Sprintf("%s:%d:%d: %s", e.File, e.Line, e.Column, e.Message)
}

// Node is a lossless YAML/JSON syntax node with its source span.
type Node struct {
	Span
	Object map[string]*Node
	List   []*Node
	Scalar any
}

func (n *Node) Errorf(format string, args ...any) error {
	return Error{Span: n.Span, Message: fmt.Sprintf(format, args...)}
}

func (n *Node) IsObject() bool { return n != nil && n.Object != nil }
func (n *Node) IsList() bool   { return n != nil && n.List != nil }

func (n *Node) Keys() []string {
	keys := make([]string, 0, len(n.Object))
	for k := range n.Object {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func (n *Node) Field(key string) (*Node, bool) {
	v, ok := n.Object[key]
	return v, ok
}

func (n *Node) Items() []*Node { return n.List }

func (n *Node) Text() (string, bool) {
	v, ok := n.Scalar.(string)
	return v, ok
}

func (n *Node) Bool() (bool, bool) {
	v, ok := n.Scalar.(bool)
	return v, ok
}

func (n *Node) Count() (int, bool) {
	v, ok := n.Scalar.(int)
	return v, ok
}

// Supported reports whether name has a supported .json, .yaml, or .yml extension.
func Supported(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".json", ".yaml", ".yml":
		return true
	}
	return false
}

// Load reads only explicitly selected regular files without descending into subdirectories.
func Load(path string) ([]Source, error) {
	return LoadWithLimits(path, DefaultLimits())
}

// LoadWithLimits reads regular YAML/JSON modules under explicit resource bounds.
func LoadWithLimits(path string, lim Limits) ([]Source, error) {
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
				return nil, fmt.Errorf("symlink in bundle: %s", e.Name())
			}
			if !e.IsDir() && Supported(e.Name()) {
				names = append(names, filepath.Join(path, e.Name()))
			}
		}
	}
	if len(names) == 0 || len(names) > lim.MaxModules {
		return nil, fmt.Errorf("bundle needs 1 to %d modules", lim.MaxModules)
	}
	var out []Source
	for _, name := range names {
		src, err := LoadFile(name, lim)
		if err != nil {
			return nil, err
		}
		lim.MaxBundle -= len(src.Data)
		out = append(out, src)
	}
	return out, nil
}

// LoadFile reads one regular module. MaxBundle is the remaining byte budget.
func LoadFile(name string, lim Limits) (Source, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return Source{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return Source{}, fmt.Errorf("%s is a symlink", name)
	}
	if !info.Mode().IsRegular() {
		return Source{}, fmt.Errorf("%s is not a regular file", name)
	}
	if !Supported(name) {
		return Source{}, fmt.Errorf("%s: expected .json, .yaml or .yml module", name)
	}
	maxBytes := int64(min(lim.MaxFile, lim.MaxBundle))
	if info.Size() > maxBytes {
		return Source{}, fmt.Errorf("%s: module or bundle too large", name)
	}
	f, err := os.Open(name)
	if err != nil {
		return Source{}, err
	}
	defer f.Close()
	after, err := f.Stat()
	if err != nil || !os.SameFile(info, after) {
		return Source{}, fmt.Errorf("%s: module changed while loading", name)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return Source{}, err
	}
	if int64(len(data)) > maxBytes {
		return Source{}, fmt.Errorf("%s: module or bundle too large", name)
	}
	return Source{Name: name, Data: data}, nil
}

// A timestamp with a lowercase timezone is not resolved by every YAML
// decoder. Make the scalar profile independent of that resolution choice.
var timestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}([Tt ]+[0-9]{1,2}:[0-9]{2}:[0-9]{2}([.][0-9]+)?([ ]*([Zz]|[+-][0-9]{1,2}(:[0-9]{2})?))?)?$`)

var decimal = regexp.MustCompile("^(0|[1-9][0-9]*)$")

// Decode parses one YAML or JSON Source into a lossless Node tree using DefaultLimits.
func Decode(src Source) (*Node, error) {
	return DecodeWithLimits(src, DefaultLimits())
}

// DecodeWithLimits parses one YAML or JSON Source under explicit resource bounds.
func DecodeWithLimits(src Source, lim Limits) (root *Node, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(Error); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	r := &reader{Source: src, lim: lim}
	return r.parse(), nil
}

type reader struct {
	Source
	lim               Limits
	nodes             int
	offset, line, col int
	d                 *json.Decoder
}

func (n *Node) fail(format string, args ...any) {
	panic(Error{Span: n.Span, Message: fmt.Sprintf(format, args...)})
}

func (n *Node) put(key string, v *Node) {
	if n.Object[key] != nil {
		v.fail("duplicate key %q", key)
	}
	n.Object[key] = v
}

func (n *Node) count(value string) {
	v, err := strconv.ParseUint(value, 10, 31)
	if err != nil || !decimal.MatchString(value) {
		n.fail("expected unsigned 31-bit count")
	}
	n.Scalar = int(v)
}

func (n *Node) text(value string) {
	if len(value) > 16384 || strings.Contains(value, "${") {
		n.fail("oversized or interpolated scalar")
	}
	n.Scalar = value
}

func (r *reader) at(line, col, depth int) *Node {
	s := &Node{Span: Span{File: r.Name, Line: line, Column: col}}
	r.nodes++
	if depth > r.lim.MaxDepth || r.nodes > r.lim.MaxNodes {
		s.fail("document exceeds depth or node budget")
	}
	return s
}

func (r *reader) parse() *Node {
	pos := r.at(1, 1, 0)
	if !utf8.Valid(r.Data) || len(r.Data) > r.lim.MaxFile || !Supported(r.Name) {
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
	loader, err := yaml.NewLoader(bytes.NewReader(r.Data), yaml.WithPlugin(loaderlimits.New(loaderlimits.DepthValue(r.lim.MaxDepth))))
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

func (r *reader) yamlNode(n *yaml.Node, depth int) *Node {
	s := r.at(n.Line, n.Column, depth)
	if n.Anchor != "" || n.Tag == "!" || n.Kind == yaml.AliasNode || n.Style&yaml.TaggedStyle != 0 {
		s.fail("anchors, aliases and tags are forbidden")
	}
	switch n.Kind {
	case yaml.MappingNode:
		s.Object = map[string]*Node{}
		for i := 0; i < len(n.Content); i += 2 {
			k := r.yamlNode(n.Content[i], depth+1)
			key, ok := k.Scalar.(string)
			if !ok || n.Content[i].ShortTag() == "!!merge" {
				k.fail("expected string key, no merge keys")
			}
			s.put(key, r.yamlNode(n.Content[i+1], depth+1))
		}
	case yaml.SequenceNode:
		s.List = []*Node{}
		for _, v := range n.Content {
			s.List = append(s.List, r.yamlNode(v, depth+1))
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
					s.fail("%q is a boolean in some versions of YAML, put it in quotes", n.Value)
				}
			}
			s.text(n.Value)
		case "!!int":
			s.count(n.Value)
		case "!!bool":
			if n.Value != "true" && n.Value != "false" {
				s.fail("expected lowercase boolean")
			}
			s.Scalar = n.Value == "true"
		default:
			s.fail("unsupported YAML scalar type %s", n.ShortTag())
		}
	default:
		s.fail("unsupported YAML node")
	}
	return s
}

func (r *reader) jsonPos(depth int) *Node {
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

func (r *reader) jsonNode(depth int) *Node {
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
			s.Object = map[string]*Node{}
			for r.d.More() {
				k := r.jsonNode(depth + 1)
				key, ok := k.Scalar.(string)
				if !ok {
					k.fail("expected string key")
				}
				value := r.jsonNode(depth + 1)
				s.put(key, value)
			}
		case '[':
			s.List = []*Node{}
			for r.d.More() {
				s.List = append(s.List, r.jsonNode(depth+1))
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
		s.Scalar = v
	default:
		s.fail("unsupported JSON token")
	}
	return s
}
