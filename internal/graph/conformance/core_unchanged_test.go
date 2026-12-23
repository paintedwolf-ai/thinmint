package conformance_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// factsOf writes out the facts of tests, and which of them are the same object.
// Two calls agree only if nothing was written in between.
func factsOf(tests map[string][]*graph.Test) string {
	var out strings.Builder
	seen := map[uintptr]int{}
	var write func(v reflect.Value)
	write = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Pointer:
			if v.IsNil() {
				out.WriteString("nil ")
				return
			}
			n, known := seen[v.Pointer()]
			if !known {
				n = len(seen)
				seen[v.Pointer()] = n
			}
			fmt.Fprintf(&out, "#%d ", n)
			if !known {
				write(v.Elem())
			}
		case reflect.Slice, reflect.Array:
			out.WriteString("[")
			for i := range v.Len() {
				write(v.Index(i))
			}
			out.WriteString("] ")
		case reflect.Struct:
			for i := range v.NumField() {
				if v.Type().Field(i).IsExported() {
					write(v.Field(i))
				}
			}
		case reflect.Map:
			keys := v.MapKeys()
			if v.Type().Key().Kind() != reflect.String {
				fmt.Fprintf(&out, "%d entries ", len(keys))
				return
			}
			slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
			for _, k := range keys {
				out.WriteString(k.String() + ": ")
				write(v.MapIndex(k))
			}
		case reflect.Interface, reflect.Func:
			fmt.Fprintf(&out, "%t ", v.IsNil())
		default:
			fmt.Fprintf(&out, "%v ", v)
		}
	}
	write(reflect.ValueOf(tests))
	return out.String()
}
