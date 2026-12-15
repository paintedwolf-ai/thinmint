package engine

import "github.com/paintedwolf-ai/thin/internal/graph"

// A value strategy owns both candidate construction and validation. A
// rejected candidate is inconclusive, so negation cannot manufacture a hit.
type valueStrategy struct {
	operand    string
	modes      []string
	assumption string
	replay     func(*graph.Test, *graph.Value, string) (answer, bool)
}

var valueStrategies = map[string]valueStrategy{
	"accepts_text":     {"TextSubstitute", []string{"identity", "first_only", "duplicate", "reversed", "empty"}, "Assume standard string operations on a text result, including when the type is unresolved. Replay covers the direct observations of this binding.", textReplacement},
	"accepts_sequence": {"SequenceSubstitute", []string{"first_only", "duplicate", "reversed", "empty", "discard_previous"}, "Assume standard ordered sequence semantics. Replay concerns the modeled checks on this result.", sequenceReplacement},
	"accepts_state":    {"StateSubstitute", []string{"unchanged", "discard_previous"}, "Assume ordinary keys with the input record shape. Replay covers observed fields at the call boundary only.", stateReplacement},
	"accepts_outcome":  {"OutcomeSubstitute", []string{"wrong_failure", "unrelated"}, "Replay concerns the observed outcome. Runtime contracts may further constrain the value.", outcomeReplacement},
}
