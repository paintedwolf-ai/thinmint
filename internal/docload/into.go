package docload

import (
	"reflect"
	"slices"
	"strings"
)

// Decoder reads its own value from a document node.
type Decoder interface{ DecodeDoc(*Node) error }

// Closed is a string type with a fixed list of values.
type Closed interface{ Values() []string }

var (
	decoderType = reflect.TypeFor[Decoder]()
	closedType  = reflect.TypeFor[Closed]()
	nodeType    = reflect.TypeFor[*Node]()
)

// Into decodes n into the struct that out points to. A field names its key in
// the tag `doc:"key"`, with ",required" if the key must be present, and lists
// the values it accepts in `oneof:"a b"`. A key no field names is an error. A
// list field also accepts one value without brackets, and a *Node field keeps
// the document node.
func Into(n *Node, out any) error { return into(n, reflect.ValueOf(out).Elem(), "") }

func into(n *Node, v reflect.Value, oneof string) error {
	if v.CanAddr() && v.Addr().Type().Implements(decoderType) {
		return v.Addr().Interface().(Decoder).DecodeDoc(n)
	}
	if v.Type() == nodeType {
		v.Set(reflect.ValueOf(n))
		return nil
	}
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		return into(n, v.Elem(), oneof)
	case reflect.Struct:
		return intoStruct(n, v)
	case reflect.Slice:
		items := n.List
		if !n.IsList() {
			items = []*Node{n}
		}
		v.Set(reflect.MakeSlice(v.Type(), len(items), len(items)))
		for i, item := range items {
			if err := into(item, v.Index(i), oneof); err != nil {
				return err
			}
		}
		return nil
	case reflect.Map:
		if !n.IsObject() {
			return n.Errorf("expected an object")
		}
		v.Set(reflect.MakeMap(v.Type()))
		for _, key := range n.Keys() {
			item := reflect.New(v.Type().Elem()).Elem()
			if err := into(n.Object[key], item, oneof); err != nil {
				return err
			}
			v.SetMapIndex(reflect.ValueOf(key).Convert(v.Type().Key()), item)
		}
		return nil
	case reflect.Bool:
		b, ok := n.Bool()
		if !ok {
			return n.Errorf("expected true or false")
		}
		v.SetBool(b)
		return nil
	case reflect.Int:
		i, ok := n.Count()
		if !ok {
			return n.Errorf("expected a number")
		}
		v.SetInt(int64(i))
		return nil
	case reflect.String:
		s, ok := n.Text()
		if !ok {
			return n.Errorf("expected text")
		}
		allowed := strings.Fields(oneof)
		if v.Type().Implements(closedType) {
			allowed = v.Interface().(Closed).Values()
		}
		if len(allowed) > 0 && !slices.Contains(allowed, s) {
			return n.Errorf("%q is not one of %s", s, strings.Join(allowed, ", "))
		}
		v.SetString(s)
		return nil
	}
	return n.Errorf("a field of type %s cannot be decoded", v.Type())
}

func intoStruct(n *Node, v reflect.Value) error {
	if !n.IsObject() {
		return n.Errorf("expected an object")
	}
	known := map[string]bool{}
	for _, f := range reflect.VisibleFields(v.Type()) { // with those of embedded structs
		key, option, _ := strings.Cut(f.Tag.Get("doc"), ",")
		if key == "" {
			continue
		}
		known[key] = true
		value, ok := n.Field(key)
		if !ok {
			if option == "required" {
				return n.Errorf("missing %q", key)
			}
			continue
		}
		if err := into(value, v.FieldByIndex(f.Index), f.Tag.Get("oneof")); err != nil {
			return err
		}
	}
	for _, key := range n.Keys() {
		if !known[key] {
			return n.Object[key].Errorf("unknown key %q", key)
		}
	}
	return nil
}
