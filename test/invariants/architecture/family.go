// Package architecture holds invariants on module import ownership.
package architecture

import (
	"path"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

// Family is the architecture invariant table.
var Family = invariants.Family{
	Name: "architecture",
	Invariants: []invariants.Invariant{
		{
			Name:  "single-owner-parser-and-yaml-imports",
			Claim: "Only the document loader decodes YAML. Only internal/syntax imports the parser and scanner runtime, without the stock grammar bundle.",
			Exempt: []invariants.Exemption{
				{Call: "import_ownership", Finding: "competing_yaml", Key: "internal/docload/load.go:yaml:go.yaml.in/yaml/v4", Reason: "permanent: The shared document loader decodes YAML."},
				{Call: "import_ownership", Finding: "competing_yaml", Key: "internal/docload/load.go:yaml:go.yaml.in/yaml/v4/plugin/loaderlimits", Reason: "permanent: The shared document loader limits the cost of decoding YAML."},
			},
			Anchors: []invariants.Anchor{
				invariants.Package("internal/docload"),
				invariants.Package("internal/syntax"),
			},
			Check: func(r *invariants.Run) {
				checkedFiles := 0
				for _, f := range r.GoFiles(invariants.Production, ".") {
					if strings.HasPrefix(f.Rel, "test/") {
						continue
					}
					checkedFiles++
					for _, imp := range f.Syntax().Imports {
						module, _ := strconv.Unquote(imp.Path.Value)
						if isYAMLModule(module) {
							r.ReportAt(imp.Pos(), invariants.ID{Call: "import_ownership", Finding: "competing_yaml", Key: f.Rel + ":yaml:" + module}, "%s: competing YAML decoder import %q", f.Rel, module)
						}
						if forbiddenParserImport(path.Dir(f.Rel), module) {
							r.ReportAt(imp.Pos(), invariants.ID{Call: "import_ownership", Finding: "unexpected_parser", Key: f.Rel + ":treesitter:" + module}, "%s: unexpected parser import %q", f.Rel, module)
						}
					}
				}
				r.Expect(checkedFiles, "production Go files checked for module ownership")
			},
		},
	},
}

func isYAMLModule(p string) bool {
	return p == "go.yaml.in/yaml/v4" || strings.HasPrefix(p, "go.yaml.in/yaml/v4/") ||
		p == "gopkg.in/yaml.v3" || strings.HasPrefix(p, "gopkg.in/yaml.v3/")
}

func forbiddenParserImport(owner, p string) bool {
	const parser = "github.com/odvcencio/gotreesitter"
	if p != parser && !strings.HasPrefix(p, parser+"/") {
		return false
	}
	if owner == "internal/syntax" {
		if p == parser+"/grammars/runtime" {
			return false
		}
		return p == parser+"/grammars" || strings.HasPrefix(p, parser+"/grammars/")
	}
	return true
}
