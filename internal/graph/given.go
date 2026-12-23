package graph

// notGiven lists the facts that lowering does not produce yet. Their zero value
// looks like a no. An entry goes when lowering fills the field.
var notGiven = map[string]bool{
	"Check.Message":           true,
	"Loop.Truncating":         true,
	"Operation.AsyncResponse": true,
	"Operation.Configuration": true,
	"Operation.Effects":       true,
	"Operation.Returned":      true,
	"Region.Settled":          true,
	"Summary.Outputs":         true,
	"Value.DoubleAutoMembers": true,
	"Value.DoubleConfigured":  true,
	"Value.IterSources":       true,
}

// Given reports whether lowering fills a field of a fact, as in
// "Operation.Effects". If it does not, a reader must take the zero value of the
// field as unknown.
func Given(field string) bool { return !notGiven[field] }
