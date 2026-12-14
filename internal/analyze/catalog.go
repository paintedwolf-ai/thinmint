package analyze

type Rule struct{ Title, Risk, Advice string }

var Rules = map[string]Rule{
	"T101": {"File text assertion", "A comment can satisfy a text search without implementing the behavior.", "Verify the required behavior or a structural constraint."},
	"T103": {"Presence check", "An unrelated present value can satisfy this assertion.", "Check whether presence is the whole contract."},
	"T201": {"Literal membership", "A value containing the literal and unrelated content can pass.", "Review the property that actually matters to the consumer."},
	"T301": {"Input echo", "Returning the supplied argument unchanged satisfies this membership check.", "Check what transformation the operation must perform."},
	"T302": {"Identical calls", "Both calls can return the same wrong result.", "Check for intentional repeatability or state transitions."},
	"T304": {"Interaction assertion", "Calling the collaborator may suffice even when its result is ignored.", "Check whether the call itself is the required effect."},
	"T402": {"Repeated expression", "Identical expressions can run with different setup.", "Compare inputs and contracts before consolidating."},
	"T403": {"Literal variants", "These assertions differ in literal operands.", "Look for a common invariant over the cases."},
	"T404": {"Self comparison", "Both operands reference the same identifier.", "Check for intentional self-comparison such as NaN handling."},
	"T405": {"Constant assertion", "No runtime result supplies either operand.", "Check the production result."},
	"T501": {"Less specific assertion", "The new comparison admits a value excluded by the previous equality.", "Review the change in the accepted result set."},
	"T502": {"Direct checks disappeared", "A result may now go unchecked.", "Look for a replacement in a helper or another test."},
	"T503": {"Skip marker added", "The test may no longer exercise its checks.", "Verify the skip condition."},
}
