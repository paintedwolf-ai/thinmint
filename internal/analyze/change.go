package analyze

import (
	"fmt"
	"strconv"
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
			if e.op == "check" {
				item.checks = append(item.checks, e)
			}
		}
		out[u.name] = item
	}
	return out
}

func witness(old, now event) string {
	if old.name != "equal" || len(old.args) != 2 || len(now.args) == 0 {
		return ""
	}
	if old.args[0].raw != now.args[0].raw {
		return ""
	}
	expected := old.args[1]
	if expected.kind == "call" && len(expected.args) == 1 {
		if (now.name == ".is_some" && expected.name == "Some") || (now.name == ".is_ok" && expected.name == "Ok") {
			return expected.name + " with a different payload"
		}
	}
	if value, ok := expected.stringValue(); ok {
		switch now.name {
		case "truthy":
			if value == "" {
				return ""
			}
		case "present":
		case "contains":
			if len(now.args) != 2 {
				return ""
			}
			part, ok := now.args[1].stringValue()
			if !ok || !strings.Contains(value, part) {
				return ""
			}
		default:
			return ""
		}
		return strconv.Quote(value + "!")
	}
	if expected.kind == "number" && (now.name == "truthy" || now.name == "present") {
		v, _ := strconv.ParseInt(expected.raw, 10, 64)
		if v == 0 && now.name == "truthy" {
			return ""
		}
		if v == 1 {
			return "2"
		}
		return "1"
	}
	return ""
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
			findings = append(findings, Finding{Severity: candidate{}.severity(id), location: at, TestLine: a.unit.Line, Language: a.unit.lang, Rule: id, Verdict: "changed", Test: name, Expression: right, Observed: left, Checks: len(a.checks), Evidence: "Base: " + left, Counterexample: rule.Risk, Recommendation: rule.Advice})
		}
		if a.unit.skipped {
			add("T503", a.unit.location, "active test with recognized checks", "skip marker added")
			continue
		}
		if len(a.checks) == 0 {
			add("T502", a.unit.location, fmt.Sprintf("%d direct checks including %s", len(b.checks), b.checks[0].expr), "no direct check recognized")
			continue
		}
		if len(a.checks) == 1 && len(b.checks) == 1 {
			before, after := b.checks[0], a.checks[0]
			if example := witness(before, after); example != "" {
				add("T501", after.at, before.expr, after.expr)
				last := &findings[len(findings)-1]
				last.Verdict = "thinner-assertion"
				last.Counterexample = "Accepted by the new predicate and excluded by the old one: " + example
				last.Evidence += ". " + last.Counterexample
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
