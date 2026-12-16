package graph

// A fresh, direct result can have a closed set of observations even if
// earlier setup calls have no summary. This says nothing about reaching
// the result, the effects of setup, or success of the full test.
func (t *Test) localResult(steps []instruction) *Value {
	if !t.Incomplete() || t.Skipped || t.HasWrites || len(t.Checks) == 0 || len(t.Checks) > 256 {
		return nil
	}
	for _, cause := range t.Reasons {
		switch cause {
		case "unresolved call", "unresolved qualified call", "opaque call body":
		default:
			return nil
		}
	}
	var result *Value
	opaqueUntil := t.opaqueEnd()
	for _, step := range steps {
		if step.unknown {
			return nil
		}
		if op := step.operation; op != nil {
			if result != nil {
				return nil
			}
			if op.End <= opaqueUntil {
				continue
			}
			if op.Path != t.Path || op.Start < opaqueUntil || len(op.Results) != 1 || len(op.Effects) != 0 || op.Configuration != nil {
				return nil
			}
			result = op.Results[0]
			if result.Unknown || result.MemberCall || result.Killed {
				return nil
			}
			for _, v := range result.Deps {
				switch v.Kind {
				case "number", "text", "bool", "null":
				default:
					return nil
				}
			}
			continue
		}
		c := step.check
		if c == nil || result == nil || c.Path != t.Path || len(c.Operands) == 0 || c.Operands[0] != result || len(c.Controls) > 0 || c.CallSite.Path != "" {
			return nil
		}
		for _, v := range c.Operands[1:] {
			switch v.Kind {
			case "number", "text", "bool", "null":
			default:
				return nil
			}
		}
	}
	return result
}
