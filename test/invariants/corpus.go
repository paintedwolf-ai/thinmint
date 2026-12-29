// Package invariants holds thinmint's fail-closed systemic invariant corpus
// and runner built on github.com/paintedwolf-ai/snib.
package invariants

import (
	"fmt"
	"sync"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// Layout describes thinmint's repository layout (module at repository root)
// and the supported build contexts evaluated across production packages
// (all four release targets plus Windows cross-context control).
var Layout = snib.Layout{
	GoRoots:          []string{"."},
	SourceRoots:      []string{"."},
	ExcludeTypeCheck: []string{"test"},
	Contexts: []snib.BuildContext{
		{GOOS: "linux", GOARCH: "amd64"},
		{GOOS: "linux", GOARCH: "arm64"},
		{GOOS: "darwin", GOARCH: "amd64"},
		{GOOS: "darwin", GOARCH: "arm64"},
		{GOOS: "windows", GOARCH: "amd64"},
	},
}

// Type aliases re-exported from github.com/paintedwolf-ai/snib.
type (
	Family    = snib.Family
	Invariant = snib.Invariant
	Anchor    = snib.Anchor
	ID        = snib.ID
	Exemption = snib.Exemption
	Run       = snib.Run
	Corpus    = snib.Corpus
	Identity  = snib.Identity
	Reference = snib.Reference
)

// Core helpers re-exported from github.com/paintedwolf-ai/snib.
var (
	Evaluate   = snib.Evaluate
	GoPath     = snib.GoPath
	Package    = snib.Package
	Decl       = snib.Decl
	Func       = snib.Func
	Production = snib.Production
	TypeName   = snib.TypeName
)

// Part memoizes a derived input on c under name.
func Part[T any](c *Corpus, name string, load func() (T, error)) T {
	return snib.Part(c, name, load)
}

// Load returns a corpus rooted at root with thinmint's layout.
func Load(root string) *Corpus {
	return snib.Load(root, Layout)
}

var shared struct {
	once   sync.Once
	corpus *Corpus
	err    error
}

// Shared returns the process-wide corpus of the enclosing thinmint repository.
func Shared() (*Corpus, error) {
	shared.once.Do(func() {
		var root string
		root, shared.err = snib.FindRoot("go.mod")
		if shared.err == nil {
			shared.corpus = Load(root)
		}
	})
	return shared.corpus, shared.err
}

// Surfaces returns the registered language surfaces, memoized on c.
func Surfaces(c *Corpus) []string {
	return Part(c, "language surfaces", func() ([]string, error) {
		var surfaces []string
		for _, spec := range language.Surfaces() {
			surfaces = append(surfaces, spec.Name)
		}
		if len(surfaces) == 0 {
			return nil, fmt.Errorf("no language surface is registered")
		}
		return surfaces, nil
	})
}
