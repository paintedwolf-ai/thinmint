package language

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// check rejects what the shape of the file allows and no language can mean.
func (s *Surface) check(n *docload.Node) error {
	for i, x := range s.Extensions {
		if x != strings.ToLower(x) || len(x) < 2 || path.Ext("a"+x) != x {
			return n.Object["extensions"].Errorf("%q is no lower case extension with its dot", x)
		}
		if slices.Contains(s.Extensions[:i], x) {
			return n.Object["extensions"].Errorf("%s is listed twice", x)
		}
	}
	rules := n.Object["rules"].Object
	if err := unique(n.Object["rules"]); err != nil {
		return err
	}
	for _, c := range []struct {
		rule string
		err  error
	}{
		{"import.implicit", s.Rules.ImportImplicit.check(s.Rules.NamePath)},
		{"construct.by", s.Rules.Construct.check()},
		{"failure.types", s.Rules.FailureTypes.check()},
	} {
		if c.err != nil {
			return rules[c.rule].Errorf("%v", c.err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Rules.ValueTypes)) {
		if len(s.Rules.ValueTypes[name]) == 0 {
			return rules["value.types"].Errorf("%s has no kind of value", name)
		}
	}
	return nil
}

// unique rejects a list anywhere in n that has one text twice.
func unique(n *docload.Node) error {
	seen := map[string]bool{}
	for _, x := range n.List {
		if text, ok := x.Text(); ok && seen[text] {
			return x.Errorf("%q is listed twice", text)
		} else if ok {
			seen[text] = true
		}
	}
	for _, key := range n.Keys() {
		if err := unique(n.Object[key]); err != nil {
			return err
		}
	}
	return nil
}

func (i Implicit) check(path NamePath) error {
	if path.Root != "" {
		return nil // the name of a declaration does not hold its module
	}
	for _, name := range i.Ambient {
		if len(i.Modules) != 1 && !strings.Contains(name, path.Separator) {
			return fmt.Errorf("%s does not say which module supplies it", name)
		}
	}
	return nil
}

func (c Construct) check() error {
	if slices.Contains(c.By, Member) != (c.Member != "") {
		return fmt.Errorf("member in by and the name of the member need each other")
	}
	return nil
}

func (f FailureTypes) check() error {
	if f.Parents[f.Root] != nil {
		return fmt.Errorf("%s is the root and has a parent", f.Root)
	}
	if f.Assertion != "" && f.Assertion != f.Root && f.Parents[f.Assertion] == nil {
		return fmt.Errorf("the assertion failure %s is not in the tree", f.Assertion)
	}
	if f.Division != "" && f.Parents[f.Division] == nil {
		return fmt.Errorf("the failure of a division %s is not in the tree", f.Division)
	}
	for _, name := range f.Chosen {
		if f.Parents[name] == nil {
			return fmt.Errorf("chosen names %s, which is not in the tree", name)
		}
	}
	for _, name := range f.TextArgument {
		if name != f.Root && f.Parents[name] == nil {
			return fmt.Errorf("text_argument names %s, which is not in the tree", name)
		}
	}
	for alias, target := range f.Aliases {
		switch {
		case alias == "":
			return fmt.Errorf("alias source is empty")
		case alias == f.Root:
			return fmt.Errorf("alias %s shadows the root", alias)
		case f.Parents[alias] != nil:
			return fmt.Errorf("alias %s is already in parents", alias)
		case target != f.Root && f.Parents[target] == nil:
			return fmt.Errorf("alias %s targets %s, which is not in the tree", alias, target)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(f.Parents)) {
		if err := f.up(name, nil); err != nil {
			return err
		}
	}
	return nil
}

// up follows every parent of name to the root. path has the types below it.
func (f FailureTypes) up(name string, path []string) error {
	switch {
	case name == f.Root:
		return nil
	case slices.Contains(path, name):
		return fmt.Errorf("%s is below itself", name)
	case len(f.Parents[name]) == 0 && len(path) == 0:
		return fmt.Errorf("%s has no parent", name)
	case len(f.Parents[name]) == 0:
		return fmt.Errorf("%s is below %s, which is not in the tree", path[len(path)-1], name)
	}
	for _, parent := range f.Parents[name] {
		if err := f.up(parent, append(path, name)); err != nil {
			return err
		}
	}
	return nil
}
