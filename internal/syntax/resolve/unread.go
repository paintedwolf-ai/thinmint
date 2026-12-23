package resolve

import (
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// unread lists the source files that have no tree. Each may declare anything.
type unread []string

// any reports whether one is in the language of f. It could give any name that
// other files see another value.
func (u unread) any(f *file) bool {
	return slices.ContainsFunc(u, func(name string) bool { return slices.Contains(f.tree.Surface().Extensions, path.Ext(name)) })
}

// beside reports whether one is in the directory of f, where files share names.
func (u unread) beside(f *file) bool {
	return f.rules.ImportPath.By == language.Directory && slices.ContainsFunc(u, func(name string) bool {
		return path.Dir(name) == path.Dir(f.path) && slices.Contains(f.tree.Surface().Extensions, path.Ext(name))
	})
}

// leads reports whether one lies where the names of a path would lead, or has
// one of them as its own name.
func (u unread) leads(f *file, parts []string) bool {
	return len(parts) > 0 && slices.ContainsFunc(u, func(name string) bool {
		if !slices.Contains(f.tree.Surface().Extensions, path.Ext(name)) && !suffixed(f.rules.ImportPath, name) {
			return false
		}
		dir := path.Join(parts[:len(parts)-1]...)
		return slices.Contains(parts, strings.TrimSuffix(path.Base(name), path.Ext(name))) || dir != "" && strings.HasSuffix("/"+path.Dir(name), "/"+dir)
	})
}
