package analyze

func (c candidate) uniform(id, operand string) bool {
	if len(c.observations) == 0 {
		return false
	}
	var value string
	for i, o := range c.observations {
		if o.id != id {
			return false
		}
		if operand == "right" {
			if len(o.e.args) != 2 {
				return false
			}
			current := o.e.args[1].key()
			if i > 0 && current != value {
				return false
			}
			value = current
		}
	}
	return true
}

func (c candidate) severity(id string) string {
	p := c.catalog.Rules[id]
	if p.Promote != "" && c.uniform(id, p.Uniform) {
		return p.Promote
	}
	return p.Severity
}
