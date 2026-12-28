package syntax

import (
	"bytes"
	"go/build/constraint"
	"path"
	"slices"
	"strings"
)

// goBuildLine puts the items of a file in a branch that the build decides, by
// the rules of go/build: a //go:build line or else the // +build lines, and the
// end of the file's name.
func goBuildLine(c *converter, it item, rest *rule) []*Draft {
	out := c.make(it, rest)
	if len(out) != 1 || out[0].Kind != Module {
		return out
	}
	tests := c.buildLines(it)
	for _, tag := range buildSuffix(c.path) {
		tests = append(tests, buildCondition(&constraint.TagExpr{Tag: tag}, Span{Line: 1, Column: 1}))
	}
	if len(tests) == 0 {
		return out
	}
	test := tests[0]
	for _, x := range tests[1:] {
		test = &Draft{Kind: OperatorNode, Span: test.Span, Attrs: map[Attr]string{AttrOps: string(OpAnd)}, Parts: map[Part][]*Draft{PartOperands: {test, x}}}
	}
	body := &Draft{Kind: Block, Span: out[0].Span, Parts: map[Part][]*Draft{PartItems: out[0].Parts[PartItems]}}
	arm := &Draft{Kind: Arm, Span: out[0].Span, Parts: map[Part][]*Draft{PartTest: {test}, PartBody: {body}}}
	out[0].Parts[PartItems] = []*Draft{{Kind: Branch, Span: out[0].Span, Attrs: map[Attr]string{AttrDecided: "build"}, Parts: map[Part][]*Draft{PartArms: {arm}}}}
	return out
}

// buildLines returns the conditions written above the package clause. With a
// //go:build line the older form has no effect.
func (c *converter) buildLines(it item) []*Draft {
	var current, old []*Draft
	var until int
	var blank bool
	blocks := false // a block comment came first, after which the older form has no effect
	for _, k := range it.kids {
		if k.node.IsNamed() && !k.node.IsExtra() {
			break
		}
		span := spanOf(item{node: k.node})
		line := strings.TrimSpace(c.text(item{node: k.node}))
		start := span.Start - (span.Column - 1)
		prefix := bytes.TrimPrefix(c.source[start:span.Start], []byte("\ufeff"))
		if len(bytes.TrimSpace(prefix)) != 0 {
			continue // it does not start its line
		}
		x, err := constraint.Parse(line)
		switch {
		case !strings.HasPrefix(line, "//"):
			blocks = true
		case constraint.IsGoBuild(line) && err != nil:
			current = append(current, unreadCondition(span, "a build condition that does not parse"))
		case constraint.IsGoBuild(line):
			current = append(current, buildCondition(x, span))
		case constraint.IsPlusBuild(line) && err == nil && !blocks:
			if span.End > until {
				until, blank = commentRun(c.source, span.End)
			}
			if blank {
				old = append(old, buildCondition(x, span))
			}
		}
	}
	switch {
	case len(current) > 1:
		return []*Draft{unreadCondition(current[1].Span, "a second build condition")}
	case len(current) == 1:
		return current
	}
	return old
}

func unreadCondition(span Span, reason string) *Draft {
	return &Draft{Kind: Opaque, Span: span, Attrs: map[Attr]string{AttrReason: reason}}
}

// Consecutive line comments share the same next non-comment line.
// Return its start and whether it separates the directives from the package.
func commentRun(source []byte, end int) (int, bool) {
	_, rest, _ := bytes.Cut(source[end:], []byte("\n"))
	for len(rest) > 0 {
		line, next, _ := bytes.Cut(rest, []byte("\n"))
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte("//")) {
			return len(source) - len(rest), len(line) == 0
		}
		rest = next
	}
	return len(source), false
}

// The systems and processors that go/build knows in the name of a file.
var (
	buildSystems    = strings.Fields("aix android darwin dragonfly freebsd hurd illumos ios js linux nacl netbsd openbsd plan9 solaris wasip1 windows zos")
	buildProcessors = strings.Fields("386 amd64 amd64p32 arm armbe arm64 arm64be loong64 mips mipsle mips64 mips64le mips64p32 mips64p32le ppc ppc64 ppc64le riscv riscv64 s390 s390x sparc sparc64 wasm")
)

// buildSuffix returns the tags that the name of a file requires, as in
// a_linux_arm64_test.go. Only what follows the first _ counts.
func buildSuffix(name string) []string {
	base, _, _ := strings.Cut(path.Base(name), ".")
	parts := strings.Split(base, "_")[1:]
	if n := len(parts); n > 0 && parts[n-1] == "test" {
		parts = parts[:n-1]
	}
	n := len(parts)
	if n == 0 {
		return nil
	}
	processor := slices.Contains(buildProcessors, parts[n-1])
	switch {
	case processor && n > 1 && slices.Contains(buildSystems, parts[n-2]):
		return parts[n-2:]
	case processor || slices.Contains(buildSystems, parts[n-1]):
		return parts[n-1:]
	}
	return nil
}

func buildCondition(x constraint.Expr, span Span) *Draft {
	op, operands := OpNot, []constraint.Expr(nil)
	switch x := x.(type) {
	case *constraint.TagExpr:
		return &Draft{Kind: Name, Span: span, Attrs: map[Attr]string{AttrText: x.Tag}}
	case *constraint.NotExpr:
		operands = []constraint.Expr{x.X}
	case *constraint.AndExpr:
		op, operands = OpAnd, []constraint.Expr{x.X, x.Y}
	case *constraint.OrExpr:
		op, operands = OpOr, []constraint.Expr{x.X, x.Y}
	}
	d := &Draft{Kind: OperatorNode, Span: span, Attrs: map[Attr]string{AttrOps: string(op)}}
	for _, o := range operands {
		d.put(PartOperands, []*Draft{buildCondition(o, span)})
	}
	return d
}
