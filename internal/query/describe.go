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

// RuleSurfaceSupport computes both the sorted supported surfaces and the exact
// prerequisite-path exclusion reasons for every unsupported surface of rule id.
// Negations and universal quantifiers impose no restriction and never supply
// exclusion reasons; disjunctions exclude a surface only when every branch
// excludes it.
func (p *Plan) RuleSurfaceSupport(id string, allSurfaces []string, factSurfaces map[string][]string, factReasons map[string]map[string]string) ([]string, map[string]string) {
	root := p.rules[id]
	if root == nil {
		return nil, nil
	}
	exclFor := func(key string) map[string]string {
		surfs, ok := factSurfaces[key]
		if !ok {
			return nil
		}
		allowed := make(map[string]bool, len(surfs))
		for _, s := range surfs {
			allowed[s] = true
		}
		out := map[string]string{}
		for _, s := range allSurfaces {
			if allowed[s] {
				continue
			}
			r := factReasons[key][s]
			if r == "" {
				r = "unsupported " + key + " on " + s
			}
			out[s] = r
		}
		return out
	}
	mergeExcl := func(dst, src map[string]string) {
		for s, r := range src {
			if _, exists := dst[s]; !exists {
				dst[s] = r
			}
		}
	}
	type jointReq struct {
		key   string
		parts []string
	}
	var jointReqs []jointReq
	for _, k := range slices.Sorted(maps.Keys(factSurfaces)) {
		if strings.Contains(k, "+") {
			jointReqs = append(jointReqs, jointReq{key: k, parts: strings.Split(k, "+")})
		}
	}
	applyJoint := func(out map[string]string, present map[string]bool) {
		for _, jr := range jointReqs {
			matched := true
			for _, part := range jr.parts {
				if !present[part] {
					matched = false
					break
				}
			}
			if matched {
				mergeExcl(out, exclFor(jr.key))
			}
		}
	}
	visiting := map[string]bool{}
	var eval func(*expression) (map[string]string, map[string]bool)
	eval = func(e *expression) (map[string]string, map[string]bool) {
		if e == nil {
			return nil, nil
		}
		switch e.op {
		case "not", "none", "every":
			return nil, nil
		case "fact":
			present := map[string]bool{e.name: true}
			if len(e.args) >= 2 && e.args[1] != nil && e.args[1].op == "substitute" {
				qual := e.name + ":" + e.args[1].name
				present[qual] = true
				if excl := exclFor(qual); excl != nil {
					return excl, present
				}
			}
			return exclFor(e.name), present
		case "call":
			if visiting[e.name] {
				return nil, nil
			}
			visiting[e.name] = true
			out, present := eval(p.predicates[e.name])
			delete(visiting, e.name)
			return out, present
		case "select", "exists":
			out := map[string]string{}
			present := map[string]bool{}
			if len(e.args) > 0 && e.args[0] != nil {
				for _, field := range e.args[0].fields {
					fk := "field:" + field
					present[fk] = true
					mergeExcl(out, exclFor(fk))
				}
			}
			if len(e.args) > 1 {
				subOut, subPresent := eval(e.args[1])
				mergeExcl(out, subOut)
				maps.Copy(present, subPresent)
			}
			applyJoint(out, present)
			return out, present
		case "any":
			if len(e.args) == 0 {
				return nil, nil
			}
			branches := make([]map[string]string, len(e.args))
			branchPresent := make([]map[string]bool, len(e.args))
			for i, a := range e.args {
				branches[i], branchPresent[i] = eval(a)
			}
			out := map[string]string{}
			for _, s := range allSurfaces {
				var reasons []string
				allExcluded := true
				for _, b := range branches {
					r, ok := b[s]
					if !ok {
						allExcluded = false
						break
					}
					if !slices.Contains(reasons, r) {
						reasons = append(reasons, r)
					}
				}
				if allExcluded {
					out[s] = strings.Join(reasons, "; ")
				}
			}
			present := map[string]bool{}
			for k := range branchPresent[0] {
				allHave := true
				for _, bp := range branchPresent[1:] {
					if !bp[k] {
						allHave = false
						break
					}
				}
				if allHave {
					present[k] = true
				}
			}
			return out, present
		default:
			out := map[string]string{}
			present := map[string]bool{}
			for _, a := range e.args {
				subOut, subPresent := eval(a)
				mergeExcl(out, subOut)
				maps.Copy(present, subPresent)
			}
			applyJoint(out, present)
			return out, present
		}
	}
	excluded, _ := eval(root)
	var supported []string
	for _, s := range allSurfaces {
		if _, isExcl := excluded[s]; !isExcl {
			supported = append(supported, s)
		}
	}
	slices.Sort(supported)
	if len(excluded) == 0 {
		return supported, nil
	}
	return supported, excluded
}

// RuleFacts returns the sorted native facts transitively required by rule id.
func (p *Plan) RuleFacts(id string) []string {
	root := p.rules[id]
	if root == nil {
		return nil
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
	collect(root)
	return slices.Sorted(maps.Keys(required))
}

func formatFactLine(name string, sig []string, meta FactMeta) string {
	line := fmt.Sprintf("- `%s(%s)`", name, strings.Join(sig, ", "))
	if meta.Description != "" {
		line += " — " + meta.Description
	}
	if meta.UnknownWhen != "" {
		line += " (unknown when: " + meta.UnknownWhen + ")"
	}
	if len(meta.Surfaces) > 0 {
		line += " [surfaces: " + strings.Join(meta.Surfaces, ", ") + "]"
	}
	return line + "\n"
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
			if group.title == "Native facts" {
				if meta, ok := r.FactDocs[name]; ok && meta.Description != "" {
					b.WriteString(formatFactLine(name, group.sets[name], meta))
					continue
				}
			}
			fmt.Fprintf(&b, "- `%s(%s)`\n", name, strings.Join(group.sets[name], ", "))
		}
	}
	return b.String()
}

// ReferenceByQuestion groups registered facts by the authoring question they answer.
func (r Registry) ReferenceByQuestion() string {
	var b bytes.Buffer
	b.WriteString("# Query vocabulary by question\n\nSchema `" + SchemaVersion + "` using `" + OperatorVersion + "`.\n")
	byQ := map[string][]string{}
	for name := range r.Facts {
		q := "Other facts"
		if meta, ok := r.FactDocs[name]; ok && meta.Question != "" {
			q = meta.Question
		}
		byQ[q] = append(byQ[q], name)
	}
	for _, q := range slices.Sorted(maps.Keys(byQ)) {
		fmt.Fprintf(&b, "\n## %s\n\n", q)
		slices.Sort(byQ[q])
		for _, name := range byQ[q] {
			b.WriteString(formatFactLine(name, r.Facts[name], r.FactDocs[name]))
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
	example := mapping(obj{
		"name":          ref("text"),
		"surface":       ref("text"),
		"expect":        enum("match", "clear", "unknown"),
		"before":        obj{"type": "object", "minProperties": 1, "additionalProperties": obj{"type": "string"}},
		"files":         obj{"type": "object", "minProperties": 1, "additionalProperties": obj{"type": "string"}},
		"target":        ref("text"),
		"span":          ref("text"),
		"witness_type":  ref("text"),
		"witness_value": obj{"type": "string"},
	}, "name", "surface", "expect", "files")
	rule := mapping(obj{
		"id": pattern(ruleID.String()), "title": ref("text"), "scope": enum(slices.Sorted(maps.Keys(r.Scopes))...),
		"severity": enum("low", "medium", "high"), "claim": enum("cannot_fail", "admits"), "gate": obj{"type": "boolean"},
		"risk": ref("text"), "advice": ref("text"),
		"advice_variants": obj{"type": "object", "minProperties": 1, "additionalProperties": ref("text")},
		"select":          ref("selector"),
		"witness":         enum(slices.Sorted(maps.Keys(r.Witnesses))...),
		"examples":        seq(example),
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
