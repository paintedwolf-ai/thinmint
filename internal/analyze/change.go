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
	if old.name != "equal" && old.name != "contains" || len(old.args) != 2 || len(now.args) == 0 {
		return ""
	}
	if old.args[0].raw != now.args[0].raw {
		return ""
	}
	expected := old.args[1]
	if old.name == "contains" {
		if now.name != "contains" || len(now.args) != 2 {
			return ""
		}
		oldText, was := expected.stringValue()
		newText, is := now.args[1].stringValue()
		if was && is && oldText != newText && strings.Contains(oldText, newText) {
			return strconv.Quote(newText)
		}
		return ""
	}
	if expected.kind == "call" && len(expected.args) == 1 {
		if now.name == "variant" && expected.name == now.variant {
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

// Compare multisets so that moved checks cancel without relying on position.
func residual(before, after []event) (removed, added []event) {
	counts := map[string]int{}
	for _, e := range after {
		counts[e.expr]++
	}
	for _, e := range before {
		if counts[e.expr] > 0 {
			counts[e.expr]--
			continue
		}
		removed = append(removed, e)
	}
	for _, e := range after {
		if counts[e.expr] > 0 {
			added = append(added, e)
			counts[e.expr]--
		}
	}
	return
}

func (catalog *Catalog) compareSnapshots(before, after []unit) []Finding {
	old, current := indexTests(before), indexTests(after)
	var findings []Finding
	for name, b := range old {
		a := current[name]
		if a == nil || b == nil || b.unit.skipped || len(b.checks) == 0 {
			continue
		}
		removed, added := residual(b.checks, a.checks)
		facts := facts{"active": !a.unit.skipped, "skipped": a.unit.skipped, "no_checks": len(a.checks) == 0, "has_checks": len(a.checks) > 0, "strict_subset": len(removed) > 0 && len(added) == 0}
		var example string
		if len(removed) == 1 && len(added) == 1 && !a.unit.skipped {
			example = witness(removed[0], added[0])
			facts["weaker"] = example != ""
		}
		rule := catalog.selectRule("change", facts)
		if rule == nil {
			continue
		}
		f := Finding{Title: rule.Title, Severity: rule.Severity, location: a.unit.location, TestLine: a.unit.Line, Language: a.unit.lang, Rule: rule.ID, Verdict: "changed", Test: name, Checks: len(a.checks), Counterexample: rule.Risk, Recommendation: rule.Advice}
		switch {
		case a.unit.skipped:
			f.Observed, f.Expression = "active test with recognized checks", "skip marker added"
		case example != "":
			f.location = added[0].at
			f.Observed, f.Expression = removed[0].expr, added[0].expr
			f.Verdict = "thinner-assertion"
			f.Counterexample = "Accepted by the new predicate and excluded by the old one: " + example
		default:
			f.Observed = fmt.Sprintf("%d direct checks", len(b.checks))
			if len(removed) > 0 {
				f.Observed += " including " + removed[0].expr
			}
			f.Expression = fmt.Sprintf("%d direct checks remain", len(a.checks))
		}
		f.Evidence = "Base: " + f.Observed
		if example != "" {
			f.Evidence += ". " + f.Counterexample
		}
		findings = append(findings, f)
	}
	return findings
}
func (catalog *Catalog) changes(p parsers, base string, s source, current []unit) ([]Finding, string) {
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
	return catalog.compareSnapshots(prev.discover(tree.RootNode()), current), ""
}
