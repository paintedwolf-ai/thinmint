package analyze

type Rule struct{ Title, Risk, Advice string }

var Rules = map[string]Rule{
	"T101": {"Implementation text", "A comment can satisfy a positive search. An alias can evade a ban.", "Exercise the behavior or inspect resolved symbols for a structural policy."},
	"T102": {"Member name coupling", "A rename may break the test with no behavior change.", "Check the public behavior unless this name is part of a contract."},
	"T103": {"Presence only", "A present but incorrect value can pass.", "Check a consumer-visible property or verify that presence itself is required."},
	"T201": {"Product wording", "Equivalent wording can break the check.", "Prefer an error type or observable state unless exact copy is contractual."},
	"T202": {"Prompt wording", "The text can exist while the instruction is ineffective.", "Check the underlying decision or structured inputs across cases."},
	"T203": {"Presentation coupling", "A style refactor can preserve the interaction and break this assertion.", "Check the interaction or accessible result."},
	"T301": {"Input echo", "Returning the input verbatim may satisfy this check.", "Verify the transformation across inputs, including invalid cases."},
	"T302": {"Circular expectation", "The same faulty operation can produce both sides.", "Derive the expected property independently. Check whether repeatability is intentional."},
	"T303": {"Mock echo", "Calling the mock directly can return the asserted value.", "Check the production decision that depends on the response."},
	"T304": {"Interaction only", "Calls can be issued while their results are discarded.", "Verify an outcome unless the interaction is itself the required effect."},
	"T401": {"Incident-specific candidate", "The original example can pass while a nearby case fails.", "Identify the general rule and retain the incident as an input where useful."},
	"T402": {"Repeated assertion", "Several tests may preserve the same narrow guarantee.", "Compare setup and entry points before consolidating."},
	"T403": {"Related examples", "Repeated examples may leave a shared boundary unexamined.", "Identify a common property and exercise it over valid, boundary and invalid inputs."},
	"T501": {"Less specific assertion", "A value can exist while being incorrect.", "Compare the old and new requirements for the same operand."},
	"T502": {"Direct checks disappeared", "The operation may now run without examining its result.", "Check for a replacement assertion in helpers or another test."},
	"T503": {"New skip marker", "The test may no longer exercise its checks.", "Check the skip condition and where the requirement is still checked."},
	"T404": {"Identical operands", "A self-comparison can be independent of the operation's correctness.", "Compare against an independent value. Check for intentional NaN detection."},
}

func (c candidate) finding(a observation) Finding {
	r := Rules[a.rule]
	return Finding{Observed: a.expanded, Checks: c.checks, Language: c.u.lang, location: a.at, Rule: a.rule, Confidence: a.level, Test: c.u.name, Expression: a.expr, Evidence: a.detail, Counterexample: r.Risk, Recommendation: r.Advice}
}
