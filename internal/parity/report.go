package parity

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// DecodeReport decodes and validates a JSON report from raw bytes, failing closed
// on empty input, syntax errors, trailing data, missing required production fields,
// stripped/inconsistent groups, or duplicate finding IDs.
func DecodeReport(data []byte) (*engine.Report, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty report")
	}
	if trimmed[0] != '{' {
		return nil, fmt.Errorf("report JSON must be an object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var rep engine.Report
	if err := dec.Decode(&rep); err != nil {
		return nil, fmt.Errorf("decode report: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("decode report: trailing data after JSON object")
		}
		return nil, fmt.Errorf("decode report: trailing data: %w", err)
	}
	if err := requireFields(trimmed, reflect.TypeFor[engine.Report](), "report"); err != nil {
		return nil, err
	}
	if err := ValidateReport(&rep); err != nil {
		return nil, err
	}
	return &rep, nil
}

// LoadReport reads a JSON report file, failing closed on read, decode, or
// structural validation error.
func LoadReport(path string) (*engine.Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read report %s: %w", path, err)
	}
	rep, err := DecodeReport(data)
	if err != nil {
		return nil, fmt.Errorf("report %s: %w", path, err)
	}
	return rep, nil
}

// ValidateReport checks that rep is a well-formed production thinmint report:
// expected schema, required metadata/maps, non-negative counts, non-nil groups
// consistent with run.after_filter, no null group entries, and unique non-empty
// finding IDs.
func ValidateReport(rep *engine.Report) error {
	if rep == nil {
		return fmt.Errorf("nil report")
	}
	if rep.Run.Schema != ExpectedSchema {
		return fmt.Errorf("invalid report schema %q (want %q)", rep.Run.Schema, ExpectedSchema)
	}
	if rep.Run.Version == "" {
		return fmt.Errorf("missing required run.version")
	}
	if rep.Run.OperatorVersion == "" {
		return fmt.Errorf("missing required run.operator_version")
	}
	if rep.Run.Source == "" {
		return fmt.Errorf("missing required run.source_digest")
	}
	if rep.Run.Catalog == "" {
		return fmt.Errorf("missing required run.catalog_digest")
	}
	if rep.Run.Frameworks == "" {
		return fmt.Errorf("missing required run.frameworks_digest")
	}
	if rep.Run.Languages == nil {
		return fmt.Errorf("missing required run.languages map")
	}
	if rep.Run.Before == nil {
		return fmt.Errorf("missing required run.before_filter map")
	}
	if rep.Run.After == nil {
		return fmt.Errorf("missing required run.after_filter map")
	}
	if rep.Run.Request == nil {
		return fmt.Errorf("missing required run.request")
	}
	if rep.Run.Request.Paths == nil || rep.Run.Request.Rules == nil || rep.Run.Request.Severity == "" {
		return fmt.Errorf("run.request is incomplete")
	}
	if rep.Run.UnanalyzedPaths == nil {
		return fmt.Errorf("missing required run.unanalyzed_paths")
	}
	if len(rep.Acknowledged) != rep.Run.Acknowledged {
		return fmt.Errorf("acknowledged findings (%d) do not match run.acknowledged (%d)", len(rep.Acknowledged), rep.Run.Acknowledged)
	}
	if len(rep.StaleAcknowledgements) != rep.Run.StaleAcknowledgements {
		return fmt.Errorf("stale acknowledgements (%d) do not match run.stale_acknowledgements (%d)", len(rep.StaleAcknowledgements), rep.Run.StaleAcknowledgements)
	}
	if rep.Groups == nil {
		return fmt.Errorf("missing required groups array")
	}
	if rep.Run.Files < 0 || rep.Run.Support < 0 || rep.Run.Tests < 0 || rep.Run.Checks < 0 ||
		rep.Run.Skipped < 0 || rep.Run.Unrecognized < 0 || rep.Run.Unresolved < 0 ||
		rep.Run.Unknown < 0 || rep.Run.Truncated < 0 || rep.Run.OmittedGroups < 0 ||
		rep.Run.Acknowledged < 0 || rep.Run.AcknowledgedCertain < 0 || rep.Run.StaleAcknowledgements < 0 {
		return fmt.Errorf("report contains negative run count")
	}

	groupBySev := map[string]int{}
	for i, g := range rep.Groups {
		if g == nil {
			return fmt.Errorf("groups[%d] is null", i)
		}
		if len(g.Findings) == 0 {
			return fmt.Errorf("groups[%d] (%s::%s) has missing or empty findings", i, g.Declaration.Path, g.Test)
		}
		groupBySev[g.Severity]++
	}
	afterTotal := 0
	for sev, want := range rep.Run.After {
		if want < 0 {
			return fmt.Errorf("run.after_filter[%q] is negative (%d)", sev, want)
		}
		afterTotal += want
		if got := groupBySev[sev]; got != want {
			return fmt.Errorf("groups count for severity %q (%d) does not match run.after_filter (%d)", sev, got, want)
		}
	}
	if len(rep.Groups) != afterTotal {
		return fmt.Errorf("groups count (%d) does not match run.after_filter total (%d)", len(rep.Groups), afterTotal)
	}

	_, err := indexEntries(rep)
	return err
}

// requireFields rejects a report that lacks any field a scan always writes.
// Decoding alone would read an absent count as zero.
func requireFields(raw json.RawMessage, t reflect.Type, at string) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if string(raw) == "null" {
		return nil
	}
	switch t.Kind() {
	case reflect.Slice:
		if elem := t.Elem(); elem.Kind() != reflect.Struct && elem.Kind() != reflect.Pointer {
			return nil
		}
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		for i, item := range items {
			if err := requireFields(item, t.Elem(), fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}
	case reflect.Struct:
		var object map[string]json.RawMessage
		if err := json.Unmarshal(raw, &object); err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		for i := range t.NumField() {
			f := t.Field(i)
			name, options, _ := strings.Cut(f.Tag.Get("json"), ",")
			if !f.IsExported() || name == "" || name == "-" {
				continue
			}
			value, ok := object[name]
			if !ok {
				if strings.Contains(options, "omitempty") {
					continue
				}
				return fmt.Errorf("missing required %s.%s", at, name)
			}
			if string(value) == "null" && isCount(f.Type) {
				return fmt.Errorf("%s.%s is null", at, name)
			}
			if err := requireFields(value, f.Type, at+"."+name); err != nil {
				return err
			}
		}
	}
	return nil
}

func isCount(t reflect.Type) bool { return t.Kind() == reflect.Int }
