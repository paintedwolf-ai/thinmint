package query

import (
	"strings"
	"testing"
)

func fileReg() Registry {
	return Registry{
		Scopes: map[string]map[string]string{
			"file": {"file": "File"},
		},
		Fields: map[string]map[string]string{
			"File":  {"checks": "[]Check"},
			"Check": {},
		},
		Facts: map[string][]string{
			"flag": {"Check"},
		},
	}
}

// 593.3: Unknown fact, misspelled field, and wrong type are rejected with file and line.
func TestCompileErrorsIncludeFileAndLine(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "unknown_fact",
			yaml: `schema: thinmint.rules/v1
rules:
- id: R1
  title: Bad fact
  select:
    from: file.checks
    as: item
    where:
      fact: [no_such_fact, item]
  risk: r
  advice: a
`,
			want: "rules/bad.yaml:9:",
		},
		{
			name: "misspelled_field",
			yaml: `schema: thinmint.rules/v1
rules:
- id: R1
  title: Bad field
  select:
    from: file.cheks
    as: item
    where:
      fact: [flag, item]
  risk: r
  advice: a
`,
			want: "rules/bad.yaml:6:",
		},
		{
			name: "wrong_type",
			yaml: `schema: thinmint.rules/v1
rules:
- id: R1
  title: Bad type
  select:
    from: file.checks
    as: item
    where:
      fact: [flag, file]
  risk: r
  advice: a
`,
			want: "rules/bad.yaml:9:",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Compile([]Source{{Name: "rules/bad.yaml", Data: []byte(tc.yaml)}}, fileReg())
			if err == nil {
				t.Fatalf("expected compile error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %q", tc.want, err.Error())
			}
		})
	}
}

// 593.3: unknown stays unknown under not, any (with false), and all (with true).
func TestUnknownPreservedUnderLogicalOperators(t *testing.T) {
	eval := func(where string) Truth {
		t.Helper()
		src := "schema: thinmint.rules/v1\nrules:\n- id: R1\n  title: T\n  select:\n    from: file.checks\n    as: item\n    where:\n      " + where + "\n  risk: r\n  advice: a\n"
		plan, err := Compile([]Source{{Name: "rules/u.yaml", Data: []byte(src)}}, fileReg())
		if err != nil {
			t.Fatalf("Compile: %v", err)
		}
		fileNode := &Node{ID: "f0", Fields: map[string]any{"checks": []*Node{{ID: "c0"}}}}
		res := plan.Eval("file", map[string]any{"file": fileNode}, func(string, []any) Truth { return Unknown })
		return outcome(res)
	}
	if got := eval("not: {fact: [flag, item]}"); got != Unknown {
		t.Fatalf("not(unknown) = %s, want unknown", got)
	}
	if got := eval("any: [{fact: [flag, item]}, {not: {fact: [flag, item]}}]"); got != Unknown {
		t.Fatalf("any(unknown, unknown) = %s, want unknown", got)
	}
	if got := eval("all: [{fact: [flag, item]}, {not: {fact: [flag, item]}}]"); got != Unknown {
		t.Fatalf("all(unknown, unknown) = %s, want unknown", got)
	}
}
