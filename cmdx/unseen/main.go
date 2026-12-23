// unseen writes, for each file and test of a project, what is not known about
// it: whether the file holds tests, and which calls could hold a check that
// thinmint does not see. It reads files and runs nothing.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

type fileLine struct {
	K       string `json:"k"`
	Project string `json:"project"`
	Path    string `json:"path"`
	Lang    string `json:"lang"`
	Tests   bool   `json:"tests"`
	Known   bool   `json:"known"`
	Why     string `json:"why,omitempty"`
}

type noteLine struct {
	K       string  `json:"k"` // failed, limit, error, project
	Project string  `json:"project"`
	Path    string  `json:"path,omitempty"`
	Text    string  `json:"text,omitempty"`
	Seconds float64 `json:"seconds,omitempty"`
}

type testLine struct {
	K         string   `json:"k"`
	Project   string   `json:"project"`
	Path      string   `json:"path"`
	Lang      string   `json:"lang"`
	Name      string   `json:"name"`
	Line      int      `json:"line"`
	Framework string   `json:"framework"`
	Checks    int      `json:"checks"`
	Lost      bool     `json:"lost,omitempty"`
	Closed    bool     `json:"closed"` // as the engine asks today
	Reasons   []string `json:"reasons,omitempty"`
	Unknowns  []*cause `json:"unknowns,omitempty"`
}

// cause is one unknown that may hold a check.
type cause struct {
	Reason     string   `json:"reason"`
	Kind       string   `json:"kind"`
	Path       string   `json:"path"`
	Line       int      `json:"line"`
	Start      int      `json:"start"`
	Source     string   `json:"source"`
	Name       string   `json:"name,omitempty"`       // the full name of what is called
	Module     string   `json:"module,omitempty"`     // of an outside function
	Why        string   `json:"why,omitempty"`        // the resolver's reason
	Object     string   `json:"object,omitempty"`     // what is known of the object of a method
	Candidates int      `json:"candidates,omitempty"` // declarations of the tree that it may be
	Inner      []string `json:"inner,omitempty"`      // kinds of calls in the body of a project's function
	Gets       []string `json:"gets,omitempty"`       // what it is given that can report a failure
	Values     bool     `json:"values"`               // it reaches a value that is not a literal or a handle
	Open       bool     `json:"open,omitempty"`       // an argument or the object is a value that nothing describes
	InTree     int      `json:"intree,omitempty"`     // how many functions and classes of the tree have the last name
}

type reader struct {
	program *resolve.Program
	set     *frameworks.Set
	trees   map[string]*syntax.Tree
	mu      sync.Mutex
	calls   map[string]map[[2]int]syntax.Node
	names   map[string]int
}

// declared counts the functions and classes of the tree by name.
func (r *reader) declared(n syntax.Node) {
	if (n.Kind() == syntax.Function || n.Kind() == syntax.Class) && n.Name() != "" {
		r.names[n.Name()]++
	}
	for _, c := range n.Children() {
		r.declared(c)
	}
}

func (r *reader) at(s graph.Span) syntax.Node {
	r.mu.Lock()
	defer r.mu.Unlock()
	in := r.calls[s.Path]
	if in == nil && r.trees[s.Path] != nil {
		in = map[[2]int]syntax.Node{}
		var walk func(syntax.Node)
		walk = func(n syntax.Node) {
			key := [2]int{n.Span().Start, n.Span().End}
			if had, ok := in[key]; !ok || had.Kind() != syntax.Call && n.Kind() == syntax.Call {
				in[key] = n
			}
			for _, c := range n.Children() {
				walk(c)
			}
		}
		walk(r.trees[s.Path].Root())
		r.calls[s.Path] = in
	}
	return in[[2]int{s.Start, s.End}]
}

func (r *reader) hasRow(id resolve.Identity, surface string) bool {
	_, ok := r.set.Row(surface, id)
	return ok
}

// classify says what kind of thing a call calls.
func (r *reader) classify(call syntax.Node, c *cause, depth int) {
	callee := call.One(syntax.PartCallee)
	if call.Kind() != syntax.Call {
		callee = call // a function that a check runs
	}
	if !callee.Valid() {
		c.Kind = "no callee"
		return
	}
	id := r.program.Identity(callee)
	c.Name, c.Why, c.Candidates = id.FullName(), id.Reason, len(id.Candidates)
	switch {
	case id.Outcome == resolve.External:
		c.Kind, c.Module = "a outside", id.Module
		if id.Module == "" || id.Module == "builtins" {
			c.Kind = "a built in"
		}
	case id.Outcome == resolve.Definite && (id.Decl.Kind() == syntax.Function || id.Decl.Kind() == syntax.Lambda):
		c.Kind = "e project function"
		if depth < 3 {
			c.Inner = r.inside(id.Decl.One(syntax.PartBody), depth+1)
		}
	case id.Outcome == resolve.Definite && id.Decl.Kind() == syntax.Class:
		c.Kind = "e project class"
	case callee.Kind() == syntax.Member:
		c.Kind = "c method of an unknown value"
		if o := callee.One(syntax.PartObject); o.Valid() {
			of := r.program.Identity(o)
			t := r.program.Type(o)
			switch {
			case id.Outcome == resolve.Definite:
				c.Kind, c.Object = "d value that is called", "field"
			case t.Outcome == resolve.External:
				c.Object = "outside type " + t.FullName()
			case t.Outcome == resolve.Definite:
				c.Object = "project type"
			case of.Outcome == resolve.External:
				c.Object = "outside value " + of.FullName()
			case o.Kind() == syntax.Name && of.Binding == (resolve.Binding{}):
				c.Object = "undeclared"
			case o.Kind() == syntax.Name:
				c.Object = "variable"
			default:
				c.Object = string(o.Kind())
			}
		}
	case callee.Kind() == syntax.Name && id.Binding == (resolve.Binding{}):
		c.Kind = "b undeclared name"
	default:
		c.Kind = "d value that is called"
		if id.Decl.Valid() {
			c.Object = string(id.Decl.Kind())
		}
	}
}

// inside lists the kinds of the calls in a body that no table describes.
func (r *reader) inside(body syntax.Node, depth int) (kinds []string) {
	if !body.Valid() {
		return []string{"no body"}
	}
	var walk func(syntax.Node)
	walk = func(n syntax.Node) {
		if n.Kind() == syntax.Call {
			if callee := n.One(syntax.PartCallee); !callee.Valid() || !r.hasRow(r.program.Identity(callee), n.Tree().Surface().Name) {
				var c cause
				r.classify(n, &c, depth)
				if strings.HasPrefix(c.Kind, "e") {
					kinds = append(kinds, c.Inner...)
				} else {
					kinds = append(kinds, c.Kind)
				}
			}
		}
		if n.Kind() == syntax.Opaque || n.Kind() == syntax.Loss {
			kinds = append(kinds, "f source without a model")
		}
		for _, c := range n.Children() {
			walk(c)
		}
	}
	walk(body)
	slices.Sort(kinds)
	return slices.Compact(kinds)
}

// given says which values a call receives that can report a failure.
func (r *reader) given(call syntax.Node, u *graph.Unknown) (gets []string) {
	add := func(s string) {
		if !slices.Contains(gets, s) {
			gets = append(gets, s)
		}
	}
	if op := u.Call; op != nil {
		for _, v := range op.Arguments {
			if v != nil && v.TestingHandle {
				add("handle")
			}
		}
		for _, v := range op.Results {
			for on := v.Receiver; on != nil; on = on.Receiver {
				if on.TestingHandle {
					add("method of a handle")
				}
			}
		}
	}
	direct := slices.Contains(gets, "handle") || slices.Contains(gets, "method of a handle")
	for _, v := range u.Reach {
		if direct {
			break
		}
		if s := handleIn(v, map[*graph.Value]bool{}, false); s != "" {
			add(s)
		}
	}
	for _, v := range u.Reach {
		if v.Double {
			add("mock")
		}
		if o := v.Origin; o != nil {
			if n := r.at(o.Span); n.Valid() && n.Kind() == syntax.Call && n.One(syntax.PartCallee).Valid() {
				if name := r.program.Identity(n.One(syntax.PartCallee)).FullName(); strings.HasPrefix(name, "unittest.mock.") || strings.HasPrefix(name, "mock.") || strings.HasPrefix(name, "pytest_mock.") {
					add("mock")
				}
			}
		}
	}
	if !call.Valid() {
		return gets
	}
	self := ""
	for n := call; n.Valid(); n = n.Parent() {
		if n.Kind() == syntax.Function && n.Parent().Valid() && n.Parent().Kind() == syntax.Class && n.Tree().Surface().Name == "py" {
			if ps := n.All(syntax.PartParameters); len(ps) > 0 {
				self = ps[0].One(syntax.PartTarget).Name()
			}
			break
		}
	}
	for _, a := range call.All(syntax.PartArguments) {
		v := a
		if a.Kind() == syntax.Argument {
			v = a.One(syntax.PartValue)
		}
		if !v.Valid() {
			continue
		}
		if v.Kind() == syntax.Lambda {
			add("callback")
			continue
		}
		if v.Kind() == syntax.Name && v.Name() == self && self != "" {
			add("test object")
		}
		if holdsLambda(v) {
			add("callback")
		}
		if v.Kind() == syntax.Name || v.Kind() == syntax.Member {
			id := r.program.Identity(v)
			if fns, _, _ := r.program.Functions(v); len(fns) > 0 {
				add("callback")
			}
			if id.Outcome == resolve.Definite && id.Decl.Kind() == syntax.Class {
				add("class")
			}
		}
	}
	return gets
}

// handleIn says how a handle is inside a value: as a part of it, or only as
// something that a call was given which made it.
func handleIn(v *graph.Value, seen map[*graph.Value]bool, made bool) string {
	if v == nil || seen[v] {
		return ""
	}
	seen[v] = true
	if v.TestingHandle {
		if made {
			return "made with a handle"
		}
		return "holds a handle"
	}
	made = made || v.Kind == "call" && v.Constructed == ""
	found := ""
	for _, in := range [][]*graph.Value{v.Args, v.Deps, {v.Receiver}} {
		for _, x := range in {
			switch s := handleIn(x, seen, made); {
			case s == "holds a handle":
				return s
			case s != "":
				found = s
			}
		}
	}
	return found
}

func holdsLambda(n syntax.Node) bool {
	return n.Kind() == syntax.Lambda || n.Kind() != syntax.Call && slices.ContainsFunc(n.Children(), holdsLambda)
}

func (r *reader) causes(t *graph.Test) (out []*cause) {
	for _, u := range t.Unknowns {
		if !u.MayCheck {
			continue
		}
		c := &cause{Reason: u.Reason, Path: u.Site.Path, Line: u.Site.Line, Start: u.Site.Start}
		n := r.at(u.Site)
		if tree := r.trees[u.Site.Path]; tree != nil && u.Site.End > u.Site.Start {
			c.Source = strings.Join(strings.Fields(tree.Source(syntax.Span{Start: u.Site.Start, End: u.Site.End})), " ")
			c.Source = strings.ToValidUTF8(c.Source[:min(len(c.Source), 160)], "")
		}
		switch {
		case u.Call == nil || !n.Valid():
			c.Kind = "f source without a model"
		default:
			r.classify(n, c, 0)
		}
		c.Gets = r.given(n, u)
		if u.Call != nil {
			c.InTree = r.names[u.Call.Name]
			for _, v := range u.Call.Arguments {
				c.Open = c.Open || v != nil && v.Unknown
			}
			for _, v := range u.Call.Results {
				c.Open = c.Open || v.Receiver != nil && v.Receiver.Unknown
			}
		}
		for _, v := range u.Reach {
			c.Values = c.Values || !v.TestingHandle
		}
		out = append(out, c)
	}
	return out
}

func main() {
	j := flag.Int("j", 6, "workers")
	each := flag.Duration("file", 60*time.Second, "limit for a file")
	all := flag.Duration("project", 20*time.Minute, "limit for the project")
	heap := flag.Uint64("heap", 12, "limit in GiB")
	skip := flag.String("skip", "", "a list of files whose tests are not lowered")
	langs := flag.String("langs", "go,py", "surfaces")
	flag.Parse()
	root, project := flag.Arg(0), flag.Arg(1)
	begin := time.Now()
	var mu sync.Mutex
	working := map[string]bool{}
	left, _ := os.ReadFile(*skip)
	skipped := strings.Split(string(left), "\n")
	out := json.NewEncoder(os.Stdout)
	out.SetEscapeHTML(false)
	write := func(x any) {
		mu.Lock()
		defer mu.Unlock()
		_ = out.Encode(x)
	}
	note := func(k, path, text string, took time.Duration) {
		write(noteLine{K: k, Project: project, Path: path, Text: text, Seconds: took.Seconds()})
	}
	go func() {
		for ; ; time.Sleep(500 * time.Millisecond) {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			if m.HeapAlloc > *heap<<30 || time.Since(begin) > *all {
				mu.Lock()
				at := slices.Collect(maps.Keys(working))
				mu.Unlock()
				for _, n := range at {
					note("working", n, "", 0)
				}
				note("stopped", "", fmt.Sprintf("%d MiB", m.HeapAlloc>>20), time.Since(begin))
				os.Exit(3)
			}
		}
	}()

	tracked, names := map[string]bool{}, []string{}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if err == nil && d.Type().IsRegular() {
			rel, _ := filepath.Rel(root, p)
			tracked[rel] = true
			if _, ok := language.ForPath(rel); ok || resolve.Support(rel) {
				names = append(names, rel)
			}
		}
		return nil
	})
	slices.Sort(names)
	set := frameworks.Builtin()
	x := index.New(tracked, set)
	r := &reader{set: set, trees: map[string]*syntax.Tree{}, calls: map[string]map[[2]int]syntax.Node{}, names: map[string]int{}}
	support := map[string][]byte{}
	var unread []string
	run := func(names []string, do func(string)) {
		ch := make(chan string)
		var wg sync.WaitGroup
		for range *j {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for n := range ch {
					do(n)
				}
			}()
		}
		for _, n := range names {
			ch <- n
		}
		close(ch)
		wg.Wait()
	}
	run(names, func(n string) {
		data, err := os.ReadFile(filepath.Join(root, n))
		if err == nil {
			err = x.Add(n, data)
		}
		s, source := language.ForPath(n)
		var t *syntax.Tree
		if err == nil && source && !resolve.Support(n) {
			t, err = syntax.Parse(n, s, data)
		}
		if err != nil {
			note("error", n, err.Error(), 0)
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case resolve.Support(n):
			support[n] = data
		case t != nil:
			r.trees[n] = t
		case source:
			unread = append(unread, n)
		}
	})
	rev := x.Open()
	trees := []*syntax.Tree{}
	for _, n := range names {
		if r.trees[n] != nil {
			trees = append(trees, r.trees[n])
			r.declared(r.trees[n].Root())
		}
	}
	r.program = resolve.New(trees, support, set, unread)

	var tests []string
	run(names, func(n string) {
		s, ok := language.ForPath(n)
		if !ok || resolve.Support(n) {
			return
		}
		c := rev.Code(n)
		write(fileLine{"file", project, n, s.Name, c.Tests, c.Known, c.Why})
		if (c.Tests || !c.Known) && slices.Contains(strings.Split(*langs, ","), s.Name) {
			mu.Lock()
			tests = append(tests, n)
			mu.Unlock()
		}
	})
	slices.Sort(tests)
	note("discovered", "", fmt.Sprint(len(tests), " files"), time.Since(begin))
	run(tests, func(n string) {
		if slices.Contains(skipped, n) {
			note("skipped", n, "", 0)
			return
		}
		at := time.Now()
		mu.Lock()
		working[n] = true
		mu.Unlock()
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer func() {
				mu.Lock()
				delete(working, n)
				mu.Unlock()
			}()
			defer func() {
				if e := recover(); e != nil {
					note("panic", n, fmt.Sprint(e), time.Since(at))
				}
			}()
			s, _ := language.ForPath(n)
			var lines []testLine
			for _, t := range rev.Tests(n) {
				lines = append(lines, testLine{"test", project, n, s.Name, t.Name, t.Line, t.Framework, len(t.Checks), t.ParseLoss(), t.ChecksClosed(), t.Reasons, r.causes(t)})
			}
			for _, l := range lines {
				write(l)
			}
		}()
		select {
		case <-done:
			if took := time.Since(at); took > 5*time.Second {
				note("slow", n, "", took)
			}
		case <-time.After(*each):
			note("limit", n, "", time.Since(at))
		}
	})
	for n, err := range rev.Failed() {
		note("failed", n, err.Error(), 0)
	}
	note("project", "", fmt.Sprint(len(names), " files"), time.Since(begin))
}
