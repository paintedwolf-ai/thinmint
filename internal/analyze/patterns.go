package analyze

// Each clause is a conjunction. Any satisfied clause selects the rule.
type facts map[string]bool

func matches(when [][]string, f facts) bool {
clauses:
	for _, clause := range when {
		for _, key := range clause {
			if !f[key] {
				continue clauses
			}
		}
		return true
	}
	return false
}

func (c *Catalog) selectRule(scope string, f facts) *pattern {
	for _, p := range c.scopes[scope] {
		if matches(p.When, f) {
			return p
		}
	}
	return nil
}

// Facts describe operands independently of which rules consume them.
func assertion(original, e event, tracked map[string]bool) (facts, map[string]string) {
	f := facts{e.name: true, "bare": e.bare}
	fields := map[string]string{"predicate": e.name}
	if len(e.args) == 0 {
		return f, fields
	}
	a := e.args[0]
	fields["original"] = original.args[0].raw
	fields["left"] = a.key()
	f["left_call"] = a.kind == "call"
	for _, arg := range a.args {
		if _, ok := arg.stringValue(); ok {
			f["text_input"] = true
			break
		}
	}
	f["left_literal"] = original.args[0].literal()
	if len(e.args) != 2 {
		return f, fields
	}
	b := e.args[1]
	fields["right"] = b.key()
	f["right_call"] = b.kind == "call"
	f["right_literal"] = original.args[1].literal()
	f["same_identifier"] = original.args[0].kind == "id" && original.args[0].raw == original.args[1].raw
	f["same_expression"] = fields["left"] == fields["right"]
	if a.origin != nil && a.origin == b.origin {
		f["same_binding"] = true
		fields["binding"] = where(*a.origin)
	}
	if path, at := trackedRead(a, tracked); path != "" {
		f["tracked_read"] = true
		fields["read"], fields["path"] = where(at), path
	}
	if value, ok := b.stringValue(); ok {
		f["right_text"] = true
		f["empty_text"] = value == ""
		for _, arg := range a.args {
			if v, literal := arg.stringValue(); literal && v == value {
				f["argument_matches"] = true
				fields["argument"], fields["source"] = arg.raw, where(arg.at)
				break
			}
		}
	}
	return f, fields
}
