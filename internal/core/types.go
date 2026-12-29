// Package core analyzes test files one file at a time for T405, T409, T410, and T411.
package core

import (
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Check is one recognized assertion or test check found in a single file.
type Check struct {
	Path     string
	Function string
	Span     syntax.Span
	Text     string
	Library  string // e.g. "assert", "unittest", "django.test", "pytest"
	Language string // "py", "go", "js", "ts", "tsx", "rs"

	// Set when the enclosing function (or module) contains unreadable parse loss.
	// EvaluateChecks emits no findings for Unread checks regardless of rule.
	Unread bool

	// T405 facts: the checked expression itself proves the check always passes,
	// under the four supported forms, plus a short human-readable reason.
	ConstantTrue   bool
	ConstantReason string

	// T409 facts (Python only): direct trailing check inside a recognized
	// expected-error block that reads the block's `as <name>` binding.
	InExpectedErrorBlock          bool
	TrailingCheck                 bool
	HasPriorStmtInBlock           bool
	ReadsCaughtError              bool
	CaughtErrorReassignedOrUnread bool

	// T411 facts: a check whose result is discarded as a standalone statement.
	DiscardedCheck  bool
	DiscardedReason string

	// T410 facts: a check inside an error handler where no other check guards the passing path.
	ErrorHandlerOnly   bool
	ErrorHandlerReason string
}

// Finding is one emitted T405 or T409 finding.
type Finding struct {
	RuleID    string `json:"rule"`
	Title     string `json:"title"`
	Risk      string `json:"risk"`
	Advice    string `json:"advice"`
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Column    int    `json:"column"`
	CheckText string `json:"check"`
	Reason    string `json:"reason,omitempty"`
	Function  string `json:"function,omitempty"`
	Status    string `json:"status,omitempty"` // "", "new", "old", "acknowledged", "allowed"
}

// Unread records a file that could not be parsed, was not judged, or had no recognized check.
type Unread struct {
	Path      string `json:"path"`
	Reason    string `json:"reason"`
	NotJudged bool   `json:"not_judged,omitempty"`
}

// Report is the result of scanning one or more files.
type Report struct {
	Findings         []Finding `json:"findings"`
	Unread           []Unread  `json:"unread,omitempty"`
	FilesScanned     int       `json:"files_scanned"`
	ChecksRecognized int       `json:"checks_recognized"`
}

// Ack accepts a finding identified by rule ID, file path, and normalized check text.
type Ack struct {
	Rule string `json:"rule" doc:"rule,required"`
	Path string `json:"path" doc:"path,required"`
	Text string `json:"text" doc:"text,required"`
}

// NormalizeText collapses internal whitespace runs for comparison and acks.
func NormalizeText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

const (
	// ReasonNoCheckRecognized is emitted when a test file yields no recognized check.
	ReasonNoCheckRecognized = "no check recognized in this file"
)
