package graph

import (
	"reflect"
	"testing"
)

// filled returns a test in which every field holds something. There is one
// struct of each type that is pointed at, so they form a graph with cycles.
func filled() *Test {
	t := &Test{}
	made := map[reflect.Type]reflect.Value{reflect.TypeOf(t): reflect.ValueOf(t)}
	fill(reflect.ValueOf(t).Elem(), made)
	return t
}

// open makes a field settable that this package does not export.
func open(v reflect.Value) reflect.Value {
	return reflect.NewAt(v.Type(), v.Addr().UnsafePointer()).Elem()
}

func fill(v reflect.Value, made map[reflect.Type]reflect.Value) {
	held := func(t reflect.Type) reflect.Value {
		x := reflect.New(t).Elem()
		fill(x, made)
		return x
	}
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			if !kept(v.Type(), v.Type().Field(i).Name) {
				fill(open(v.Field(i)), made)
			}
		}
	case reflect.Array:
		for i := range v.Len() {
			fill(v.Index(i), made)
		}
	case reflect.Pointer:
		if !made[v.Type()].IsValid() {
			made[v.Type()] = reflect.New(v.Type().Elem())
			fill(made[v.Type()].Elem(), made)
		}
		v.Set(made[v.Type()])
	case reflect.Slice:
		v.Set(reflect.Append(v, held(v.Type().Elem())))
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(held(v.Type().Key()), held(v.Type().Elem()))
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int:
		v.SetInt(1)
	case reflect.Uint8:
		v.SetUint(1)
	default:
		panic("fill does not know " + v.Type().String())
	}
}

// fields finds, for every field of every struct that a test holds, the first
// one in v. It goes through them in a fixed order.
func fields(v reflect.Value, met func(owner reflect.Type, name string, at reflect.Value)) {
	queue, been := []reflect.Value{v}, map[pointee]bool{}
	for len(queue) > 0 {
		at := queue[0]
		queue = queue[1:]
		switch at.Kind() {
		case reflect.Pointer:
			if !at.IsNil() && !been[to(at)] {
				been[to(at)] = true
				queue = append(queue, at.Elem())
			}
		case reflect.Slice, reflect.Array:
			for i := range at.Len() {
				queue = append(queue, at.Index(i))
			}
		case reflect.Map:
			for _, k := range at.MapKeys() {
				queue = append(queue, at.MapIndex(k))
			}
		case reflect.Struct:
			for i := range at.NumField() {
				if f := at.Field(i); f.CanAddr() && !kept(at.Type(), at.Type().Field(i).Name) {
					met(at.Type(), at.Type().Field(i).Name, open(f))
					queue = append(queue, open(f))
				}
			}
		}
	}
}

func TestEveryFieldIsAFact(t *testing.T) {
	if !SameFacts(filled(), filled()) {
		t.Fatal("equal tests differ")
	}
	type field struct {
		owner reflect.Type
		name  string
	}
	var all []field
	seen := map[field]bool{}
	fields(reflect.ValueOf(filled()), func(owner reflect.Type, name string, _ reflect.Value) {
		if f := (field{owner, name}); !seen[f] {
			seen[f] = true
			all = append(all, f)
		}
	})
	for _, f := range all {
		changed, done := filled(), false
		fields(reflect.ValueOf(changed), func(owner reflect.Type, name string, at reflect.Value) {
			if !done && f == (field{owner, name}) {
				done = true
				at.SetZero()
			}
		})
		// Without its path, a place is another one. Where it stands is no fact.
		ignored := f.owner == testType && f.name == "DeclarationHash" ||
			f.owner == spanType && f.name != "Path" ||
			f.owner == reflect.TypeFor[Cost]() && (f.name == "Work" || f.name == "Entered")
		if f.owner == spanType && (f.name == "Start" || f.name == "End") {
			continue // see TestPlacesKeepTheirOrder
		}
		if SameFacts(filled(), changed) != ignored {
			t.Errorf("%s.%s: a difference is seen: %v", f.owner, f.name, ignored)
		}
	}
}

// at returns a test with two values that stand at these offsets.
func at(first, second int) *Test {
	place := func(start int) Span { return Span{Path: "a.py", Line: start, Start: start, End: start + 5} }
	return &Test{Span: Span{Path: "a.py", End: 1000}, Values: []*Value{{Span: place(first)}, {Span: place(second)}}}
}

func TestPlacesKeepTheirOrder(t *testing.T) {
	for _, c := range []struct {
		name string
		b    *Test
		same bool
	}{
		{"lines above", at(30, 60), true},
		{"other order", at(60, 30), false},
		{"one place", at(30, 30), false},
		{"one inside the other", at(30, 32), false},
	} {
		if got := SameFacts(at(10, 20), c.b); got != c.same {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	moved := at(10, 20)
	moved.Values[0].Path = "b.py"
	if SameFacts(at(10, 20), moved) {
		t.Error("another file is no difference")
	}
}

func TestTargetsArePlaces(t *testing.T) {
	calls := func(targets ...string) *Test {
		t := &Test{}
		for _, target := range targets {
			t.Operations = append(t.Operations, &Operation{Target: target})
		}
		return t
	}
	a := calls("a.py:10", "a.py:20")
	for _, c := range []struct {
		b    *Test
		same bool
	}{
		{calls("a.py:40", "a.py:50"), true},
		{calls("a.py:40", "a.py:40"), false},
		{calls("b.py:10", "b.py:20"), false},
		{calls("a.py:40", ""), false},
	} {
		if got := SameFacts(a, c.b); got != c.same {
			t.Errorf("%v: %v", c.b.Operations[1].Target, got)
		}
	}
}

// Which values are one and the same is a fact.
func TestIdentityIsAFact(t *testing.T) {
	shared, apart := &Test{}, &Test{}
	v := &Value{Kind: "slot"}
	shared.Values = []*Value{v, v}
	apart.Values = []*Value{{Kind: "slot"}, {Kind: "slot"}}
	if SameFacts(shared, apart) || SameFacts(apart, shared) {
		t.Error("two values count as one")
	}
	loop := func() *Test {
		v := &Value{Kind: "slot"}
		v.Deps = []*Value{v}
		return &Test{Values: []*Value{v}}
	}
	if !SameFacts(loop(), loop()) {
		t.Error("a value that depends on itself differs from its like")
	}
	ordered := func(first int) *Test {
		a, b := &Check{Kind: "equal"}, &Check{Kind: "equal"}
		t := &Test{Checks: []*Check{a, b}}
		t.SetOrder(a, first)
		t.SetOrder(b, 3-first)
		return t
	}
	if !SameFacts(ordered(1), ordered(1)) || SameFacts(ordered(1), ordered(2)) {
		t.Error("the order of the checks is not compared")
	}
}

func TestSameFactsComparesInvocationPlaces(t *testing.T) {
	route := func() *Invocation {
		return &Invocation{Span: Span{Path: "helpers.py", Start: 8, End: 13}, Caller: &Invocation{Span: Span{Path: "test_a.py", Start: 20, End: 29}}}
	}
	pair := func(a, b *Invocation) *Test {
		return &Test{Checks: []*Check{{Kind: "equal", CallSite: a}, {Kind: "equal", CallSite: b}}}
	}
	link := route()
	shared, distinct := pair(link, link), pair(route(), route())
	if !SameFacts(shared, distinct) || !SameFacts(distinct, shared) {
		t.Fatal("sharing a call prefix changed the facts")
	}
	for _, change := range []func(*Check){
		func(c *Check) { c.CallSite.Path = "other.py" },
		func(c *Check) { c.CallSite.Caller.Path = "test_b.py" },
		func(c *Check) { c.Kind = "negative" },
	} {
		changed := pair(route(), route())
		change(changed.Checks[1])
		if SameFacts(shared, changed) {
			t.Error("lost a changed call or check")
		}
	}
}
