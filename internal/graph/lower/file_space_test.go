package lower

import (
	"errors"
	"testing"
	"unsafe"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func TestFileSpaceAccumulatesFamiliesAndSubtests(t *testing.T) {
	for path, src := range map[string]string{
		"test_many.py": "def test_one(): assert True\ndef test_two(): assert True\ndef test_three(): assert True\n",
		"demo_test.go": "package demo\nimport \"testing\"\nfunc TestParent(t *testing.T){ t.Run(\"first\", func(t *testing.T){ t.Fatal(1) }); t.Run(\"second\", func(t *testing.T){ t.Fatal(2) }) }\n",
	} {
		t.Run(path, func(t *testing.T) {
			surface, _ := language.ForPath(path)
			tree, err := syntax.Parse(path, surface, []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			set := frameworks.Builtin()
			l := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
			tests, _, err := l.File(tree, graph.FileLimit)
			if err != nil || len(tests) != 3 {
				t.Fatalf("got %d tests, %v", len(tests), err)
			}
			left := fileSpace(graph.FileLimit)
			for _, member := range tests {
				if !left.retain(member) {
					t.Fatal("small graph refused")
				}
			}
			size := graph.FileLimit - uint64(left)
			if got, _, err := l.File(tree, size-1); got != nil || !errors.Is(err, graph.ErrFileLimit) {
				t.Fatalf("below allowance returned %d, %v", len(got), err)
			}
			for _, limit := range []uint64{size, size + 1} {
				if got, _, err := l.File(tree, limit); err != nil || len(got) != len(tests) {
					t.Fatalf("at %d returned %d, %v", limit, len(got), err)
				}
			}
		})
	}
}

func TestFileSpaceNestedLinks(t *testing.T) {
	v := &graph.Value{}
	v.Deps = []*graph.Value{v, v}
	p := &graph.Path{Steps: make([]graph.Span, 3)}
	u := &graph.Unknown{Reach: []*graph.Value{v}}
	member := &graph.Test{Values: []*graph.Value{v}, Paths: []*graph.Path{p}, Unknowns: []*graph.Unknown{u}}
	// Four object records with their list slots, three links and three steps.
	const bytes = unsafe.Sizeof(*member) + unsafe.Sizeof(*v) + unsafe.Sizeof(*p) + unsafe.Sizeof(*u) + 7*unsafe.Sizeof(v) + 3*unsafe.Sizeof(graph.Span{})
	left := fileSpace(bytes)
	if !left.retain(member) || left != 0 {
		t.Fatalf("remaining allowance %d", left)
	}
	left = fileSpace(bytes - 1)
	if left.retain(member) {
		t.Fatal("nested links escaped the allowance")
	}
	left = fileSpace(^uintptr(0))
	if left.take(2, ^uintptr(0)) {
		t.Fatal("size multiplication wrapped")
	}
}
