package core

// T409 (Check after expected error, Python only) finds trailing direct checks
// inside a recognized expected-error `with` block (`pytest.raises`,
// `assertRaises`, `assertRaisesRegex`, `assertRaisesMessage` with `as <name>`)
// that read the caught error name after a prior statement:
//
//	with pytest.raises(ValueError) as exc:
//	    parse("bad")
//	    assert "bad" in str(exc.value)
//
// Quiet if the caught name is reassigned (not via attribute/index write), the
// block contains an unreadable or opaque node, the class base is unknown from
// the file, or the check does not read the name.
var ruleT409 = coreRule{
	id:     "T409",
	title:  "Check after expected error",
	risk:   "The expected error exits the block before this trailing check runs in a passing test.",
	advice: "Move the check outside the expected-error block so it runs after the error is caught.",
	match: func(c *Check) (bool, string) {
		ok := c.InExpectedErrorBlock && c.TrailingCheck && c.HasPriorStmtInBlock &&
			c.ReadsCaughtError && !c.CaughtErrorReassignedOrUnread
		return ok, ""
	},
}
