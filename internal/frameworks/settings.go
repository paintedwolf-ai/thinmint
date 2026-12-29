package frameworks

import (
	"errors"
	"fmt"
	"path"
	"slices"
)

// SettingsFile is a configuration file that the runner of a framework reads. In
// each directory the first of the list that is there counts, and no other.
type SettingsFile struct {
	File     string   `doc:"file,required"`
	Sections []string `doc:"sections,required"` // where the options of the runner stand
	Needed   bool     `doc:"needed"`            // without one of the sections the file does not count
}

// Settings lists the configuration files of a framework, in the order in which
// its runner looks for them.
func (s *Set) Settings(framework string) []SettingsFile {
	for _, t := range s.tables {
		if t.Framework == framework && t.Settings != nil {
			return t.Settings
		}
	}
	return nil
}

// Marks says how the marks of a framework are read. It is nil if no table does.
func (s *Set) Marks(framework string) *MarkReaders {
	for _, t := range s.tables {
		if t.Framework == framework && t.Marks != nil {
			return t.Marks
		}
	}
	return nil
}

// Configures reports whether the runner of some framework reads its settings
// from a file. Who reads a project has to pass these files on.
func (s *Set) Configures(file string) bool {
	return slices.ContainsFunc(s.tables, func(t *Table) bool {
		return slices.ContainsFunc(t.Settings, func(f SettingsFile) bool { return f.File == path.Base(file) })
	})
}

// settle checks that each framework states its settings and who reads its marks
// once, and that it does so if a row needs them.
func (s *Set) settle() error {
	var errs []error
	stated, read := map[string]bool{}, map[string]bool{}
	for _, t := range s.tables {
		if t.Settings != nil && stated[t.Framework] {
			errs = append(errs, fmt.Errorf("%s: another table states the settings of %s", t.Name, t.Framework))
		}
		stated[t.Framework] = stated[t.Framework] || t.Settings != nil
		if t.Marks != nil && read[t.Framework] {
			errs = append(errs, fmt.Errorf("%s: another table states who reads the marks of %s", t.Name, t.Framework))
		}
		read[t.Framework] = read[t.Framework] || t.Marks != nil
	}
	for _, t := range s.tables {
		if t.Marks != nil && t.Marks.Configured != nil && !stated[t.Framework] {
			errs = append(errs, fmt.Errorf("%s: marks names an option, and no table states the settings of %s", t.Name, t.Framework))
		}
		for _, name := range sortedNames(t.Lifecycle) {
			for _, r := range t.Lifecycle[name] {
				rows := make([]*LifecycleRow, 1, 1+len(r.Options))
				rows[0] = r
				for _, o := range r.Options {
					if o.row != nil {
						rows = append(rows, o.row)
					}
				}
				named := slices.ContainsFunc(rows, func(row *LifecycleRow) bool {
					return row.Convention != nil && row.Convention.FileOption != "" || row.Marks != nil && (row.Marks.Given != nil || row.Marks.Declared != nil)
				})
				hasMarks := slices.ContainsFunc(rows, func(row *LifecycleRow) bool {
					return row.Marks != nil
				})
				if named && !stated[t.Framework] {
					errs = append(errs, fmt.Errorf("%s: %s names an option, and no table states the settings of %s", t.Name, name, t.Framework))
				}
				if hasMarks && !read[t.Framework] {
					errs = append(errs, fmt.Errorf("%s: %s has marks, and no table states who reads the marks of %s", t.Name, name, t.Framework))
				}
			}
		}
	}
	return errors.Join(errs...)
}
