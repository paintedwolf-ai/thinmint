package lower

import "sync/atomic"

// Counts is for one measurement.
var Counts struct{ Pushes, Copied, Frames, Merges, MergedPaths, MostPaths, Choices, Events, Summaries, Exits, Joined, MostFlows atomic.Int64 }
