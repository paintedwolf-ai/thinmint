package frameworks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
	"go.yaml.in/yaml/v4/plugin/loaderlimits"
)

const (
	maxFile    = 1 << 20
	maxBundle  = 8 << 20
	maxModules = 128
)

type source struct {
	name string
	data []byte
}

type document struct {
	file   string
	line   int
	column int
	object map[string]*document
	list   []*document
	scalar any
}

func (d *document) Errorf(format string, args ...any) error {
	return fmt.Errorf("%s:%d:%d: %s", d.file, d.line, d.column, fmt.Sprintf(format, args...))
}

func (d *document) IsObject() bool { return d != nil && d.object != nil }
func (d *document) IsList() bool   { return d != nil && d.list != nil }

func (d *document) Keys() []string {
	keys := make([]string, 0, len(d.object))
	for k := range d.object {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func (d *document) Field(key string) (*document, bool) {
	v, ok := d.object[key]
	return v, ok
}

func (d *document) Items() []*document { return d.list }

func (d *document) Text() (string, bool) {
	v, ok := d.scalar.(string)
	return v, ok
}

func (d *document) Bool() (bool, bool) {
	v, ok := d.scalar.(bool)
	return v, ok
}

func (d *document) Count() (int, bool) {
	v, ok := d.scalar.(int)
	return v, ok
}

func supportedExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".json", ".yaml", ".yml":
		return true
	}
	return false
}

func loadSources(p string) ([]source, error) {
	info, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	names := []string{p}
	if info.IsDir() {
		entries, err := os.ReadDir(p)
		if err != nil {
			return nil, err
		}
		names = nil
		for _, e := range entries {
			if e.Type()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("symlink in framework table bundle: %s", e.Name())
			}
			if !e.IsDir() && supportedExt(e.Name()) {
				names = append(names, filepath.Join(p, e.Name()))
			}
		}
	}
	if len(names) == 0 || len(names) > maxModules {
		return nil, errors.New("bundle needs 1 to 128 modules")
	}
	total := 0
	var out []source
	for _, name := range names {
		info, err := os.Lstat(name)
		if err != nil {
			return nil, err
		}
		if !supportedExt(name) || !info.Mode().IsRegular() || info.Size() > maxFile {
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
		out = append(out, source{name: name, data: data})
	}
	return out, nil
}

func decodeSource(src source) (*document, error) {
	if !utf8.Valid(src.data) {
		return nil, fmt.Errorf("%s:1:1: invalid UTF-8", src.name)
	}
	if strings.EqualFold(filepath.Ext(src.name), ".json") {
		return decodeJSON(src)
	}
	return decodeYAML(src)
}

func decodeYAML(src source) (*document, error) {
	var root yaml.Node
	dec, err := yaml.NewLoader(bytes.NewReader(src.data),
		yaml.WithPlugin(loaderlimits.New(loaderlimits.DepthValue(32))),
	)
	if err != nil {
		return nil, fmt.Errorf("%s:1:1: %v", src.name, err)
	}
	if err := dec.Load(&root); err != nil {
		return nil, fmt.Errorf("%s:1:1: %v", src.name, err)
	}
	if root.Kind != yaml.DocumentNode || len(root.Content) != 1 {
		return nil, fmt.Errorf("%s:1:1: expected a single YAML document", src.name)
	}
	var extra yaml.Node
	if err := dec.Load(&extra); err != io.EOF {
		return nil, fmt.Errorf("%s:1:1: expected a single YAML document", src.name)
	}
	return convertYAML(src.name, root.Content[0], 0)
}

func convertYAML(file string, n *yaml.Node, depth int) (*document, error) {
	if depth > 64 {
		return nil, fmt.Errorf("%s:%d:%d: nesting too deep", file, n.Line, n.Column)
	}
	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		return nil, fmt.Errorf("%s:%d:%d: YAML anchors and aliases are not allowed", file, n.Line, n.Column)
	}
	d := &document{file: file, line: n.Line, column: n.Column}
	switch n.Kind {
	case yaml.MappingNode:
		d.object = make(map[string]*document, len(n.Content)/2)
		for i := 0; i < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str" {
				return nil, fmt.Errorf("%s:%d:%d: mapping keys must be strings", file, k.Line, k.Column)
			}
			if _, dup := d.object[k.Value]; dup {
				return nil, fmt.Errorf("%s:%d:%d: duplicate key %q", file, k.Line, k.Column, k.Value)
			}
			child, err := convertYAML(file, v, depth+1)
			if err != nil {
				return nil, err
			}
			d.object[k.Value] = child
		}
	case yaml.SequenceNode:
		d.list = make([]*document, len(n.Content))
		for i, c := range n.Content {
			child, err := convertYAML(file, c, depth+1)
			if err != nil {
				return nil, err
			}
			d.list[i] = child
		}
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!str":
			d.scalar = n.Value
		case "!!bool":
			b, err := strconv.ParseBool(n.Value)
			if err != nil {
				return nil, fmt.Errorf("%s:%d:%d: invalid boolean %q", file, n.Line, n.Column, n.Value)
			}
			d.scalar = b
		case "!!int":
			v, err := strconv.Atoi(n.Value)
			if err != nil {
				return nil, fmt.Errorf("%s:%d:%d: invalid integer %q", file, n.Line, n.Column, n.Value)
			}
			d.scalar = v
		default:
			return nil, fmt.Errorf("%s:%d:%d: unsupported scalar tag %s", file, n.Line, n.Column, n.ShortTag())
		}
	default:
		return nil, fmt.Errorf("%s:%d:%d: unsupported YAML node", file, n.Line, n.Column)
	}
	return d, nil
}

func decodeJSON(src source) (*document, error) {
	dec := json.NewDecoder(bytes.NewReader(src.data))
	dec.UseNumber()
	doc, err := readJSONValue(src.name, dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("%s:1:1: unexpected trailing JSON data", src.name)
	}
	return doc, nil
}

func readJSONValue(file string, dec *json.Decoder, depth int) (*document, error) {
	if depth > 64 {
		return nil, fmt.Errorf("%s:1:1: nesting too deep", file)
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%s:1:1: %v", file, err)
	}
	d := &document{file: file, line: 1, column: 1}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			d.object = map[string]*document{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, fmt.Errorf("%s:1:1: %v", file, err)
				}
				key, ok := kt.(string)
				if !ok {
					return nil, fmt.Errorf("%s:1:1: expected string key", file)
				}
				if _, dup := d.object[key]; dup {
					return nil, fmt.Errorf("%s:1:1: duplicate key %q", file, key)
				}
				val, err := readJSONValue(file, dec, depth+1)
				if err != nil {
					return nil, err
				}
				d.object[key] = val
			}
			if _, err := dec.Token(); err != nil {
				return nil, fmt.Errorf("%s:1:1: %v", file, err)
			}
		case '[':
			d.list = []*document{}
			for dec.More() {
				val, err := readJSONValue(file, dec, depth+1)
				if err != nil {
					return nil, err
				}
				d.list = append(d.list, val)
			}
			if _, err := dec.Token(); err != nil {
				return nil, fmt.Errorf("%s:1:1: %v", file, err)
			}
		}
	case string:
		d.scalar = t
	case bool:
		d.scalar = t
	case json.Number:
		v, err := strconv.Atoi(t.String())
		if err != nil {
			return nil, fmt.Errorf("%s:1:1: invalid integer %q", file, t.String())
		}
		d.scalar = v
	default:
		return nil, fmt.Errorf("%s:1:1: unsupported JSON value", file)
	}
	return d, nil
}
