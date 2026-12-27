package engine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Support says which languages thinmint reads and which rules work in each. A
// rule works in a language if its examples there show it.
type Support struct {
	Languages []LanguageSupport
	Rules     []RuleSupport
}

type LanguageSupport struct {
	Name, DisplayName      string
	Extensions, Frameworks []string
}

type RuleSupport struct {
	ID, Title string
	Reasons   map[string]string // by language, why the rule does not work there; no entry if it does
}

func sizeMember(s string) bool {
	for _, surface := range language.Surfaces() {
		if surface.Name == s {
			return surface.Rules.MemberSize != ""
		}
	}
	return false
}

// A standalone comparison operation is a second call, so it cannot
// establish a loss for the original single result in revisionResult.
func shapeRow(r *frameworks.CheckRow, _ *frameworks.Table) bool {
	if r.Effect == "size" || r.View == "size" {
		return true
	}
	if r.Effect != "check" {
		return false
	}
	other, _ := r.Kind.Negate()
	return contentConstraint(string(r.Kind)) || contentConstraint(string(other))
}

// factEligibility derives per-fact surface availability and exclusion reasons
// from the registered framework tables and syntax mappings.
func factEligibility(surfaces []string, set *frameworks.Set) (map[string][]string, map[string]map[string]string) {
	if set == nil {
		set = frameworks.Builtin()
	}
	var checkRow func(r *frameworks.CheckRow, t *frameworks.Table, pred func(*frameworks.CheckRow, *frameworks.Table) bool) bool
	checkRow = func(r *frameworks.CheckRow, t *frameworks.Table, pred func(*frameworks.CheckRow, *frameworks.Table) bool) bool {
		if r == nil {
			return false
		}
		if pred(r, t) {
			return true
		}
		for _, opt := range r.Options {
			if checkRow(opt.Row(), t, pred) {
				return true
			}
		}
		return false
	}
	hasRow := func(surface string, pred func(*frameworks.CheckRow, *frameworks.Table) bool) bool {
		for _, t := range set.Tables() {
			if !slices.Contains(t.Surfaces, surface) {
				continue
			}
			for _, rows := range t.Checks {
				for _, r := range rows {
					if checkRow(r, t, pred) {
						return true
					}
				}
			}
		}
		return false
	}
	type capability struct {
		keys   []string
		reason string
		holds  func(surface string) bool
	}
	membership := func(surface string, returned bool) bool {
		if syntax.HasAttrValue(surface, "ops", string(syntax.OpIn)) || !returned && syntax.HasAttrValue(surface, "ops", string(syntax.OpNotIn)) {
			return true
		}
		for _, s := range language.Surfaces() {
			if s.Name != surface {
				continue
			}
			if returned && slices.Contains(s.Rules.BindingSuccess, "index") {
				return true
			}
			return hasRow(surface, func(r *frameworks.CheckRow, t *frameworks.Table) bool {
				if r.Kind != frameworks.Contains && r.Kind != frameworks.Excludes || returned && !r.ReturnsMembership() {
					return false
				}
				// A text-only receiver can compare a substring, but cannot supply
				// collection membership. Leave untyped and custom receivers open.
				if len(r.Subject) != 1 || r.Subject[0].From != "receiver" || len(t.Bind) == 0 {
					return true
				}
				return slices.ContainsFunc(t.Bind, func(b frameworks.Binding) bool {
					return !slices.Equal(s.Rules.ValueTypes[b.Provided], []string{"text"})
				})
			})
		}
		return false
	}
	caps := []capability{
		{keys: []string{"iterated_membership"}, reason: "no modeled membership lookup returning a result for the iterated collection", holds: func(s string) bool { return membership(s, true) }},
		{keys: []string{"check_operator:contains+collection.subject"}, reason: "no modeled membership check on a collection", holds: func(s string) bool { return membership(s, false) }},
		{
			keys:   []string{"region_kind:handler"},
			reason: "no modeled exception handler syntax",
			holds: func(s string) bool {
				return syntax.HasKind(s, syntax.Handler)
			},
		},
		{
			keys:   []string{"exit_kind:throw+exit_check"},
			reason: "no modeled check throws an exception",
			holds: func(s string) bool {
				return hasRow(s, func(r *frameworks.CheckRow, t *frameworks.Table) bool {
					return (r.Effect == "check" || r.Effect == "verify") && (r.Throws != "" || t.Throws != "" || r.Failure == "throw")
				})
			},
		},
		{
			keys:   []string{"exit_kind:throw+exit_caught_outside_expectation"},
			reason: "no modeled interception of a throw outside an expected failure",
			holds: func(s string) bool {
				if syntax.HasKind(s, syntax.Try) || syntax.HasKind(s, syntax.Resource) || syntax.HasKind(s, syntax.Defer) {
					return true
				}
				// Only a step can negate a later matcher, and only through a chain.
				// Eligibility allows potential links. Examples must prove an actual chain.
				var linked, negates bool
				return hasRow(s, func(r *frameworks.CheckRow, t *frameworks.Table) bool {
					if r.Effect == "protects" || r.Use == "must_fail" && r.Negates != "" {
						return true
					}
					if r.Use == "must_fail" {
						linked = linked || slices.ContainsFunc(t.Bind, func(b frameworks.Binding) bool { return b.Chain != "" })
					}
					negates = negates || r.Effect == "step" && r.Negates != ""
					return linked && negates
				})
			},
		},
		{
			keys:   []string{"establishes:type", "constraint_kind:type"},
			reason: "no modeled dynamic type check",
			holds: func(s string) bool {
				return hasRow(s, func(r *frameworks.CheckRow, _ *frameworks.Table) bool {
					return r.Kind == "type"
				}) || syntax.HasAttrValue(s, "ops", string(syntax.OpTypeTag)) || syntax.HasAttrValue(s, "operator", "instanceof")
			},
		},
		{
			keys:   []string{"constraint_kind:presence"},
			reason: "no ordinary presence constraint independent of a constructor",
			holds: func(s string) bool {
				return syntax.HasAttrValue(s, "form", "null") || hasRow(s, func(r *frameworks.CheckRow, _ *frameworks.Table) bool {
					return r.Kind == frameworks.Present || r.Kind == frameworks.Absent
				})
			},
		},
		{
			keys:   []string{"constraint_kind:cardinality"},
			reason: "no size projection or cardinality check",
			holds: func(s string) bool {
				return sizeMember(s) || hasRow(s, func(r *frameworks.CheckRow, _ *frameworks.Table) bool {
					return r.Effect == "size" || r.View == "size" || r.Kind == frameworks.Empty || r.Kind == frameworks.Nonempty || r.Kind == "length" || r.Kind == "not_length"
				})
			},
		},
		{
			keys:   []string{"field:losses"},
			reason: "no size projection or direct membership or presence check for a single result",
			holds: func(s string) bool {
				return sizeMember(s) || hasRow(s, shapeRow) || syntax.HasAttrValue(s, "ops", string(syntax.OpIn)) ||
					syntax.HasAttrValue(s, "ops", string(syntax.OpNotIn)) || syntax.HasAttrValue(s, "form", "null")
			},
		},
	}
	for _, kind := range quantifierKinds() {
		caps = append(caps, capability{
			keys:   []string{"quantifier_kind:" + kind},
			reason: "no modeled " + kind + " quantifier",
			holds: func(s string) bool {
				return hasRow(s, func(r *frameworks.CheckRow, _ *frameworks.Table) bool {
					return r.Effect == "quantifier" && r.Holds == kind
				})
			},
		})
	}
	factSurfaces := make(map[string][]string, len(caps)+1)
	factReasons := make(map[string]map[string]string, len(caps)+1)
	for _, cap := range caps {
		var ok []string
		reasons := map[string]string{}
		for _, s := range surfaces {
			if cap.holds(s) {
				ok = append(ok, s)
			} else {
				reasons[s] = cap.reason
			}
		}
		for _, k := range cap.keys {
			factSurfaces[k] = ok
			factReasons[k] = reasons
		}
	}
	return factSurfaces, factReasons
}

// MeasureSupport runs the examples of every rule in p.
func MeasureSupport(p *query.Plan, set *frameworks.Set) (*Support, error) {
	if set == nil {
		set = frameworks.Builtin()
	}
	rep, err := TestRuleExamples(p, Options{Frameworks: set})
	if err != nil {
		return nil, err
	}
	out := &Support{}
	for _, s := range language.Surfaces() {
		l := LanguageSupport{Name: s.Name, DisplayName: s.DisplayName, Extensions: s.Extensions}
		for _, t := range set.Tables() {
			if slices.Contains(t.Surfaces, s.Name) && !slices.Contains(l.Frameworks, t.Framework) {
				l.Frameworks = append(l.Frameworks, t.Framework)
			}
		}
		slices.Sort(l.Frameworks)
		out.Languages = append(out.Languages, l)
	}
	slices.SortFunc(out.Languages, func(a, b LanguageSupport) int {
		return strings.Compare(a.DisplayName, b.DisplayName)
	})
	titles := map[string]string{}
	for _, r := range p.Rules {
		titles[r.ID] = r.Title
	}
	var measured []string
	for _, l := range out.Languages {
		measured = append(measured, l.Name)
	}
	factSurfaces, factReasons := factEligibility(measured, set)
	for _, c := range rep.Coverage {
		r := RuleSupport{ID: c.RuleID, Title: titles[c.RuleID], Reasons: map[string]string{}}
		_, unsupported := p.RuleSurfaceSupport(c.RuleID, measured, factSurfaces, factReasons)
		for _, surface := range c.Missing {
			if why := unsupported[surface]; why != "" {
				r.Reasons[surface] = why
			} else {
				r.Reasons[surface] = "its examples do not show it"
			}
		}
		out.Rules = append(out.Rules, r)
	}
	slices.SortFunc(out.Rules, func(a, b RuleSupport) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

// works counts the rules that work in a language.
func (s *Support) works(surface string) int {
	n := 0
	for _, r := range s.Rules {
		if r.Reasons[surface] == "" {
			n++
		}
	}
	return n
}

func (l LanguageSupport) extensions() []string {
	out := make([]string, len(l.Extensions))
	for i, ext := range l.Extensions {
		out[i] = "." + strings.TrimPrefix(ext, ".")
	}
	return out
}

// Text is the answer of `thinmint languages`.
func (s *Support) Text() string {
	var b strings.Builder
	for i, l := range s.Languages {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%s (%s)\n  extensions: %s\n", l.DisplayName, l.Name, strings.Join(l.extensions(), ", "))
		fmt.Fprintf(&b, "  frameworks: %s\n  rules: %d of %d\n", strings.Join(l.Frameworks, ", "), s.works(l.Name), len(s.Rules))
		for _, r := range s.Rules {
			if reason := r.Reasons[l.Name]; reason != "" {
				fmt.Fprintf(&b, "    %s does not work: %s\n", r.ID, reason)
			}
		}
	}
	return b.String()
}

// Markdown is the same as tables, for the documentation.
func (s *Support) Markdown() string {
	var b strings.Builder
	row := func(cells ...string) {
		for i, c := range cells {
			cells[i] = strings.ReplaceAll(c, "|", "\\|")
		}
		b.WriteString("| " + strings.Join(cells, " | ") + " |\n")
	}
	code := func(names []string) string {
		quoted := make([]string, len(names))
		for i, n := range names {
			quoted[i] = "`" + n + "`"
		}
		return strings.Join(quoted, ", ")
	}
	row("Language", "Extensions", "Frameworks")
	row("---", "---", "---")
	for _, l := range s.Languages {
		row(fmt.Sprintf("%s (`%s`)", l.DisplayName, l.Name), code(l.extensions()), code(l.Frameworks))
	}
	head, line := []string{"Rule"}, []string{"---"}
	for _, l := range s.Languages {
		head, line = append(head, l.DisplayName), append(line, "---")
	}
	b.WriteByte('\n')
	row(head...)
	row(line...)
	for _, r := range s.Rules {
		cells := []string{r.ID + " " + r.Title}
		for _, l := range s.Languages {
			if reason := r.Reasons[l.Name]; reason != "" {
				cells = append(cells, "no: "+reason)
			} else {
				cells = append(cells, "yes")
			}
		}
		row(cells...)
	}
	return b.String()
}
