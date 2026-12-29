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
// A case can ask about the value there in place of the declaration:
//
//	constant: 3                the value, or varies if the source does not fix it
//	kinds: integer text        what the value is while the program runs
//	writes: count              what a function changes outside itself; the place names it
//
// The answer has to be the true one or unknown. A case without a line today
// gives the best answer. A line that no longer holds fails, so the list of what
// is wrong can only get shorter.
type sample struct {
	name, is, none, runs, written, today string
	constant, kinds, writes              string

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
	all, err := parseSamples(name, data)
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func parseSamples(name string, data []byte) ([]*sample, error) {
	parts := strings.Split("\n"+string(data), "\n=== ")
	if strings.TrimSpace(parts[0]) != "" || len(parts) < 2 {
		return nil, fmt.Errorf("%s: damaged or missing first case header", name)
	}
	var all []*sample
	for _, text := range parts[1:] {
		head, rest, _ := strings.Cut(text, "\n--- ")
		lines := strings.Split(strings.TrimSpace(head), "\n")
		s := &sample{name: lines[0], files: map[string]string{}}
		keys := map[string]*string{"is": &s.is, "none": &s.none, "runs": &s.runs, "written": &s.written, "today": &s.today, "constant": &s.constant, "kinds": &s.kinds, "writes": &s.writes}
		for _, line := range lines[1:] {
			key, value, _ := strings.Cut(line, ": ")
			if keys[key] == nil || value == "" || *keys[key] != "" {
				return nil, fmt.Errorf("%s: %s: line %q", name, s.name, line)
			}
			*keys[key] = value
		}
		for _, file := range strings.Split(rest, "\n--- ") {
			path, source, _ := strings.Cut(file, "\n")
			if _, dup := s.files[path]; dup {
				return nil, fmt.Errorf("%s: %s: duplicate file %q", name, s.name, path)
			}
			s.files[path] = strings.TrimRight(source, "\n") + "\n"
			if m := placeMark.FindStringSubmatch(source); m != nil {
				s.file, s.text = path, m[1]
			}
		}
		asked := 0
		for _, key := range []string{s.is, s.none, s.constant, s.kinds, s.writes} {
			if key != "" {
				asked++
			}
		}
		if asked != 1 || s.file == "" {
			return nil, fmt.Errorf("%s: %s: a case needs one answer and a place", name, s.name)
		}
		all = append(all, s)
	}
	return all, nil
}

func TestParseSamplesRejectsDamagedFirstLine(t *testing.T) {
	t.Parallel()
	const valid = "=== ok\nis: a.py:1 function\n--- a.py\ndef f(): pass\nf() #? f\n"
	if got, err := parseSamples("good.cases", []byte(valid)); err != nil || len(got) != 1 {
		t.Fatalf("valid case file failed: %v (len=%d)", err, len(got))
	}
	for name, bad := range map[string]string{
		"truncated header": "== broken\nis: a.py:1 function\n--- a.py\ndef f(): pass\nf() #? f\n",
		"leading garbage":  "garbage\n" + valid,
		"empty file":       "   \n",
		"duplicate file":   "=== dup\nis: a.py:1 function\n--- a.py\ndef f(): pass\n--- a.py\nf() #? f\n",
	} {
		if _, err := parseSamples(name+".cases", []byte(bad)); err == nil {
			t.Errorf("%s: expected error for malformed sample file, got nil", name)
		}
	}
}

// marked finds the last name or member on the marked line that has the text.
// A text that ends in () asks for the callee of that call. A case about writes
// asks for the function of the name.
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
		switch {
		case s.writes != "":
			if n.Kind() == syntax.Function && n.Name() == text {
				found = n
			}
		case int(span.Start) >= start && int(span.End) <= stop && (!found.Valid() || span.Start >= found.Span().Start) && source[span.Start:span.End] == text &&
			(n.Kind() == syntax.Name || n.Kind() == syntax.Member) &&
			(!call || n.Parent().Kind() == syntax.Call && n.Parent().One(syntax.PartCallee) == n):
			found = n
		}
		if n.Kind() == syntax.Call && int(span.Start) >= start && int(span.End) <= stop && strings.TrimSuffix(source[span.Start:span.End], "()") == text { // the word is the whole call
			found = n.One(syntax.PartCallee)
		}
		if n.Kind() == syntax.Pattern && n.Name() == text && int(span.Start) >= start && int(span.End) <= stop && !found.Valid() {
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

// received reports whether a call got a list or a part of it.
func received(c Constant) bool { return len(c.Shared) > 0 || slices.ContainsFunc(c.Items, received) }

// valued compares what is said of a value with what it is. A list that calls
// received is not said to be fixed.
func (s *sample) valued(p *Program, n syntax.Node) (got, state string) {
	switch {
	case s.constant != "":
		c, ok := p.Constant(n)
		if got = shown(c, ok); !ok || received(c) {
			return got, map[bool]string{true: "right", false: "unknown"}[s.constant == "varies"]
		}
		return got, map[bool]string{true: "right", false: "wrong"}[s.constant == got]
	case s.kinds != "":
		kinds, _ := p.Kinds(n)
		got = strings.Join(kinds, " ")
		if len(kinds) == 0 {
			return got, "unknown"
		}
		return got, map[bool]string{true: "right", false: "wrong"}[all(strings.Fields(s.kinds), func(k string) bool { return slices.Contains(kinds, k) })]
	}
	touch := p.Touches(n)
	var names []string
	for _, b := range touch.Writes {
		names = append(names, b.Name)
	}
	got = strings.Join(names, " ")
	switch {
	case s.writes == "unknown":
		return got, map[bool]string{true: "wrong", false: "right"}[touch.Complete]
	case s.writes == "nothing":
		return got, map[bool]string{true: "right", false: "unknown"}[touch.Complete && got == ""]
	case all(strings.Fields(s.writes), func(name string) bool { return slices.Contains(names, name) }):
		return got, "right"
	case !touch.Complete:
		return got, "unknown"
	}
	return got, "wrong"
}

func TestCases(t *testing.T) {
	t.Parallel()
	files, _ := filepath.Glob("testdata/*.cases")
	if len(files) == 0 {
		t.Fatal("there are no cases")
	}
	for _, file := range files {
		for _, s := range samples(t, file) {
			t.Run(strings.TrimSuffix(filepath.Base(file), ".cases")+"/"+s.name, func(t *testing.T) {
				t.Parallel()
				p := project(t, nil, s.files)
				n := marked(t, p, s)
				id := p.Identity(n)
				fns, complete, _ := p.Functions(n)
				state, value := s.judged(id, fns, complete), ""
				if s.is == "" && s.none == "" {
					value, state = s.valued(p, n)
				}
				listed, _, _ := strings.Cut(s.today, " ")
				if listed == "" {
					listed = "right"
				}
				if state != listed {
					t.Errorf("the answer is %s and is listed as %s: got %s (%s), functions %d, complete %v, value %q; it is %s%s%s%s%s, runs %s",
						state, listed, located(id), id.Reason, len(fns), complete, value, s.is, s.none, s.constant, s.kinds, s.writes, s.runs)
				}
			})
		}
	}
}
