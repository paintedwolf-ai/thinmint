package query

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
)

func dependencies(root *expression) (calls, facts []string) {
	var walk func(*expression)
	walk = func(e *expression) {
		switch e.op {
		case "call":
			calls = append(calls, e.name)
		case "fact":
			facts = append(facts, e.name)
		}
		for _, a := range e.args {
			walk(a)
		}
	}
	walk(root)
	slices.Sort(calls)
	slices.Sort(facts)
	return slices.Compact(calls), slices.Compact(facts)
}

// Describe uses the same compiled dependency graph as evaluation. Native
// requirements include all transitive callees, even on conditional routes.
func (p *Plan) Describe(kind, name string) (string, error) {
	if kind != "rules" && kind != "predicates" {
		return "", fmt.Errorf("unknown collection %q", kind)
	}
	var buf strings.Builder
	defs := p.rules
	if kind == "predicates" {
		defs = p.predicates
	}
	if name != "" && defs[name] == nil {
		return "", fmt.Errorf("unknown %s entry %q", kind, name)
	}
	for _, id := range slices.Sorted(maps.Keys(defs)) {
		if name != "" && name != id {
			continue
		}
		seen := map[string]bool{}
		required := map[string]bool{}
		var collect func(*expression)
		collect = func(e *expression) {
			calls, facts := dependencies(e)
			for _, f := range facts {
				required[f] = true
			}
			for _, dep := range calls {
				if !seen[dep] {
					seen[dep] = true
					collect(p.predicates[dep])
				}
			}
		}
		collect(defs[id])
		if kind == "predicates" {
			i, _ := slices.BinarySearchFunc(p.Predicates, id, func(p Predicate, k string) int { return strings.Compare(p.Name, k) })
			pred := p.Predicates[i]
			fmt.Fprintf(&buf, "%s(%s)  %q:%d:%d\n", id, strings.Join(pred.Params, ", "), pred.Span.File, pred.Span.Line, pred.Span.Column)
		} else {
			i, _ := slices.BinarySearchFunc(p.Rules, id, func(r Rule, k string) int { return strings.Compare(r.ID, k) })
			r := p.Rules[i]
			fmt.Fprintf(&buf, "%s  [%s %s] %q  %q:%d:%d\n", id, r.Severity, r.Claim, r.Title, r.Span.File, r.Span.Line, r.Span.Column)
			if name != "" {
				fmt.Fprintf(&buf, "  claim: %s\n", r.Claim)
				fmt.Fprintf(&buf, "  gate: %t\n", r.Gate)
			}
		}
		list := func(label string, values []string) {
			if len(values) > 0 {
				fmt.Fprintf(&buf, "  %s  %s\n", label, strings.Join(values, ", "))
			}
		}
		list("Facts", slices.Sorted(maps.Keys(required)))
		if name == "" {
			continue
		}
		list("Dependencies", slices.Sorted(maps.Keys(seen)))
		if kind == "predicates" {
			var refs []string
			for _, set := range []map[string]*expression{p.rules, p.predicates} {
				for caller, root := range set {
					calls, _ := dependencies(root)
					if slices.Contains(calls, id) {
						refs = append(refs, caller)
					}
				}
			}
			slices.Sort(refs)
			list("Callers", refs)
		}
		var raw strings.Builder
		enc := json.NewEncoder(&raw)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		if err := enc.Encode(p.raw[id]); err != nil {
			return "", err
		}
		// Keep JSON round-trippable without allowing directional overrides
		// or control characters in user-supplied metadata to affect display.
		for _, r := range raw.String() {
			if r != '\n' && (unicode.IsControl(r) || unicode.In(r, unicode.Cf)) {
				for _, u := range utf16.Encode([]rune{r}) {
					fmt.Fprintf(&buf, "\\u%04x", u)
				}
			} else {
				buf.WriteRune(r)
			}
		}
	}
	return buf.String(), nil
}

func (r Registry) Reference() string {
	var b bytes.Buffer
	b.WriteString("# Query vocabulary\n\nSchema `" + SchemaVersion + "` using `" + OperatorVersion + "`.\n")
	for _, group := range []struct {
		title string
		sets  map[string]map[string]string
	}{
		{"Scopes", r.Scopes}, {"Types", r.Fields},
	} {
		fmt.Fprintf(&b, "\n## %s\n", group.title)
		for _, name := range slices.Sorted(maps.Keys(group.sets)) {
			var sig []string
			for _, field := range slices.Sorted(maps.Keys(group.sets[name])) {
				sig = append(sig, field+" "+group.sets[name][field])
			}
			fmt.Fprintf(&b, "\n- `%s`  %s", name, strings.Join(sig, ", "))
		}
		b.WriteByte('\n')
	}
	for _, group := range []struct {
		title string
		sets  map[string][]string
	}{
		{"Operand choices", r.Choices}, {"Native facts", r.Facts}, {"Witnesses and allowed subjects", r.Witnesses},
	} {
		fmt.Fprintf(&b, "\n## %s\n\n", group.title)
		for _, name := range slices.Sorted(maps.Keys(group.sets)) {
			fmt.Fprintf(&b, "- `%s(%s)`\n", name, strings.Join(group.sets[name], ", "))
		}
	}
	return b.String()
}

// Schema describes module structure for editors. Cross-file references,
// binding types, witness applicability and work limits are checked by Compile.
func (r Registry) Schema() []byte {
	type obj = map[string]any
	ref := func(name string) obj { return obj{"$ref": "#/$defs/" + name} }
	pattern := func(s string) obj { return obj{"type": "string", "pattern": s} }
	seq := func(item any) obj { return obj{"type": "array", "items": item, "minItems": 1} }
	mapping := func(props obj, required ...string) obj {
		return obj{"type": "object", "additionalProperties": false, "properties": props, "required": required}
	}
	tuple := func(items ...any) obj {
		return obj{"type": "array", "prefixItems": items, "items": false, "minItems": len(items)}
	}
	enum := func(items ...string) obj { return obj{"enum": items} }
	selector := mapping(obj{"from": ref("path"), "as": ref("variable"), "where": ref("expression")}, "from", "as", "where")
	rule := mapping(obj{
		"id": pattern(ruleID.String()), "title": ref("text"), "scope": enum(slices.Sorted(maps.Keys(r.Scopes))...),
		"severity": enum("low", "medium", "high"), "claim": enum("cannot_fail", "admits"), "gate": obj{"type": "boolean"},
		"risk": ref("text"), "advice": ref("text"),
		"advice_variants": obj{"type": "object", "minProperties": 1, "additionalProperties": ref("text")},
		"select":          ref("selector"),
		"witness":         enum(slices.Sorted(maps.Keys(r.Witnesses))...),
	}, "id", "title", "scope", "severity", "claim", "risk", "advice", "select", "witness")
	types := append(slices.Sorted(maps.Keys(r.Fields)), "Count")
	param := obj{"type": "object", "propertyNames": ref("variable"), "minProperties": 1, "maxProperties": 1, "additionalProperties": enum(types...)}
	predicate := mapping(obj{"name": ref("qualified"), "params": seq(param), "where": ref("expression")}, "name", "params", "where")
	count := obj{"oneOf": []any{obj{"type": "integer", "minimum": 0, "maximum": 2147483647}, ref("path"), mapping(obj{"count": ref("selector")}, "count")}}
	var signatures []any
	for _, name := range slices.Sorted(maps.Keys(r.Facts)) {
		operands := []any{obj{"const": name}}
		for _, typ := range r.Facts[name] {
			if choices, ok := r.Choices[typ]; ok {
				operands = append(operands, enum(choices...))
			} else {
				operands = append(operands, ref("path"))
			}
		}
		signatures = append(signatures, tuple(operands...))
	}
	expr := mapping(obj{
		"all": seq(ref("expression")), "any": seq(ref("expression")), "not": ref("expression"),
		"exists": ref("selector"), "every": ref("selector"), "none": ref("selector"),
		"fact":    obj{"oneOf": signatures},
		"call":    obj{"type": "array", "prefixItems": []any{ref("qualified")}, "items": ref("path"), "minItems": 2},
		"compare": tuple(enum("eq", "ne", "lt", "le", "gt", "ge"), count, count),
	})
	delete(expr, "required")
	expr["minProperties"], expr["maxProperties"] = 1, 1
	schema := mapping(obj{"schema": obj{"const": SchemaVersion}, "rules": seq(ref("rule")), "predicates": seq(ref("predicate"))}, "schema")
	schema["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	schema["minProperties"] = 2
	schema["$defs"] = obj{
		"rule": rule, "predicate": predicate, "selector": selector, "expression": expr,
		"variable": pattern(variable.String()), "qualified": pattern(qualified.String()),
		"path": pattern("^[a-z][a-z0-9_]*([.][a-z][a-z0-9_]*)*$"), "text": obj{"type": "string", "minLength": 1, "maxLength": 16384},
	}
	data, _ := json.MarshalIndent(schema, "", "  ")
	return append(data, '\n')
}
