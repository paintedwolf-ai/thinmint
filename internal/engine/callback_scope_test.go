package engine

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
)

func TestSubtestCallbackOwnership(t *testing.T) {
	const send = `t.Run("send", func(t *testing.T) {
		sink.Use(func(n int) { guard(n) })
	})`
	const other = `t.Run("other", func(t *testing.T) {
		if read() == 0 { t.Error("empty") }
	})`
	for _, calls := range []string{send + "\n" + other, other + "\n" + send} {
		i := index.New(nil, nil)
		if err := i.Add("numbers.go", []byte("package demo\nfunc measure(n int) int {return n+1}\nfunc read() int {return 2}")); err != nil {
			t.Fatal(err)
		}
		if err := i.Add("numbers_test.go", []byte(`package demo
import ("testing"; "example.com/sink")

func TestSend(t *testing.T) {
	guard := func(n int) {
		defer func() { if n < 0 { panic(n) } }()
		if measure(n) > 10 { t.Error("large") }
	}
	`+calls+`
}`)); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"TestSend": "", "TestSend/send": "measure", "TestSend/other": "read"}
		lowered, readErr := i.Open().Tests("numbers_test.go", graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
		for _, test := range lowered {
			name, ok := want[test.Name]
			if !ok {
				t.Fatalf("unexpected test %s", test.Name)
			}
			delete(want, test.Name)
			if name == "" {
				if len(test.Checks) != 0 {
					t.Error("child check assigned to parent")
				}
				continue
			}
			if len(test.Checks) != 1 {
				t.Fatalf("%s has %d checks", test.Name, len(test.Checks))
			}
			if test.Name == "TestSend/send" && !slices.ContainsFunc(test.Unknowns, func(u *graph.Unknown) bool { return u.MayCheck }) {
				t.Error("the callback may check the argument")
			}
			a := newArena()
			a.wrap(test)
			var got []string
			for op, info := range a.insights(test) {
				for _, o := range info.observations {
					if o.check == test.Checks[0] && (op.Name == "measure" || op.Name == "read") {
						got = append(got, op.Name)
					}
				}
			}
			if !slices.Equal(got, []string{name}) {
				t.Errorf("%s observes %v, want %s", test.Name, got, name)
			}
		}
		if len(want) != 0 {
			t.Fatalf("missing %v", want)
		}
	}
}
