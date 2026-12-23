package lifecycle

import (
	"regexp"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// escape is code for a construct of one language that no other shares. It says
// whether a declaration that fits a convention has what the runner also asks
// for, and what that states. Each is described under Named escapes in
// docs/frontend.md.
type escape func(n syntax.Node) (*Printed, answer)

var escapes = map[string]escape{
	"go_example_output": goExampleOutput,
}

var (
	outputComment = regexp.MustCompile(`(?i)^\s*(unordered )?output:`)
	mayBeOutput   = regexp.MustCompile(`(?i)(//|/\*)\s*(unordered )?output:`)
	blankLine     = regexp.MustCompile(`\n[ \t]*\n`)
)

// goExampleOutput reads the comment that ends an example. go test runs an
// example only if the last comment in it states the output.
func goExampleOutput(n syntax.Node) (*Printed, answer) {
	body := n.One(syntax.PartBody)
	if !body.Valid() || len(n.All(syntax.PartParameters)) > 0 {
		return nil, no
	}
	source := n.Tree().Source(body.Span())
	rest := strings.TrimPrefix(source, "{")
	if items := body.All(syntax.PartItems); len(items) > 0 {
		// Only comments can stand between the last statement and the brace.
		rest = source[items[len(items)-1].Span().End-body.Span().Start:]
		if note, after, ok := strings.Cut(rest, "\n"); ok && strings.TrimSpace(after) != "}" && strings.TrimSpace(note) != "" {
			rest = after // a comment beside the statement stands by itself
		}
	}
	rest = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "}"))
	groups := blankLine.Split(rest, -1)
	text := uncommented(groups[len(groups)-1])
	at := outputComment.FindStringSubmatchIndex(text)
	switch {
	case at != nil:
		return &Printed{Text: strings.TrimSpace(text[at[1]:]), AnyOrder: at[2] >= 0}, yes
	case rest == "" && mayBeOutput.MatchString(source):
		return nil, unsettled // code follows the comment, or text only looks like one
	}
	return nil, no
}

func uncommented(s string) string {
	if inner, ok := strings.CutPrefix(s, "/*"); ok {
		return strings.TrimSuffix(inner, "*/")
	}
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(line), "//"), " ")
	}
	return strings.Join(lines, "\n")
}
