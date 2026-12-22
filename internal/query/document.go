package query

import (
	"fmt"
	"slices"
)

// Document is a decoded YAML or JSON module with source positions. Other
// policy formats use it so that every trusted input shares one restricted
// loader and one error shape.
type Document struct{ s *syntax }

// Decode reads one module. Errors carry file, line and column.
func Decode(src Source) (d Document, err error) {
	err = located(func() { d.s = (&reader{Source: src}).parse() })
	return d, err
}

// located runs fn and returns the first issue it raises with its position.
func located(fn func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			i, ok := r.(issue)
			if !ok {
				panic(r)
			}
			err = fmt.Errorf("%s:%d:%d: %s", i.File, i.Line, i.Column, i.msg)
		}
	}()
	fn()
	return nil
}

func (d Document) Span() Span { return d.s.Span }

// Errorf returns an error located at this node.
func (d Document) Errorf(format string, args ...any) error {
	return fmt.Errorf("%s:%d:%d: %s", d.s.File, d.s.Line, d.s.Column, fmt.Sprintf(format, args...))
}

func (d Document) IsObject() bool { return d.s.object != nil }
func (d Document) IsList() bool   { return d.s.list != nil }

// Keys returns object keys in sorted order.
func (d Document) Keys() []string {
	keys := make([]string, 0, len(d.s.object))
	for k := range d.s.object {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func (d Document) Field(key string) (Document, bool) {
	v, ok := d.s.object[key]
	return Document{v}, ok
}

func (d Document) Items() []Document {
	out := make([]Document, len(d.s.list))
	for i, v := range d.s.list {
		out[i] = Document{v}
	}
	return out
}

func (d Document) Text() (string, bool) {
	v, ok := d.s.scalar.(string)
	return v, ok
}

func (d Document) Bool() (bool, bool) {
	v, ok := d.s.scalar.(bool)
	return v, ok
}

func (d Document) Count() (int, bool) {
	v, ok := d.s.scalar.(int)
	return v, ok
}
