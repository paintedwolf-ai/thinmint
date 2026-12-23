package graph

import (
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unsafe"
)

// SameFacts reports whether two tests say the same, apart from where their
// source stands. Rules read only facts, so tests with the same facts get the
// same answers from a rule that asks about one test.
//
// Every field counts, also one that is added later, except those in notFacts.
// Rules ask whether one place is before another, so the order of the places in a
// file counts as well.
func SameFacts(a, b *Test) bool {
	c := comparison{there: map[pointee]pointee{}, back: map[pointee]pointee{}, places: map[string]map[int]int{}}
	if !c.same(reflect.ValueOf(a), reflect.ValueOf(b)) {
		return false
	}
	for len(c.todo) > 0 {
		next := c.todo[len(c.todo)-1]
		c.todo = c.todo[:len(c.todo)-1]
		if !c.same(next[0], next[1]) {
			return false
		}
	}
	for _, m := range c.keyed {
		if !c.sameByPointer(m[0], m[1]) {
			return false
		}
	}
	for _, at := range c.places {
		last := -1
		for _, offset := range slices.Sorted(maps.Keys(at)) {
			if at[offset] <= last {
				return false
			}
			last = at[offset]
		}
	}
	return true
}

// notFacts are the fields that no rule reads: they say what text a test was made
// from, and not what it does.
var notFacts = map[string]bool{"DeclarationHash": true, "ContextHash": true, "Dependencies": true}

// pointee is what a pointer points at. A struct and its first field have the
// same address.
type pointee struct {
	of reflect.Type
	at unsafe.Pointer
}

func to(v reflect.Value) pointee { return pointee{v.Type(), v.UnsafePointer()} }

// comparison walks two tests side by side. Their values form a graph with
// cycles, so a pointer on one side must always stand for the same on the other.
type comparison struct {
	there, back map[pointee]pointee
	todo, keyed [][2]reflect.Value
	places      map[string]map[int]int // by path, the offsets of a that stand for those of b
}

var (
	testType      = reflect.TypeFor[Test]()
	spanType      = reflect.TypeFor[Span]()
	operationType = reflect.TypeFor[Operation]()
	unknownType   = reflect.TypeFor[Unknown]()
)

// kept says that a field holds only answers that were asked before.
func kept(owner reflect.Type, name string) bool {
	return owner == unknownType && (name == "walked" || name == "place")
}

func (c *comparison) same(a, b reflect.Value) bool {
	switch a.Kind() {
	case reflect.Pointer:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() == b.IsNil()
		}
		x, met := c.there[to(a)]
		y, taken := c.back[to(b)]
		if met || taken {
			return x == to(b) && y == to(a)
		}
		c.there[to(a)], c.back[to(b)] = to(b), to(a)
		c.todo = append(c.todo, [2]reflect.Value{a.Elem(), b.Elem()})
		return true
	case reflect.Struct:
		if a.Type() == spanType {
			path := a.FieldByName("Path").String()
			return path == b.FieldByName("Path").String() &&
				c.place(path, int(a.FieldByName("Start").Int()), int(b.FieldByName("Start").Int())) &&
				c.place(path, int(a.FieldByName("End").Int()), int(b.FieldByName("End").Int()))
		}
		for i := range a.NumField() {
			name := a.Type().Field(i).Name
			switch {
			case a.Type() == testType && notFacts[name]:
			case kept(a.Type(), name):
			case a.Type() == operationType && (name == "Target" || name == "PatchTarget"):
				if !c.target(a.Field(i).String(), b.Field(i).String()) {
					return false
				}
			case !c.same(a.Field(i), b.Field(i)):
				return false
			}
		}
		return true
	case reflect.Slice, reflect.Array:
		if a.Len() != b.Len() {
			return false
		}
		for i := range a.Len() {
			if !c.same(a.Index(i), b.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Map:
		if a.Len() != b.Len() {
			return false
		}
		if a.Type().Key().Kind() == reflect.Pointer {
			c.keyed = append(c.keyed, [2]reflect.Value{a, b})
			return true
		}
		for _, key := range a.MapKeys() {
			if other := b.MapIndex(key); !other.IsValid() || !c.same(a.MapIndex(key), other) {
				return false
			}
		}
		return true
	case reflect.Func, reflect.Chan, reflect.Interface:
		return a.IsNil() && b.IsNil() // what it holds cannot be compared
	default:
		return a.Equal(b)
	}
}

// sameByPointer compares maps whose keys are parts of the test, after the walk
// has met all of these.
func (c *comparison) sameByPointer(a, b reflect.Value) bool {
	return !slices.ContainsFunc(a.MapKeys(), func(key reflect.Value) bool {
		other, met := c.there[to(key)]
		return !met || !slices.ContainsFunc(b.MapKeys(), func(k reflect.Value) bool {
			return to(k) == other && a.MapIndex(key).Equal(b.MapIndex(k))
		})
	})
}

// target compares two functions that are written as a path and an offset.
func (c *comparison) target(a, b string) bool {
	i, j := strings.LastIndexByte(a, ':')+1, strings.LastIndexByte(b, ':')+1
	x, err := strconv.Atoi(a[i:])
	y, wrong := strconv.Atoi(b[j:])
	if err != nil || wrong != nil {
		return a == b
	}
	return a[:i] == b[:j] && c.place(strings.TrimSuffix(a[:i], ":"), x, y)
}

// place notes that an offset of a stands for one of b.
func (c *comparison) place(path string, a, b int) bool {
	at := c.places[path]
	if at == nil {
		at = map[int]int{}
		c.places[path] = at
	}
	if other, ok := at[a]; ok {
		return other == b
	}
	at[a] = b
	return true
}
