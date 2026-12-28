package syntax_test

import (
	"go/build"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	. "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// condition returns the test that decides whether the file is built.
func condition(t *testing.T, path, src string) (test syntax.Node, decided bool) {
	t.Helper()
	tree, err := syntax.Parse(path, Surface(t, "go"), []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	walk(tree.Root(), func(n syntax.Node) {
		if n.Attr(syntax.AttrDecided) == "build" {
			if decided {
				t.Fatalf("%s: a second condition", path)
			}
			test, decided = n.One(syntax.PartArms).One(syntax.PartTest), true
		}
	})
	return test, decided
}

// built evaluates a condition for some tags.
func built(t *testing.T, n syntax.Node, tags []string) bool {
	t.Helper()
	of := func(n syntax.Node) bool { return built(t, n, tags) }
	operands := n.All(syntax.PartOperands)
	switch op := n.Attr(syntax.AttrOps); {
	case n.Kind() == syntax.Name:
		return slices.Contains(tags, n.Attr(syntax.AttrText))
	case op == "not":
		return !of(operands[0])
	case op == "and":
		return of(operands[0]) && of(operands[1])
	case op == "or":
		return of(operands[0]) || of(operands[1])
	}
	t.Fatalf("got\n%s", String(n))
	return false
}

// The tree has a condition where go/build finds one, with the same answer.
func TestGoBuildConditions(t *testing.T) {
	for _, c := range []struct {
		path, head string
		decided    bool
	}{
		{"x.go", "", false},
		{"x.go", "// About.\n\n", false},
		{"x.go", "// About.\n\n//go:build linux && !cgo\n\n", true},
		{"x.go", "//go:build linux || (darwin && arm64)\n\n", true},
		{"x.go", "// go:build windows\n\n", false},
		{"x.go", "/* a */ //go:build windows\n\n", false},
		{"x.go", "/* a */\n//go:build windows\n\n", true},
		{"x.go", "/* a\n*/ //go:build windows\n\n", false},
		{"x.go", "  //go:build windows\n\n", true},
		{"x.go", "// +build windows\n\n", true},
		{"x.go", "//+build windows,amd64 linux\n\n", true},
		{"x.go", "// +build linux darwin\n// +build !arm64\n\n", true},
		{"x.go", "\ufeff// +build linux\r\n// About.\r\n// +build amd64\r\n\r\n", true},
		{"x.go", "// +build linux\n\n// +build amd64\n", true},
		{"x.go", "// +build linux\n// About.\n// +build amd64\n", false},
		{"x.go", "// +build windows\n\n// More.\n", true},
		{"x.go", "// +build windows\n", false},
		{"x.go", "/* a */\n// +build windows\n\n", false},
		{"x.go", "// +build windows\n/* a */\n\n", false},
		{"x.go", "//go:build linux\n// +build windows\n\n", true},
		{"a_windows.go", "", true},
		{"a_linux_test.go", "", true},
		{"dir/a_arm64.go", "", true},
		{"a_linux_amd64.go", "", true},
		{"a_linux_amd64_test.go", "", true},
		{"a_windows.x.go", "", true},
		{"a_windows_linux.go", "", true},
		{"a_windows_b.go", "", false},
		{"a_unix.go", "", false},
		{"windows.go", "", false},
		{"windows_test.go", "", false},
		{"dir_windows/a.go", "", false},
		{"a_linux.go", "//go:build !cgo\n\n", true},
		{"a_windows.go", "//go:build linux\n\n", true},
	} {
		src := c.head + "package p\n\nfunc F() {}\n"
		n, decided := condition(t, c.path, src)
		if decided != c.decided {
			t.Errorf("%s %q: got a condition: %v", c.path, c.head, decided)
		}
		for _, tags := range [][]string{{"linux", "amd64"}, {"linux", "arm64"}, {"windows", "amd64"}, {"darwin", "arm64"}} {
			ctx := build.Context{GOOS: tags[0], GOARCH: tags[1], Compiler: "gc", OpenFile: func(string) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader(src)), nil
			}}
			i := strings.LastIndex(c.path, "/") + 1
			want, err := ctx.MatchFile(c.path[:i], c.path[i:])
			if err != nil {
				t.Fatal(err)
			}
			if got := !decided || built(t, n, tags); got != want {
				t.Errorf("%s %q for %v: got %v, and go/build says %v", c.path, c.head, tags, got, want)
			}
		}
	}
	if n, decided := condition(t, "x.go", "package p\n\n//go:build windows\n\nfunc F() {}\n"); decided {
		t.Errorf("a line below the package clause: got\n%s", String(n))
	}
}

// Such a condition could be anything, so its node is not complete.
func TestGoBuildConditionsThatAreNotRead(t *testing.T) {
	for _, head := range []string{"//go:build linux &&\n", "//go:build linux\n//go:build cgo\n"} {
		n, decided := condition(t, "x.go", head+"\npackage p\n")
		if !decided || n.Kind() != syntax.Opaque || n.Has(syntax.IsComplete) {
			t.Errorf("%q: got a condition: %v, %s", head, decided, n.Kind())
		}
	}
}

// Every supported GOOS/GOARCH filename suffix agrees with go/build across
// matching and mismatching target contexts, including combined and negative forms.
func TestGoBuildSuffixOracle(t *testing.T) {
	const src = "package p\n\nfunc F() {}\n"
	systems := []string{
		"aix", "android", "darwin", "dragonfly", "freebsd", "hurd", "illumos",
		"ios", "js", "linux", "nacl", "netbsd", "openbsd", "plan9", "solaris",
		"wasip1", "windows", "zos",
	}
	processors := []string{
		"386", "amd64", "amd64p32", "arm", "armbe", "arm64", "arm64be",
		"loong64", "mips", "mipsle", "mips64", "mips64le", "mips64p32",
		"mips64p32le", "ppc", "ppc64", "ppc64le", "riscv", "riscv64",
		"s390", "s390x", "sparc", "sparc64", "wasm",
	}
	check := func(path string, wantDecided bool, contexts [][2]string) {
		t.Helper()
		n, decided := condition(t, path, src)
		if decided != wantDecided {
			t.Errorf("%s: decided = %v, want %v", path, decided, wantDecided)
			return
		}
		for _, pair := range contexts {
			ctx := build.Context{
				GOOS:     pair[0],
				GOARCH:   pair[1],
				Compiler: "gc",
				OpenFile: func(string) (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader(src)), nil
				},
			}
			i := strings.LastIndex(path, "/") + 1
			want, err := ctx.MatchFile(path[:i], path[i:])
			if err != nil {
				t.Fatalf("%s (%s/%s): %v", path, pair[0], pair[1], err)
			}
			if got := !decided || built(t, n, []string{pair[0], pair[1]}); got != want {
				t.Errorf("%s for %s/%s: got %v, go/build says %v", path, pair[0], pair[1], got, want)
			}
		}
	}

	for _, osName := range systems {
		otherOS := "linux"
		if osName == "linux" {
			otherOS = "windows"
		}
		contexts := [][2]string{{osName, "amd64"}, {otherOS, "amd64"}}
		check("a_"+osName+".go", true, contexts)
		check("a_"+osName+"_test.go", true, contexts)
	}
	for _, arch := range processors {
		otherArch := "amd64"
		if arch == "amd64" {
			otherArch = "arm64"
		}
		contexts := [][2]string{{"linux", arch}, {"linux", otherArch}}
		check("a_"+arch+".go", true, contexts)
		check("a_"+arch+"_test.go", true, contexts)
	}
	for _, tc := range []struct {
		path    string
		decided bool
		ctxs    [][2]string
	}{
		{"a_linux_riscv64.go", true, [][2]string{{"linux", "riscv64"}, {"linux", "amd64"}, {"windows", "riscv64"}}},
		{"a_linux_riscv64_test.go", true, [][2]string{{"linux", "riscv64"}, {"linux", "amd64"}, {"darwin", "riscv64"}}},
		{"a_wasip1_wasm.go", true, [][2]string{{"wasip1", "wasm"}, {"linux", "wasm"}, {"wasip1", "amd64"}}},
		{"a_freebsd_arm64_test.go", true, [][2]string{{"freebsd", "arm64"}, {"linux", "arm64"}, {"freebsd", "amd64"}}},
		{"a_riscv64_linux.go", true, [][2]string{{"linux", "amd64"}, {"linux", "riscv64"}, {"windows", "riscv64"}}},
		{"a_unknownarch.go", false, [][2]string{{"linux", "amd64"}, {"windows", "riscv64"}}},
		{"riscv64.go", false, [][2]string{{"linux", "amd64"}, {"linux", "riscv64"}}},
		{"a_unix.go", false, [][2]string{{"linux", "amd64"}, {"windows", "amd64"}}},
	} {
		check(tc.path, tc.decided, tc.ctxs)
	}

	// Independent build.Default host target domain + guarded-arm ownership check.
	hostPath := "a_" + build.Default.GOOS + "_" + build.Default.GOARCH + ".go"
	otherOS := "linux"
	if build.Default.GOOS == "linux" {
		otherOS = "windows"
	}
	otherArch := "amd64"
	if build.Default.GOARCH == "amd64" {
		otherArch = "arm64"
	}
	check(hostPath, true, [][2]string{
		{build.Default.GOOS, build.Default.GOARCH},
		{otherOS, build.Default.GOARCH},
		{build.Default.GOOS, otherArch},
	})
	tree, err := syntax.Parse(hostPath, Surface(t, "go"), []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if tree.HasLoss() {
		t.Fatalf("%s: unexpected syntax loss", hostPath)
	}
	var countFuncs func(syntax.Node) int
	countFuncs = func(n syntax.Node) int {
		total := 0
		if n.Kind() == syntax.Function && n.Name() == "F" {
			total++
		}
		for _, ch := range n.Children() {
			total += countFuncs(ch)
		}
		return total
	}
	if totalF := countFuncs(tree.Root()); totalF != 1 {
		t.Fatalf("%s: expected exactly 1 declaration F in tree (no unconditional duplicate), got %d", hostPath, totalF)
	}
	var guardedArm syntax.Node
	var findArm func(syntax.Node)
	findArm = func(n syntax.Node) {
		if n.Attr(syntax.AttrDecided) == "build" {
			if guardedArm.Valid() {
				t.Fatalf("%s: unexpected second build-decided branch", hostPath)
			}
			guardedArm = n.One(syntax.PartArms)
			return
		}
		for _, ch := range n.Children() {
			findArm(ch)
		}
	}
	findArm(tree.Root())
	if !guardedArm.Valid() {
		t.Fatalf("%s: missing build-guarded Arm node", hostPath)
	}
	hostCond := guardedArm.One(syntax.PartTest)
	if !built(t, hostCond, []string{build.Default.GOOS, build.Default.GOARCH}) {
		t.Fatalf("%s: expected build.Default %s/%s to satisfy guarded arm condition", hostPath, build.Default.GOOS, build.Default.GOARCH)
	}
	if built(t, hostCond, []string{otherOS, build.Default.GOARCH}) || built(t, hostCond, []string{build.Default.GOOS, otherArch}) {
		t.Fatalf("%s: mismatched host OS/arch must not satisfy guarded arm condition", hostPath)
	}
	body := guardedArm.One(syntax.PartBody)
	if !body.Valid() || countFuncs(body) != 1 {
		t.Fatalf("%s: declaration F must reside inside the tested guarded arm body (got %d)", hostPath, countFuncs(body))
	}
}
