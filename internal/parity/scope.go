package parity

import (
	"fmt"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// hiddenReasons lists requests that keep existing findings out of a report, or
// that make the two reports answer different questions. Neither permits a
// claim about the findings that are missing.
func hiddenReasons(before, after *engine.Report) []string {
	var out []string
	for _, side := range []struct {
		name string
		rep  *engine.Report
	}{{"baseline", before}, {"candidate", after}} {
		q := side.rep.Run.Request
		var filters []string
		if q.Severity != "low" {
			filters = append(filters, "--severity "+q.Severity)
		}
		for _, id := range q.Rules {
			filters = append(filters, "--rule "+id)
		}
		if q.Explain != "" {
			filters = append(filters, "explain "+q.Explain)
		}
		if len(filters) > 0 {
			out = append(out, fmt.Sprintf("%s report filtered by %s (groups before filter: %d, shown: %d)",
				side.name, strings.Join(filters, " "), total(side.rep.Run.Before), len(side.rep.Groups)))
		}
	}
	if b, a := scope(before), scope(after); b != a {
		out = append(out, fmt.Sprintf("reports cover different selections: baseline=%s candidate=%s", b, a))
	}
	return out
}

// scopeLimitations lists conditions under which agreement holds only for the
// compared selection, catalog or acknowledgements.
func scopeLimitations(before, after *engine.Report) []string {
	var out []string
	if b, a := scope(before), scope(after); b == a && b != wholeRepository {
		out = append(out, "selection limited to "+b)
	}
	if before.Run.Catalog != after.Run.Catalog {
		out = append(out, fmt.Sprintf("catalog_digest mismatch: baseline=%s candidate=%s", before.Run.Catalog, after.Run.Catalog))
	}
	if b, a := packIdentity(before), packIdentity(after); b != a {
		out = append(out, fmt.Sprintf("pack mismatch: baseline=%s candidate=%s", b, a))
	}
	if before.Run.Frameworks != after.Run.Frameworks {
		out = append(out, fmt.Sprintf("frameworks_digest mismatch: baseline=%s candidate=%s", before.Run.Frameworks, after.Run.Frameworks))
	}
	if before.Run.Acknowledged > 0 || after.Run.Acknowledged > 0 {
		out = append(out, fmt.Sprintf("acknowledged findings compared by ID only: baseline=%d candidate=%d", before.Run.Acknowledged, after.Run.Acknowledged))
	}
	return out
}

const wholeRepository = "whole repository"

func scope(rep *engine.Report) string {
	q := rep.Run.Request
	var parts []string
	if len(q.Paths) > 0 {
		parts = append(parts, fmt.Sprintf("paths %q", q.Paths))
	}
	if rep.Run.Base != "" {
		parts = append(parts, "changes since "+rep.Run.Base)
	}
	if q.Direct {
		parts = append(parts, "direct edits")
	}
	if len(parts) == 0 {
		return wholeRepository
	}
	return strings.Join(parts, ", ")
}

func packIdentity(rep *engine.Report) string {
	p := rep.Run.Pack
	if p == nil {
		return "none"
	}
	return fmt.Sprintf("%s (vocabulary %s, digest %s)", p.Name, p.Vocabulary, p.Digest)
}

func total(counts map[string]int) int {
	n := 0
	for _, c := range counts {
		n += c
	}
	return n
}

func acknowledgedIDs(rep *engine.Report) []string {
	out := make([]string, len(rep.Acknowledged))
	for i, a := range rep.Acknowledged {
		out[i] = a.ID
	}
	return out
}
