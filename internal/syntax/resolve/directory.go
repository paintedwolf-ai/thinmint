package resolve

import (
	"slices"
)

// packageIn is the namespace that the files of a directory make for others. A
// file that is only built with the tests makes none.
func (p *Program) packageIn(dir string) Identity {
	var id Identity
	for _, s := range p.byDir[dir] {
		i := slices.IndexFunc(s.parts, func(p part) bool { return !p.file.excluded && !p.file.tests() })
		if i < 0 {
			continue
		}
		if id.space != nil {
			return unknown("the directory holds several packages")
		}
		id = Identity{Outcome: Definite, Decl: s.parts[i].node, space: s}
	}
	if id.space == nil {
		return unknown(unloaded)
	}
	return id
}
