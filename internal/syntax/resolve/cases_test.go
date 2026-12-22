package resolve

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// sample is one place in a small program, and what running the program shows
// the name there to be. The files in testdata hold them:
//
//	=== name of the case
//	is: t.py:1 function        the declaration, or
//	none: UnboundLocalError    why no single declaration is right
//	runs: t.py:4 function      the body that a call runs, if it is another one,
//	                           or unknown if only a caller decides it
//	written: t.py:2            where the program replaces the member
//	today: wrong (2 del)       a definite answer that is not true, with its group
//	today: unknown             the true answer is missing
//	--- t.py                   then the files; #? x or //? x ends the line of the place
//
// The answer has to be the true one or unknown. A case without a line today
// gives the best answer. A line that no longer holds fails, so the list of what
// is wrong can only get shorter.
type sample struct {
	name, is, none, runs, written, today string

	files      map[string]string
	file, text string
}

var placeMark = regexp.MustCompile(`(?m)(?:#|//)\? (.+)$`)

func samples(t *testing.T, name string) []*sample {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var all []*sample
	for _, text := range strings.Split("\n"+string(data), "\n=== ")[1:] {
		head, rest, _ := strings.Cut(text, "\n--- ")
		lines := strings.Split(strings.TrimSpace(head), "\n")
		s := &sample{name: lines[0], files: map[string]string{}}
		keys := map[string]*string{"is": &s.is, "none": &s.none, "runs": &s.runs, "written": &s.written, "today": &s.today}
		for _, line := range lines[1:] {
			key, value, _ := strings.Cut(line, ": ")
			if keys[key] == nil || value == "" || *keys[key] != "" {
				t.Fatalf("%s: %s: line %q", name, s.name, line)
			}
			*keys[key] = value
		}
		for _, file := range strings.Split(rest, "\n--- ") {
			path, source, _ := strings.Cut(file, "\n")
			s.files[path] = strings.TrimRight(source, "\n") + "\n"
			if m := placeMark.FindStringSubmatch(source); m != nil {
				s.file, s.text = path, m[1]
			}
		}
		if (s.is == "") == (s.none == "") || s.file == "" {
			t.Fatalf("%s: %s: a case needs one of is and none, and a place", name, s.name)
		}
		all = append(all, s)
	}
	return all
}

// marked finds the last name or member on the marked line that has the text.
// A text that ends in () asks for the callee of that call.
func marked(t *testing.T, p *Program, s *sample) syntax.Node {
	t.Helper()
	tree, _ := p.Tree(s.file)
	source := s.files[s.file]
	stop := placeMark.FindStringIndex(source)[0]
	start := strings.LastIndex(source[:stop], "\n") + 1
	text, call := strings.CutSuffix(s.text, "()")
	var found syntax.Node
	var walk func(syntax.Node)
	walk = func(n syntax.Node) {
		span := n.Span()
		if int(span.Start) >= start && int(span.End) <= stop && (!found.Valid() || span.Start >= found.Span().Start) && source[span.Start:span.End] == text &&
			(n.Kind() == syntax.Name || n.Kind() == syntax.Member) &&
			(!call || n.Parent().Kind() == syntax.Call && n.Parent().One(syntax.PartCallee) == n) {
			found = n
		}
		for _, c := range n.Children() {
			walk(c)
		}
	}
	walk(tree.Root())
	if !found.Valid() {
		t.Fatalf("no name %q at the mark", s.text)
	}
	return found
}

// located is an identity with the whole path of its file.
func located(id Identity) string {
	switch id.Outcome {
	case Definite:
		tree := id.Decl.Tree()
		line := 1 + strings.Count(tree.Source(syntax.Span{Start: 0, End: id.Decl.Span().Start}), "\n")
		return fmt.Sprintf("%s:%d %s", tree.Path(), line, id.Decl.Kind())
	case External:
		return "external " + id.FullName()
	}
	return "unknown"
}

// replacing lists the places of the writes that an identity reports.
func replacing(id Identity) string {
	var out []string
	for _, n := range id.Writes {
		tree := n.Tree()
		out = append(out, fmt.Sprintf("%s:%d", tree.Path(), 1+strings.Count(tree.Source(syntax.Span{Start: 0, End: n.Span().Start}), "\n")))
	}
	return strings.Join(out, ", ")
}

// judged compares the answers with the truth: right, unknown or wrong.
func (s *sample) judged(id Identity, fns []syntax.Node, complete bool) string {
	got := located(id)
	runs := func(fn syntax.Node) bool { return located(Identity{Outcome: Definite, Decl: fn}) == s.runs }
	switch {
	case s.runs != "" && complete && !slices.ContainsFunc(fns, runs):
		return "wrong"
	case id.Outcome == Unknown && s.is != "":
		return "unknown"
	case id.Outcome == Unknown:
		return "right"
	case got != s.is, s.written != replacing(id):
		return "wrong"
	}
	return "right"
}

func TestCases(t *testing.T) {
	t.Parallel()
	files, _ := filepath.Glob("testdata/*.cases")
	if len(files) != 2 {
		t.Fatalf("the cases are in %q", files)
	}
	for _, file := range files {
		for _, s := range samples(t, file) {
			t.Run(strings.TrimSuffix(filepath.Base(file), ".cases")+"/"+s.name, func(t *testing.T) {
				t.Parallel()
				p := project(t, nil, s.files)
				n := marked(t, p, s)
				id := p.Identity(n)
				fns, complete := p.Functions(n)
				listed, _, _ := strings.Cut(s.today, " ")
				if listed == "" {
					listed = "right"
				}
				if got := s.judged(id, fns, complete); got != listed {
					t.Errorf("the answer is %s and is listed as %s: got %s (%s), functions %d, complete %v; it is %s%s, runs %s",
						got, listed, located(id), id.Reason, len(fns), complete, s.is, s.none, s.runs)
				}
			})
		}
	}
}
