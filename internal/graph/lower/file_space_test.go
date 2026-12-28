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

func TestFileSpaceDistinguishesBorrowedAndOwnedResults(t *testing.T) {
	const results, children, gaps = 64, 12, 7
	makeResults := func() *graph.Test {
		op := &graph.Operation{}
		for range results {
			op.Results = append(op.Results, &graph.Value{Origin: op})
		}
		op.Results[0].Deps = op.Results[1:]
		op.Results[0].Cardinality = &graph.CardinalityInputs{Sources: []*graph.Value{op.Results[1]}}
		return &graph.Test{Values: op.Results, Operations: []*graph.Operation{op}}
	}
	family := func(owned bool) []*graph.Test {
		parent := makeResults()
		for range gaps {
			parent.Record(&graph.Unknown{MayCheck: true, Extent: graph.DeclarationExtent})
		}
		members := []*graph.Test{parent}
		for range children {
			child := &graph.Test{Values: []*graph.Value{{Receiver: parent.Values[0]}}}
			if owned {
				child = makeResults()
			}
			child.Paths = []*graph.Path{{}}
			members = append(members, child)
		}
		return members
	}
	shared := family(false)
	left := fileSpace(graph.FileLimit)
	for _, member := range shared {
		if !left.retain(member) {
			t.Fatal("small family refused before borrowing")
		}
	}
	// Each child gets result slots, one operation slot on the test and
	// one on its path. Its new unknowns all reference one more result list.
	const ptr = unsafe.Sizeof((*graph.Value)(nil))
	const extra = children * ((results+2+results)*ptr + gaps*(ptr+unsafe.Sizeof(graph.Unknown{})))
	size := graph.FileLimit - left + fileSpace(extra)
	left = size
	if !share(shared, nil, &left) || left != 0 {
		t.Fatalf("shared family did not fit exactly: %d left", left)
	}
	for _, child := range shared[1:] {
		if len(child.Values) != results+1 || len(child.Unknowns) != gaps || len(child.Unknowns[0].Reach) != results {
			t.Fatal("missing borrowed evidence")
		}
		for _, u := range child.Unknowns[1:] {
			if &u.Reach[0] != &child.Unknowns[0].Reach[0] {
				t.Fatal("copied result list charged as shared storage")
			}
		}
	}
	left = size - 1
	if share(family(false), nil, &left) {
		t.Fatal("borrowed links escaped the allowance")
	}
	left = size
	if share(family(true), nil, &left) {
		t.Fatal("separately created results charged as references")
	}
}

func TestCardinalityStorage(t *testing.T) {
	v := &graph.Value{}
	member := &graph.Test{Values: []*graph.Value{v}}
	const base = unsafe.Sizeof(*member) + unsafe.Sizeof(member) + unsafe.Sizeof(*v) + unsafe.Sizeof(v)
	const record = unsafe.Sizeof(graph.CardinalityInputs{})
	sources := make([]*graph.Value, 1, 3)
	sources[0] = v
	for _, c := range []struct {
		inputs *graph.CardinalityInputs
		extra  uintptr
	}{
		{nil, 0},
		{&graph.CardinalityInputs{Size: v}, record},
		{&graph.CardinalityInputs{Sources: sources}, record + 3*unsafe.Sizeof(v)},
	} {
		v.Cardinality = c.inputs
		left := fileSpace(base + c.extra)
		if !left.retain(member) || left != 0 {
			t.Errorf("extra %d leaves %d", c.extra, left)
		}
		left = fileSpace(base + c.extra - 1)
		if left.retain(member) {
			t.Errorf("accepted one byte short for extra %d", c.extra)
		}
	}
}

func TestBorrowKeepsHelperValues(t *testing.T) {
	shared := &graph.Value{}
	parent := &graph.Test{Values: []*graph.Value{shared}}
	own := &graph.Value{Deps: []*graph.Value{shared}}
	helper := &graph.Region{Kind: "helper", ValuesTo: 1}
	child := &graph.Test{Values: []*graph.Value{own}, Regions: []*graph.Region{helper}}
	left := fileSpace(graph.FileLimit)
	if !share([]*graph.Test{parent, child}, nil, &left) || len(child.Values) != 2 || child.Values[0] != shared {
		t.Fatal("child did not borrow the parent input")
	}
	if got := child.Values[helper.ValuesFrom:helper.ValuesTo]; len(got) != 1 || got[0] != own {
		t.Fatal("helper must own its result alone")
	}
}
