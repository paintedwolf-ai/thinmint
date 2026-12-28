// Package invariants holds thinmint's fail-closed systemic invariant corpus
// and runner built on github.com/paintedwolf-ai/snib.
package invariants

import (
	"fmt"
	"sync"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/thinmint/internal/cli"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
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

// Registry returns thinmint's fact registry, memoized on c.
func Registry(c *Corpus) query.Registry {
	return Part(c, "fact registry", func() (query.Registry, error) {
		reg := engine.Registry()
		if len(reg.Facts) == 0 {
			return reg, fmt.Errorf("fact registry has no facts")
		}
		return reg, nil
	})
}

// Frameworks returns the built-in framework convention set, memoized on c.
func Frameworks(c *Corpus) *frameworks.Set {
	return Part(c, "framework tables", func() (*frameworks.Set, error) {
		set := frameworks.Builtin()
		if set == nil || len(set.Tables()) == 0 {
			return nil, fmt.Errorf("framework convention set is empty")
		}
		return set, nil
	})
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

// Commands returns the typed CLI command table, memoized on c.
func Commands(c *Corpus) []cli.CommandSpec {
	return Part(c, "command table", func() ([]cli.CommandSpec, error) {
		if len(cli.Commands) == 0 {
			return nil, fmt.Errorf("CLI command table is empty")
		}
		return cli.Commands, nil
	})
}

// Catalog loads and compiles the bundled predicates and rules from c.Root(),
// preserving source locations. Memoized on c.
func Catalog(c *Corpus) *query.Plan {
	return Part(c, "bundled catalog", func() (*query.Plan, error) {
		var sources []query.Source
		for _, dir := range []string{"predicates", "rules"} {
			files := c.Tree(dir, ".yaml", ".yml", ".json")
			for _, f := range files {
				sources = append(sources, query.Source{
					Name: dir + "/" + f.Rel,
					Data: f.Bytes(),
				})
			}
		}
		plan, err := query.Compile(sources, Registry(c))
		if err != nil {
			return nil, err
		}
		if len(plan.Rules) == 0 {
			return nil, fmt.Errorf("compiled catalog has no rules")
		}
		return plan, nil
	})
}
