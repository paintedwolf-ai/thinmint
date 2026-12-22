// Package invariants holds thinmint's fail-closed systemic invariant corpus
// and runner built on github.com/paintedwolf-ai/snib.
package invariants

import (
	"fmt"
	"sync"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/thinmint/internal/cli"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

// Layout describes thinmint's repository layout (module at repository root).
var Layout = snib.Layout{
	GoRoots:          []string{"."},
	SourceRoots:      []string{"."},
	ExcludeTypeCheck: []string{"test"},
}

// Type aliases re-exported from github.com/paintedwolf-ai/snib.
type (
	Family    = snib.Family
	Invariant = snib.Invariant
	Anchor    = snib.Anchor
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

// Matrix holds the registered surfaces and shared capability definitions.
type Matrix struct {
	Surfaces     []graph.SurfaceInfo
	Capabilities []graph.CapabilityInfo
}

// Frameworks returns the built-in framework convention set, memoized on c.
func Frameworks(c *Corpus) *frameworks.Set {
	return Part(c, "framework tables", func() (*frameworks.Set, error) {
		set := frameworks.Builtin()
		if set == nil || len(set.Tables) == 0 {
			return nil, fmt.Errorf("framework convention set is empty")
		}
		return set, nil
	})
}

// Capabilities returns the registered surface capability matrix, memoized on c.
func Capabilities(c *Corpus) Matrix {
	return Part(c, "capability matrix", func() (Matrix, error) {
		fw := Frameworks(c)
		surfaces := graph.SurfacesWith(fw)
		caps := graph.Capabilities()
		if len(surfaces) == 0 || len(caps) == 0 {
			return Matrix{}, fmt.Errorf("capability matrix is empty (%d surfaces, %d capabilities)", len(surfaces), len(caps))
		}
		return Matrix{Surfaces: surfaces, Capabilities: caps}, nil
	})
}

// Commands returns the typed CLI command table, memoized on c.
func Commands(c *Corpus) []cli.CommandSpec {
	return Part(c, "command table", func() ([]cli.CommandSpec, error) {
		if len(cli.Commands) == 0 {
			return nil, fmt.Errorf("CLI command table is empty")
		}
		return cli.Commands, nil
	})
}
