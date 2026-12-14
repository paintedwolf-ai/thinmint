package analyze

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
)

//go:embed patterns.json
var definitions []byte

func Definitions() []byte { return bytes.Clone(definitions) }

type pattern struct {
	ID, Scope, Severity, Title, Risk, Advice string
	When, Gate                               [][]string
	Evidence, Family, Promote, Uniform       string
	Thin, Standalone, Observation            bool
	All, Require                             []string
	Substitute, Unless, Group                string
}

// Catalog is immutable while parser workers and the evaluator share it.
type Catalog struct {
	Rules  map[string]*pattern
	scopes map[string][]*pattern
}

var Default *Catalog

func init() {
	var err error
	Default, err = Compile(definitions)
	if err != nil {
		panic(err)
	}
}

var identifier = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_-]*$")
var placeholder = regexp.MustCompile("\\{([a-z_]+)\\}")

const assertionFacts = "constant interaction bare text_input present truthy variant equal contains excludes condition same_identifier same_expression same_binding left_literal right_literal left_call right_call right_text empty_text tracked_read argument_matches"
const changeFacts = "active skipped has_checks no_checks weaker strict_subset"

func Compile(data []byte) (*Catalog, error) {
	var rules []pattern
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rules); err != nil {
		return nil, err
	}
	if dec.Decode(new(any)) != io.EOF || len(rules) == 0 {
		return nil, fmt.Errorf("expected one nonempty pattern array")
	}
	c := &Catalog{map[string]*pattern{}, map[string][]*pattern{}}
	for i := range rules {
		p := &rules[i]
		if c.Rules[p.ID] != nil {
			return nil, fmt.Errorf("duplicate pattern %q", p.ID)
		}
		if err := p.validate(); err != nil {
			return nil, fmt.Errorf("pattern %q: %w", p.ID, err)
		}
		c.Rules[p.ID] = p
		c.scopes[p.Scope] = append(c.scopes[p.Scope], p)
	}
	for _, p := range rules {
		if p.Scope == "family" {
			for _, id := range p.All {
				if c.Rules[id] == nil || c.Rules[id].Scope != "assertion" {
					return nil, fmt.Errorf("%s: invalid assertion reference %q", p.ID, id)
				}
			}
		}
		if p.Unless != "" && (c.Rules[p.Unless] == nil || c.Rules[p.Unless].Scope != "assertion") {
			return nil, fmt.Errorf("%s: invalid assertion reference %q", p.ID, p.Unless)
		}
	}
	return c, nil
}

func oneOf(word, list string) bool { return slices.Contains(strings.Fields(list), word) }

func (p pattern) validate() error {
	if !identifier.MatchString(p.ID) || p.Title == "" || p.Risk == "" || p.Advice == "" || !oneOf(p.Severity, "low medium high") {
		return fmt.Errorf("invalid ID, severity or missing description")
	}
	assertionOptions := p.Gate != nil || p.Thin || p.Standalone || p.Family != "" || p.Evidence != "" || p.Promote != ""
	if p.Scope != "assertion" && assertionOptions {
		return fmt.Errorf("assertion options require assertion scope")
	}
	if p.Uniform != "" && p.Scope != "assertion" && p.Scope != "family" {
		return fmt.Errorf("uniform requires assertion or family scope")
	}
	if p.Scope != "cluster" && p.Group != "" {
		return fmt.Errorf("group requires cluster scope")
	}
	replacement := p.Scope == "test" || p.Scope == "call_variants"
	if !replacement && p.Scope != "family" && (p.All != nil || p.Require != nil) {
		return fmt.Errorf("all and require need a family or replacement")
	}
	if !replacement && (p.Substitute != "" || p.Unless != "" || p.Observation) {
		return fmt.Errorf("replacement options require test or call_variants")
	}
	if p.Scope != "assertion" && p.Scope != "change" && p.When != nil {
		return fmt.Errorf("when requires assertion or change")
	}
	switch p.Scope {
	case "assertion", "change":
		facts := changeFacts
		if p.Scope == "assertion" {
			facts = assertionFacts
			if p.Evidence == "" {
				return fmt.Errorf("missing evidence")
			}
			if p.Standalone && (p.Family == "" || p.Thin) {
				return fmt.Errorf("standalone requires a family and a non-thin assertion")
			}
			if p.Gate != nil && (!p.Standalone || len(p.Gate) == 0) {
				return fmt.Errorf("gate needs standalone and at least one clause")
			}
			if p.Promote != "" && !oneOf(p.Promote, "medium high") {
				return fmt.Errorf("invalid promotion")
			}
			if p.Uniform != "" && (p.Uniform != "right" || p.Promote == "") {
				return fmt.Errorf("uniform requires right operand and a promotion")
			}
			for _, key := range placeholder.FindAllStringSubmatch(p.Evidence, -1) {
				if !oneOf(key[1], "predicate original left right binding read path argument source") {
					return fmt.Errorf("unknown evidence field %q", key[1])
				}
			}
		}
		if len(p.When) == 0 {
			return fmt.Errorf("missing when")
		}
		for _, clause := range slices.Concat(p.When, p.Gate) {
			if len(clause) == 0 {
				return fmt.Errorf("empty clause")
			}
			for _, f := range clause {
				if !oneOf(f, facts) {
					return fmt.Errorf("unknown fact %q", f)
				}
			}
		}
	case "cluster":
		if !oneOf(p.Group, "exact variants") {
			return fmt.Errorf("unknown grouping %q", p.Group)
		}
	case "family":
		if len(p.All) == 0 || p.Uniform != "subject" {
			return fmt.Errorf("family requires assertion IDs and a uniform subject")
		}
		for _, id := range p.Require {
			if !slices.Contains(p.All, id) {
				return fmt.Errorf("required assertion %q excluded", id)
			}
		}
	case "test", "call_variants":
		if len(p.All) == 0 || !oneOf(p.Substitute, "empty argument constant") {
			return fmt.Errorf("missing predicates or invalid substitute")
		}
		for _, op := range p.All {
			if !oneOf(op, "equal contains excludes") {
				return fmt.Errorf("unknown predicate %q", op)
			}
		}
		for _, op := range p.Require {
			if !slices.Contains(p.All, op) {
				return fmt.Errorf("required predicate %q excluded", op)
			}
		}
	default:
		return fmt.Errorf("unknown scope %q", p.Scope)
	}
	return nil
}
