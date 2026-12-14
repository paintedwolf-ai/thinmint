package analyze

import (
	"fmt"
	"regexp"
	"strings"
)

// Match on a unique test name and stable operand, never by assertion position.
type snapshot struct {
	unit   *unit
	checks []event
}

func indexTests(units []unit) map[string]*snapshot {
	out := map[string]*snapshot{}
	for i := range units {
		u := &units[i]
		if strings.HasPrefix(u.name, "@") {
			continue
		}
		if _, seen := out[u.name]; seen || u.broken {
			out[u.name] = nil
			continue
		}
		item := &snapshot{unit: u}
		for _, e := range u.events {
			if e.op == "check" && len(e.args) > 0 {
				item.checks = append(item.checks, e)
			}
		}
		out[u.name] = item
	}
	return out
}

var (
	presence = regexp.MustCompile(`(?i)(?:toBeDefined|toBeTruthy|assertIsNotNone|notnil|notempty|is_some\(\)|is_ok\(\)|\bis not None|[!=]=\s*(?:nil|null|undefined)|\.toHaveProperty)`)
	operand  = regexp.MustCompile(`^[!\s]*([A-Za-z_][\w.]*)`)
)

func operandOf(e event) string {
	v := e.args[0]
	if e.name == "Equal" && len(e.args) > 1 {
		v = e.args[1]
	}
	m := operand.FindStringSubmatch(v)
	if m == nil {
		return ""
	}
	return strings.TrimSuffix(strings.TrimSuffix(m[1], ".is_some"), ".is_ok")
}
func expression(e event) string { return compact(e.name + "(" + strings.Join(e.args, ", ") + ")") }
func weak(e event) bool {
	if presence.MatchString(expression(e)) {
		return true
	}
	return (e.name == "assert" || e.name == "failIf") && ident.MatchString(strings.TrimPrefix(e.args[0], "!"))
}
func compareSnapshots(before, after []unit) []Finding {
	old, current := indexTests(before), indexTests(after)
	var findings []Finding
	for name, b := range old {
		a := current[name]
		if a == nil || b == nil || b.unit.skipped || len(b.checks) == 0 {
			continue
		}
		add := func(id string, at location, left, right string) {
			rule := Rules[id]
			findings = append(findings, Finding{location: at, Language: a.unit.lang, Rule: id, Confidence: "medium", Test: name, Expression: right, Observed: left, Checks: len(a.checks), Evidence: "Base: " + left, Counterexample: rule.Risk, Recommendation: rule.Advice})
		}
		if a.unit.skipped {
			add("T503", a.unit.location, "active test with recognized checks", "skip marker added")
			continue
		}
		if len(a.checks) == 0 {
			add("T502", a.unit.location, fmt.Sprintf("%d direct checks including %s", len(b.checks), expression(b.checks[0])), "no direct check recognized")
			continue
		}
		for _, e := range b.checks {
			if !equality.MatchString(expression(e)) || weak(e) {
				continue
			}
			key := operandOf(e)
			if key == "" {
				continue
			}
			var match *event
			for _, other := range a.checks {
				if operandOf(other) != key {
					continue
				}
				if !weak(other) {
					match = nil
					break
				}
				match = &other
			}
			if match != nil {
				add("T501", match.at, expression(e), expression(*match))
			}
		}
	}
	return findings
}
func changes(p parsers, base string, s source, current []unit) ([]Finding, string) {
	spec := base + ":./" + s.path
	data, err := git("show", spec)
	if err != nil {
		// A new file has no before-image.
		if entries, check := git("ls-tree", "-z", base, "--", s.path); check == nil && len(entries) == 0 {
			return nil, ""
		}
		return nil, s.path + ": unable to read base"
	}
	if len(data) > 4<<20 {
		return nil, s.path + ": base file exceeds 4 MiB"
	}
	prev := source{s.path, s.lang, data}
	tree, err := p.parse(prev)
	if err != nil {
		return nil, err.Error()
	}
	defer tree.Close()
	if tree.RootNode().HasError() {
		return nil, s.path + ": incomplete base parse, skipped comparison"
	}
	return compareSnapshots(prev.discover(tree.RootNode()), current), ""
}
