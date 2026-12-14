package analyze

// Severity describes the evidence on recognized predicates, never the value
// of removing the test. No source-length or name signals enter this decision.
func (c candidate) severity(id string) string {
	switch id {
	case "T404", "T405", "T501":
		return "high"
	case "T301":
		// One producer argument can satisfy every recognized assertion.
		var argument string
		for _, o := range c.observations {
			if o.id != "T301" {
				return "low"
			}
			current := o.e.args[1].key()
			if argument != "" && argument != current {
				return "low"
			}
			argument = current
		}
		return "high"
	case "T101":
		for _, o := range c.observations {
			if o.id != "T101" {
				return "low"
			}
		}
		return "medium"
	case "T502", "T503":
		return "medium"
	default:
		return "low"
	}
}
