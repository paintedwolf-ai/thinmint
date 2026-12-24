package conformance_test

import "testing"

func TestGoExampleOutputContract(t *testing.T) {
	t.Parallel()
	plan := *pairPlan(t)
	support := `package sample

import "errors"

func work(ok bool) (string, error) {
	if !ok {
		return "", errors.New("bad")
	}
	return "ok", nil
}

func finish() error { return nil }
`
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "regular test printing error matches T408",
			src: `package sample

import (
	"fmt"
	"testing"
)

func TestWork(t *testing.T) {
	v, err := work(true)
	if err != nil {
		fmt.Println(err)
	}
	if v != "ok" {
		t.Fatal(v)
	}
}
`,
			want: "match",
		},
		{
			name: "example with Output comment clears T408 including deferred close",
			src: `package sample

import "fmt"

func ExampleWork() {
	defer func() {
		if err := finish(); err != nil {
			fmt.Println(err)
		}
	}()
	v, err := work(true)
	if err != nil {
		fmt.Println(err)
	}
	fmt.Println(v)
	// Output: ok
}
`,
			want: "clear",
		},
		{
			name: "example with Unordered output comment clears T408",
			src: `package sample

import "fmt"

func ExampleWork_unordered() {
	v, err := work(true)
	if err != nil {
		fmt.Printf("%v\n", err)
	}
	fmt.Println(v)
	// Unordered output: ok
}
`,
			want: "clear",
		},
		{
			name: "example with Output comment still matches T408 on stderr log.Println",
			src: `package sample

import (
	"fmt"
	"log"
)

func ExampleWork_log() {
	v, err := work(true)
	if err != nil {
		log.Println(err)
	}
	fmt.Println(v)
	// Output: ok
}
`,
			want: "match",
		},
		{
			name: "example with Output comment still matches T408 on builtin println",
			src: `package sample

import "fmt"

func ExampleWork_builtin() {
	v, err := work(true)
	if err != nil {
		println(err)
	}
	fmt.Println(v)
	// Output: ok
}
`,
			want: "match",
		},
		{
			name: "example without Output comment entered from Test matches T408",
			src: `package sample

import (
	"fmt"
	"testing"
)

func ExampleWork_noOutput() {
	v, err := work(true)
	if err != nil {
		fmt.Println(err)
	}
	if v != "ok" {
		panic(v)
	}
}

func TestCallsNoOutputExample(t *testing.T) {
	ExampleWork_noOutput()
}
`,
			want: "match",
		},
		{
			name: "example without Output printing only error stays unentered on unresolved callee",
			src: `package sample

import (
	"fmt"
	"testing"
)

func ExampleWork_noOutput() {
	_, err := work(true)
	if err != nil {
		fmt.Println(err)
	}
}

func TestCallsNoOutputExample(t *testing.T) {
	ExampleWork_noOutput()
}
`,
			want: "clear",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"go.mod":         "module example.com/sample\n",
				"sample.go":      support,
				"sample_test.go": tc.src,
			}
			got, detail, r := answer(plan, pair{Surface: "go", Rule: "T408"}, &pairCase{Expect: []string{tc.want}, files: files})
			if got != tc.want {
				t.Errorf("got %s, want %s: %s [%s]", got, tc.want, detail, r.reasons())
			}
		})
	}

	t.Run("standalone example without Output comment is not a runnable test", func(t *testing.T) {
		r, err := readCore(map[string]string{
			"go.mod":    "module example.com/sample\n",
			"sample.go": support,
			"sample_test.go": `package sample

import "fmt"

func ExampleWork_unrun() {
	v, err := work(true)
	if err != nil {
		fmt.Println(err)
	}
	fmt.Println(v)
}
`,
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := len(r.tests["sample_test.go"]); got != 0 {
			t.Fatalf("got %d runnable tests, want 0", got)
		}
	})
}
