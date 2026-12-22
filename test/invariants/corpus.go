// Package invariants holds thinmint's fail-closed systemic invariant corpus
// and runner built on github.com/paintedwolf-ai/snib.
package invariants

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"sync"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/thinmint/internal/cli"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Layout describes thinmint's repository layout (module at repository root).
var Layout = snib.Layout{
	GoRoots:          []string{"."},
	SourceRoots:      []string{"."},
	ExcludeTypeCheck: []string{"test"},
}

// Type aliases re-exported from github.com/paintedwolf-ai/snib.
type (
	Family           = snib.Family
	Invariant        = snib.Invariant
	Anchor           = snib.Anchor
	Exemption        = snib.Exemption
	Finding          = snib.Finding
	Result           = snib.Result
	Run              = snib.Run
	Corpus           = snib.Corpus
	Stats            = snib.Stats
	GoCorpus         = snib.GoCorpus
	GoFile           = snib.GoFile
	Declaration      = snib.Declaration
	Program          = snib.Program
	TypedPackage     = snib.TypedPackage
	Entry            = snib.Entry
	GitEntry         = snib.GitEntry
	TreeFile         = snib.TreeFile
	Resolution       = snib.Resolution
	ResolutionKind   = snib.ResolutionKind
	NotRefKind       = snib.NotRefKind
	UnresolvedReason = snib.UnresolvedReason
	ObjectKind       = snib.ObjectKind
	Identity         = snib.Identity
	FileCoverage     = snib.FileCoverage
	RefUse           = snib.RefUse
	Reference        = snib.Reference
)

// Resolution and reference-use constants re-exported from github.com/paintedwolf-ai/snib.
const (
	NotAReference = snib.NotAReference
	NotRefBuiltin = snib.NotRefBuiltin
	RefCall       = snib.RefCall
	RefValue      = snib.RefValue
)

// Core helpers re-exported from github.com/paintedwolf-ai/snib.
var (
	Evaluate     = snib.Evaluate
	AnchorFunc   = snib.AnchorFunc
	File         = snib.File
	Dir          = snib.Dir
	GoPath       = snib.GoPath
	Package      = snib.Package
	Decl         = snib.Decl
	Func         = snib.Func
	Named        = snib.Named
	Production   = snib.Production
	Tests        = snib.Tests
	AnyGo        = snib.AnyGo
	Under        = snib.Under
	FuncName     = snib.FuncName
	StringLit    = snib.StringLit
	StringLits   = snib.StringLits
	SelectorName = snib.SelectorName
	CalleeName   = snib.CalleeName
	ReceiverType = snib.ReceiverType
	TypeName     = snib.TypeName
	IdentityOf   = snib.IdentityOf
)

// Part memoizes a derived input on c under name.
func Part[T any](c *Corpus, name string, load func() (T, error)) T {
	return snib.Part(c, name, load)
}

// RunPart memoizes a derived input on r under name and replays any unresolved
// references into each caller's Run.
func RunPart[T any](r *Run, name string, load func(*Run) (T, error)) T {
	return snib.RunPart(r, name, load)
}

// Load returns a corpus rooted at root with thinmint's layout.
func Load(root string) *Corpus {
	return snib.Load(root, Layout)
}

// LoadFixture returns a fixture corpus rooted at root with thinmint's layout.
func LoadFixture(root string) *Corpus {
	return snib.LoadFixture(root, Layout)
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

// Binary builds the thinmint CLI binary once into c.Scratch() and returns its
// path for runs over inert examples.
func Binary(c *Corpus) string {
	return Part(c, "built binary", func() (string, error) {
		out := filepath.Join(c.Scratch(), "thinmint")
		cmd := exec.Command("go", "build", "-o", out, ".")
		cmd.Dir = c.ModuleDir()
		if combined, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("go build thinmint: %w\n%s", err, string(combined))
		}
		return out, nil
	})
}
