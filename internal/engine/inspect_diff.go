package engine

import (
	"cmp"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// FactBucket contains only dimensions shared across declarations.
type FactBucket struct {
	Kind   string      `json:"kind"`
	Fact   string      `json:"fact"`
	Choice string      `json:"choice,omitempty"`
	Truth  query.Truth `json:"truth"`
}

// FactRef identifies a subject and any entity arguments within one declaration.
type FactRef struct {
	Subject   string   `json:"subject"`
	Arguments []string `json:"arguments,omitempty"`
}

type FactRow struct {
	FactBucket
	Left  []FactRef `json:"left"`
	Right []FactRef `json:"right"`
}

type FactSide struct {
	Target    string   `json:"target"`
	Truncated bool     `json:"truncated"`
	Warnings  []string `json:"warnings,omitempty"`
}

type FactDiff struct {
	Left  FactSide  `json:"left"`
	Right FactSide  `json:"right"`
	Rows  []FactRow `json:"rows"`
}

// InspectFactsDiff compares observations. Equal counts or local references
// cannot establish correspondence between subjects in different declarations.
func InspectFactsDiff(o Options, leftTarget, rightTarget, entityFilter, factFilter string) (*FactDiff, error) {
	return inspectFactsDiffWithStorage(o, leftTarget, rightTarget, entityFilter, factFilter, newScanStorage())
}

func inspectFactsDiffWithStorage(o Options, leftTarget, rightTarget, entityFilter, factFilter string, storage *syntax.Storage) (*FactDiff, error) {
	s, err := selectFacts(entityFilter, factFilter)
	if err != nil {
		return nil, err
	}
	d := &FactDiff{Rows: []FactRow{}}
	indices := map[FactBucket]int{}
	for i, target := range []string{leftTarget, rightTarget} {
		report, err := s.inspect(o, target, func(key FactBucket, ref FactRef) {
			index, ok := indices[key]
			if !ok {
				index = len(d.Rows)
				indices[key] = index
				d.Rows = append(d.Rows, FactRow{FactBucket: key, Left: []FactRef{}, Right: []FactRef{}})
			}
			row := &d.Rows[index]
			if i == 0 {
				row.Left = append(row.Left, ref)
			} else {
				row.Right = append(row.Right, ref)
			}
		}, storage)
		if err != nil {
			return nil, err
		}
		side := FactSide{Target: target, Truncated: report.Truncated, Warnings: report.Warnings}
		if i == 0 {
			d.Left = side
		} else {
			d.Right = side
		}
	}
	slices.SortFunc(d.Rows, func(a, b FactRow) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Fact, b.Fact), cmp.Compare(a.Choice, b.Choice), cmp.Compare(a.Truth, b.Truth))
	})
	return d, nil
}
