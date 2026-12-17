package graph

import (
	"slices"
	"strings"
)

// Framework is a module-level grouping label. Multiple imported frameworks
// are retained together, never used to infer the behavior of a call.
func (s source) framework(root *node) string {
	var labels []string
	add := func(name string) {
		if name != "" && !slices.Contains(labels, name) {
			labels = append(labels, name)
		}
	}
	if s.adapter.frameworkLabels != nil {
		s.adapter.frameworkLabels(s, root, add)
	}
	if len(labels) > 0 {
		slices.Sort(labels)
		return strings.Join(labels, "+")
	}
	return s.adapter.defaultFramework
}
