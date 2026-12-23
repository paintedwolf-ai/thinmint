// Package newfront sends Go and Python files through the common tree when
// THINMINT_FRONT is "new", so that the tests of the old front end and a scan of
// a real project can run on both. It exists on this branch only.
package newfront

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func init() {
	if os.Getenv("THINMINT_FRONT") == "new" {
		graph.NewFront = Read
	}
	if path := os.Getenv("THINMINT_FRONT_SEEN"); path != "" {
		graph.Seen = func(files map[string][]byte) { seen(path, files) }
	}
}

var writing sync.Mutex

// seen appends the files of one index and the test function that read them.
func seen(path string, files map[string][]byte) {
	from, pcs := "", make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(1, pcs)])
	for more := true; more; {
		var f runtime.Frame
		f, more = frames.Next()
		if _, name, ok := strings.Cut(f.Function, ".Test"); ok && strings.HasSuffix(f.File, "_test.go") {
			name, _, _ = strings.Cut(name, ".")
			from = filepath.Base(filepath.Dir(f.File)) + "/" + filepath.Base(f.File) + ":Test" + name
		}
	}
	text := map[string]string{}
	for p, data := range files {
		text[p] = string(data)
	}
	line, err := json.Marshal(map[string]any{"test": from, "files": text})
	if err != nil {
		panic(err)
	}
	writing.Lock()
	defer writing.Unlock()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		panic(err)
	}
}

var set = sync.OnceValue(frameworks.Builtin)

// The lowering and the resolver have no bound of their own on some sources, so
// every step has a time limit. A step that is over it keeps running.
const (
	linkLimit = 5 * time.Minute
	fileLimit = 30 * time.Second
	testLimit = 10 * time.Second
)

// within runs a step and says why it gave nothing.
func within[T any](limit time.Duration, what string, step func() T) (out T, failed string) {
	type result struct {
		out    T
		failed string
	}
	done := make(chan result, 1)
	go func() {
		var r result
		defer func() {
			if at := recover(); at != nil {
				fmt.Fprintf(os.Stderr, "newfront: PANIC %s: %v\n%s\n", what, at, debug.Stack())
				r = result{failed: "newfront panic"}
			}
			done <- r
		}()
		r.out = step()
	}()
	select {
	case r := <-done:
		return r.out, r.failed
	case <-time.After(limit):
		fmt.Fprintf(os.Stderr, "newfront: TIMEOUT %s after %s\n", what, limit)
		return out, "newfront timeout"
	}
}

type linked struct {
	trees   map[string]*syntax.Tree
	program *resolve.Program
	lowerer *lower.Lowerer
}

func link(files map[string][]byte) *linked {
	l, support := &linked{trees: map[string]*syntax.Tree{}}, map[string][]byte{}
	var all []*syntax.Tree
	for _, path := range slices.Sorted(maps.Keys(files)) {
		surface, ok := language.ForPath(path)
		if !ok {
			support[path] = files[path]
			continue
		}
		if surface.Name != "go" && surface.Name != "py" {
			continue
		}
		tree, err := syntax.Parse(path, surface, files[path])
		if err != nil {
			fmt.Fprintf(os.Stderr, "newfront: %s: %v\n", path, err)
			continue
		}
		l.trees[path] = tree
		all = append(all, tree)
	}
	l.program = resolve.New(all, support, set(), nil)
	l.lowerer = lower.New(l.program, set())
	return l
}

// Read links the files and returns the tests of one file on demand.
func Read(files map[string][]byte) func(string) []*graph.Test {
	l, failed := within(linkLimit, "linking", func() *linked { return link(files) })
	return func(path string) []*graph.Test {
		if failed != "" || l.trees[path] == nil || !graph.TestFile(path) {
			return nil
		}
		found, _ := within(fileLimit, "discovery in "+path, func() []*lifecycle.Test {
			found, open := lifecycle.Discover(l.program, set(), l.trees[path])
			for _, u := range open {
				if os.Getenv("THINMINT_FRONT_OPEN") != "" {
					fmt.Fprintf(os.Stderr, "newfront: OPEN %s: %+v\n", path, u)
				}
			}
			return found
		})
		var out []*graph.Test
		for _, t := range found {
			out = append(out, tests(l.lowerer, t, files[path])...)
		}
		return out
	}
}

func tests(l *lower.Lowerer, t *lifecycle.Test, src []byte) []*graph.Test {
	s, tree := t.Declaration.Span(), t.Declaration.Tree()
	at := graph.Span{Path: tree.Path(), Line: s.Line, Column: s.Column, Start: s.Start, End: s.End}
	out, failed := within(testLimit, fmt.Sprintf("%s:%d %s", at.Path, at.Line, t.Name), func() []*graph.Test { return l.Tests(t) })
	if failed != "" {
		out = []*graph.Test{{
			Name: t.Name, Lang: tree.Surface().Name, Framework: t.Framework, Span: at, Reasons: []string{failed},
			Unknowns: []*graph.Unknown{{Reason: failed, Site: at, Extent: graph.DeclarationExtent, MayCheck: true, MayExit: true}},
		}}
	}
	for _, u := range out {
		u.DeclarationHash = sha256.Sum256(src[s.Start:s.End])
		slices.Sort(u.Dependencies)
		for _, loss := range tree.Losses() {
			if ls := loss.Span(); ls.Start >= s.Start && ls.End <= s.End {
				u.MarkLost()
			}
		}
	}
	return out
}
