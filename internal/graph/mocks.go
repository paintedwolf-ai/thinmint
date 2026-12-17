package graph

import "strings"

// Constructor bindings link a particular local callable to its configuration.
// Avoid assuming arbitrary chains or extra keywords leave the response intact.
func (b *builder) mockAssignment(left, right *node, at Span) (event, bool) {
	if kind(left) != "identifier" || (kind(right) != "call_expression" && kind(right) != "call") {
		return event{}, false
	}
	fn := field(right, "function")
	args := children(field(right, "arguments"))
	if len(args) != 1 {
		return event{}, false
	}
	setup := event{at: at, op: "mock", name: b.text(left), declare: true}
	base, _, _ := strings.Cut(b.text(fn), ".")
	if b.shadow[base] {
		return event{}, false
	}
	switch b.lang {
	case "py":
		switch b.text(fn) {
		case "Mock", "MagicMock", "unittest.mock.Mock", "unittest.mock.MagicMock", "mock.Mock", "mock.MagicMock":
		default:
			return event{}, false
		}
		if kind(args[0]) != "keyword_argument" || b.text(field(args[0], "name")) != "return_value" {
			return event{}, false
		}
		setup.args = []term{b.term(field(args[0], "value"), 0)}
	case "js", "ts", "tsx":
		if kind(fn) != "member_expression" {
			return event{}, false
		}
		constructor := field(fn, "object")
		if kind(constructor) != "call_expression" || len(children(field(constructor, "arguments"))) != 0 {
			return event{}, false
		}
		switch b.text(field(constructor, "function")) {
		case "vi.fn", "jest.fn":
		default:
			return event{}, false
		}
		setup.variant = b.text(field(fn, "property"))
		if setup.variant != "mockReturnValue" && setup.variant != "mockResolvedValue" {
			return event{}, false
		}
		setup.args = b.terms(args, 0)
	default:
		return event{}, false
	}
	return setup, true
}

func (f *frame) setupMock(e event) {
	f.state++
	if len(e.args) != 1 {
		delete(f.mocks, f.vars[e.name])
		f.test.constructUnknown("unsupported mock arguments", e.at)
		return
	}
	arg := f.resolve(e.args[0])
	v := &Value{Span: e.at, Kind: "call", Name: e.name, Raw: e.name, Args: []*Value{arg}, Deps: []*Value{arg}}
	o := &Operation{Span: e.at, Name: e.name, MockSetup: true, Arguments: v.Args, Results: []*Value{v}, AsyncResponse: e.variant == "mockResolvedValue"}
	v.Origin = o
	// Keep the configuration attached to the receiver through aliases.
	receiver := f.vars[e.name]
	if e.declare || receiver == nil {
		receiver = v
		f.vars[e.name] = v
	}
	if !receiver.Unknown {
		f.mocks[receiver] = v
	}
	f.add(v)
	f.test.Operations = append(f.test.Operations, o)
	f.steps = append(f.steps, instruction{at: e.at, operation: o})
}
