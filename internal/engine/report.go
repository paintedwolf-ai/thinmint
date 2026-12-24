package engine

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

type Report struct {
	Diagnostics           []Diagnostic `json:"-"`
	baseFindingIDs        map[string]bool
	unprovenNew           map[string]bool
	failed                map[*graph.Test]bool // a defect stopped a step of their analysis
	fullGated             []Finding
	fullGatedSet          bool
	Run                   Run                   `json:"run"`
	Groups                []*Group              `json:"groups"`
	Acknowledged          []AcknowledgedFinding `json:"acknowledged,omitempty"`
	StaleAcknowledgements []Acknowledgement     `json:"stale_acknowledgements,omitempty"`
	AddedAcknowledgements []Acknowledgement     `json:"added_acknowledgements,omitempty"`
	Resolved              []ResolvedFinding     `json:"resolved,omitempty"`
	NewlyUnresolved       []UnresolvedChange    `json:"newly_unresolved,omitempty"`
	DiagnosticsSummary    *Breakdown            `json:"diagnostics,omitempty"`
}
type ResolvedFinding struct {
	ID     string     `json:"id"`
	RuleID string     `json:"rule_id"`
	Title  string     `json:"title"`
	Claim  string     `json:"claim"`
	Test   string     `json:"test"`
	Span   graph.Span `json:"span"`
}
type UnresolvedChange struct {
	Test    string     `json:"test"`
	Span    graph.Span `json:"span"`
	Reasons []string   `json:"reasons,omitempty"`
}
type UnknownSummary struct {
	Extents map[string]int `json:"extents"`
	Causes  map[string]int `json:"causes"`
	Open    map[string]int `json:"open,omitempty"` // by rule and by what its answer waits for
}

func (u *UnknownSummary) wait(what string, n int) {
	if u.Open == nil {
		u.Open = map[string]int{}
	}
	u.Open[what] += n
}

// undecided counts answers that a rule left open, with what they wait for. It is
// the only way to count one, so none is without a name.
func (r *Report) undecided(n int, open ...query.Gap) {
	r.Run.Unknown += n
	if n > 0 && len(open) == 0 {
		open = []query.Gap{{Name: query.NoReason}}
	}
	for _, gap := range open {
		r.Run.Unknowns.wait(gap.Rule+": "+gap.Name, 1)
	}
}

type Run struct {
	Schema                 string             `json:"schema"`
	Version                string             `json:"version"`
	OperatorVersion        string             `json:"operator_version"`
	Source                 string             `json:"source_digest"`
	Base                   string             `json:"base,omitempty"`
	Request                *Request           `json:"request"`
	UnanalyzedPaths        []Unanalyzed       `json:"unanalyzed_paths"`
	Errors                 []Unanalyzed       `json:"errors,omitempty"`
	PossibleTests          []Unanalyzed       `json:"possible_tests,omitempty"` // files that were read and may hold tests that were not recognized
	Unsupported            []UnsupportedFiles `json:"unsupported,omitempty"`
	WithoutTests           []string           `json:"-"` // named paths known to hold no tests
	Catalog                string             `json:"catalog_digest"`
	Pack                   *query.Pack        `json:"pack,omitempty"`
	Frameworks             string             `json:"frameworks_digest"`
	Files                  int                `json:"files"`
	Support                int                `json:"support_files"`
	Tests                  int                `json:"tests"`
	Checks                 int                `json:"checks"`
	Skipped                int                `json:"skipped"`
	Unrecognized           int                `json:"unrecognized"`
	Unresolved             int                `json:"unresolved_tests"`
	Unknown                int                `json:"unknown_relations"`
	Truncated              int                `json:"truncated"`
	OmittedGroups          int                `json:"omitted_groups,omitempty"`
	Acknowledged           int                `json:"acknowledged,omitempty"`
	AcknowledgedCertain    int                `json:"acknowledged_cannot_fail,omitempty"`
	StaleAcknowledgements  int                `json:"stale_acknowledgements,omitempty"`
	UncommittedTestChanges bool               `json:"uncommitted_test_changes,omitempty"`
	Unknowns               UnknownSummary     `json:"unknowns"`
	Warnings               []string           `json:"warnings"`
	Languages              map[string]int     `json:"languages"`
	Before                 map[string]int     `json:"before_filter"`
	After                  map[string]int     `json:"after_filter"`
	GateCut                bool               `json:"-"`
	cuts                   map[query.Limit]*cut
}
type Group struct {
	Change        string `json:"change,omitempty"`
	Incomplete    bool   `json:"incomplete,omitempty"`
	AmbiguousBase bool   `json:"ambiguous_base,omitempty"`
	trace         *operationTrace
	ID            string            `json:"id"`
	Test          string            `json:"test"`
	Language      string            `json:"language"`
	Declaration   graph.Span        `json:"declaration"`
	Severity      string            `json:"severity"`
	Checks        int               `json:"checks"`
	Reasons       []string          `json:"limitations,omitempty"`
	causes        map[string]string // of a reason that names a rule, what it is counted under
	Findings      []Finding         `json:"findings"`
}

// because adds a reason, and the cause that it is counted under.
func (g *Group) because(reason, cause string) {
	g.Reasons = append(slices.Clone(g.Reasons), reason)
	if g.causes == nil {
		g.causes = map[string]string{}
	}
	g.causes[reason] = cause
}

type Finding struct {
	ReplayScope      string `json:"replay_scope,omitempty"`
	iterationTarget  string
	loopKeys         []string
	dedupKey         string
	occurrence       string        // subject and ordinal across revisions
	key              string        // coarse binding for comparison with unknown candidates
	cases            []*graph.Test // declarations covered by a family or table claim
	unkeyed          bool          // input identity depends on declaration syntax
	whole            bool          // the claim covers the cases together
	Binding          string        `json:"binding,omitempty"`
	ID               string        `json:"id"`
	Rule             query.Rule    `json:"rule"`
	Evidence         string        `json:"evidence"`
	Recommendation   string        `json:"recommendation,omitempty"`
	RecommendedCheck string        `json:"recommended_check,omitempty"`
	AdviceVariant    string        `json:"advice_variant,omitempty"`
	Span             graph.Span    `json:"span"`
	Related          []graph.Span  `json:"related,omitempty"`
	Omitted          int           `json:"omitted,omitempty"`
	BaseUnknown      bool          `json:"base_unknown,omitempty"` // the comparison cannot tell whether this is new
	Witness          *Witness      `json:"witness,omitempty"`
	Proof            []query.Step  `json:"proof,omitempty"`
	// Assumed is what the finding relies on without evidence in the source. Such
	// a finding never fails the gate.
	Assumed []graph.Assumption `json:"assumed,omitempty"`
}
type Witness struct {
	traceText      bool   // observation_trace carries an alternative whose type differs from the witness
	Type           string `json:"type"`
	Value          string `json:"value"`
	Validated      bool   `json:"validated,omitempty"`
	ValidatedValue string `json:"validated_value,omitempty"`
	Cause          string `json:"cause,omitempty"`
	RejectingKind  string `json:"rejecting_kind,omitempty"`
	GroundSite     string `json:"ground_site,omitempty"`
	SecondSite     string `json:"second_site,omitempty"`
	CallName       string `json:"call_name,omitempty"`
	Assumptions    string `json:"assumptions"`
}

var Version = "local"
