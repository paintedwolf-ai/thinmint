package graph

// hoistStaticChecks moves the checks that a compiler or type checker evaluates
// to the start of a test. They hold or fail wherever they are written, so no
// exit or uninvoked function can skip them.
func hoistStaticChecks(events []event) []event {
	static := map[Span]bool{}
	var hoisted []event
	eachEvent(events, func(e event) {
		if e.op == "check" && e.static && !static[e.at] {
			static[e.at] = true
			hoisted = append(hoisted, e)
		}
	})
	if len(hoisted) == 0 {
		return events
	}
	return append(hoisted, withoutStaticChecks(events)...)
}

func withoutStaticChecks(events []event) []event {
	var kept []event
	for _, e := range events {
		if e.op == "check" && e.static {
			continue
		}
		e.body, e.other, e.cleanup = withoutStaticChecks(e.body), withoutStaticChecks(e.other), withoutStaticChecks(e.cleanup)
		kept = append(kept, e)
	}
	return kept
}
