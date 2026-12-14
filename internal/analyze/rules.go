package analyze

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type Finding struct {
	location
	Observed       string   `json:"expanded_expression"`
	Checks         int      `json:"recognized_checks"`
	Language       string   `json:"language"`
	Rule           string   `json:"rule"`
	Confidence     string   `json:"confidence"`
	Test           string   `json:"test"`
	Expression     string   `json:"expression"`
	Evidence       string   `json:"evidence"`
	Counterexample string   `json:"counterexample"`
	Recommendation string   `json:"recommendation"`
	Related        []string `json:"related,omitempty"`
}
type observation struct {
	at                                                  location
	expr, detail, rule, level, subject, shape, expanded string
}
type candidate struct {
	u            *unit
	checks       int
	observations []observation
}

func where(l location) string { return fmt.Sprintf("%s:%d", l.Path, l.Line) }
func compact(v string) string {
	v = strings.Join(strings.Fields(v), " ")
	if len(v) > 320 {
		return string([]rune(v)[:min(len([]rune(v)), 320)]) + "…"
	}
	return v
}

var number = regexp.MustCompile(`\b[0-9]+(?:\.[0-9]+)?\b`)

func shape(v string) string {
	return number.ReplaceAllString(literal.ReplaceAllString(v, "#"), "#")
}

var (
	simpleComparison = regexp.MustCompile(`^([^=!<>]+?)\s*(?:==|!=)\s*([^=!<>]+)$`)
	scalar           = regexp.MustCompile(`(?i)(?:queryselector|getby|findby|\.current|\.get\(|document\.|screen\.|render\(|time\.|\.load\(|\.now\()`)
	search           = regexp.MustCompile(`(?i)(?:\b(?:contains|assertcontains|toContain|assertIn|includes)\b|\s+in\s+)`)

	containment = regexp.MustCompile(`(?i)(?:\b(?:[a-z]*contains?|hasprefix|hassuffix|indexof|includes|matchstring|startswith|endswith|assertin|assertnotin|assertregex|tomatch|tohaveTextContent)\b|\s(?:not )?in\s)`)
	equality    = regexp.MustCompile(`(?:==|!=|\b(?:Equalf?|NotEqual|assertEqual|assertNotEqual|assert_eq|assert_ne|strictEqual|equal|toEqual|toStrictEqual|toBe|toMatchObject)\b)`)
	prompt      = regexp.MustCompile(`(?i)(?:prompt|system_message|systemInstruction|instructions\b)`)
	prose       = regexp.MustCompile(`(?i)(?:\.error\(\)|\.message\b|\.stderr\b|\.textcontent\b|\.innertext\b|bytext\(|tohavetext|tothrow|assertraisesregex|str\(err)`)
	display     = regexp.MustCompile(`(?i)(?:\.innerhtml|\.outerhtml|\.classname\b|tohaveclass|tohavestyle|tobevisible\(.*class|\.style\.)`)
	existence   = regexp.MustCompile(`(?i)\b(?:hasattr|hasownproperty|fieldbyname|methodbyname|tohaveproperty|tobedefined|tobeinthedocument|assertisnotnone)\b`)
	interaction = regexp.MustCompile(`(?i)interaction|tohavebeen(?:called|lastcalled|nthcalled)|assert_called|assert_not_called|assertnumberofcalls|assertcalled`)
	internal    = regexp.MustCompile(`(?i)(?:methodbyname|fieldbyname|getattr|hasattr)\s*\(`)
	generated   = regexp.MustCompile(`(?:\b(?:String|string|str|bytes|len|Error|Errorf|Contains|HasPrefix|HasSuffix|ToLower|TrimSpace|Sprintf|Join|Path|ReadFile|read_text|readFileSync|includes|contains|unwrap|expect|clone|to_string|assert|Equal|NotEqual|True|False)\b)$`)
)

func subject(v string) string {
	for _, m := range callName.FindAllStringSubmatch(literal.ReplaceAllString(v, ""), -1) {
		if !generated.MatchString(m[1]) {
			return m[1]
		}
	}
	return ""
}
func inspect(f flow, e event) observation {
	args := e.args
	if len(args) > 2 {
		args = args[:2]
	}
	if e.name == "assert" || e.name == "failIf" || e.name == "True" || e.name == "False" || e.name == "assertTrue" || e.name == "assertFalse" {
		args = args[:1]
	}
	expr := e.name + "(" + strings.Join(args, ", ") + ")"
	expanded := make([]string, len(args))
	for i, a := range args {
		expanded[i] = f.expand(a)
	}
	v := strings.Join(expanded, ", ")
	a := observation{at: e.at, expr: compact(expr), expanded: compact(v), level: "medium"}
	a.subject = subject(v)
	a.shape = e.name + ":" + shape(v)
	clean := literal.ReplaceAllString(expr, "")
	code := literal.ReplaceAllString(e.name+" "+v, "")
	// Inspect the selected field, not unrelated prose inside the setup.
	surface := clean
	for _, arg := range args {
		if ident.MatchString(arg) && len(f.vars[arg]) < 128 {
			surface += " " + literal.ReplaceAllString(f.vars[arg], "")
		}
	}
	lits := literal.FindAllString(strings.Join(args, " "), -1)
	hasText := false
	for _, l := range lits {
		if len(trim(l)) > 1 {
			hasText = true
		}
	}
	compare := containment.MatchString(clean) || equality.MatchString(clean)
	set := func(id, detail string) observation { a.rule = id; a.detail = detail; return a }
	if interaction.MatchString(clean) {
		return set("T304", "The check observes calls to a collaborator.")
	}
	if identical(args, clean) {
		a.level = "high"
		return set("T404", "Both operands are the same directly referenced value.")
	}
	if equality.MatchString(clean) && !scalar.MatchString(code) && !strings.Contains(clean, "&&") && !strings.Contains(clean, "||") {
		operands := args
		if len(args) == 1 {
			if m := simpleComparison.FindStringSubmatch(args[0]); m != nil {
				operands = []string{strings.TrimSpace(m[1]), strings.TrimSpace(m[2])}
			}
		}
		if len(operands) == 2 {
			lhs, rhs := f.expand(operands[0]), f.expand(operands[1])
			if lhs == rhs && len(lhs) < 240 && subject(lhs) != "" {
				if !ident.MatchString(operands[0]) || !ident.MatchString(operands[1]) {
					a.level = "low"
				}
				return set("T302", "Both operands trace to "+compact(lhs)+". Check for intentional observations at different times.")
			}
		}
	}
	if containment.MatchString(clean) {
		if p := f.sourceFile(e.at.Path, v); p != "" {
			a.level = "high"
			return set("T101", "A textual check reads tracked implementation "+p+".")
		}
	}
	if internal.MatchString(clean) && hasText {
		return set("T102", "Reflection selects a member by its literal name.")
	}
	if existence.MatchString(clean) {
		return set("T103", "The assertion checks presence or definition.")
	}
	if display.MatchString(surface) && hasText {
		return set("T203", "The check depends on a rendering or styling detail.")
	}
	for _, l := range lits {
		if len(trim(l)) < 3 {
			continue
		}
		for name, value := range f.mocks {
			if strings.TrimSpace(value) == l && (strings.Contains(code, name+"(") || strings.Contains(clean, name+"(")) {
				return set("T303", "Mock "+name+" supplies the asserted value "+l+".")
			}
		}
	}
	if strings.HasPrefix(e.name, ".") && len(args) > 1 && !literal.MatchString(args[1]) && !strings.Contains(clean, "ByText(") {
		hasText = false
	}
	if hasText && (compare || prose.MatchString(surface)) {
		if prompt.MatchString(surface) {
			return set("T202", "A literal is checked against prompt-related text.")
		}
		if prose.MatchString(surface) {
			return set("T201", "A literal is checked against human-facing text.")
		}
	}
	if search.MatchString(clean) && !strings.Contains(clean, "||") && !strings.Contains(clean, "&&") && len(lits) == 1 && len(trim(lits[0])) >= 3 && a.subject != "" {
		for i, arg := range args {
			if expanded[i] == arg || len(expanded[i]) > 512 || strings.Contains(arg, "=>") {
				continue
			}
			if strings.Count(expanded[i], lits[0]) > strings.Count(arg, lits[0]) && directArgument(expanded[i], a.subject, lits[0]) {
				if !strings.Contains(clean, "not in") && !strings.Contains(clean, ".not.") && !strings.Contains(clean, "Not") && !(e.name == "failIf" && !strings.HasPrefix(strings.TrimSpace(arg), "!")) {
					return set("T301", "The producer "+a.subject+" receives the same literal "+lits[0]+" that the assertion searches for.")
				}
			}
		}
	}
	return a
}
func directArgument(expr, subject, want string) bool {
	_, tail, found := strings.Cut(expr, subject+"(")
	return found && slices.Contains(splitArgs(tail), want)
}

func identical(args []string, clean string) bool {
	if len(args) == 2 && equality.MatchString(clean) {
		return args[0] == args[1] && ident.MatchString(args[0])
	}
	if len(args) != 1 {
		return false
	}
	for _, op := range []string{"==", "!="} {
		a, b, ok := strings.Cut(args[0], op)
		if ok && strings.TrimSpace(a) == strings.TrimSpace(b) && ident.MatchString(strings.TrimSpace(a)) {
			return true
		}
	}
	return false
}
