package graph

import (
	"fmt"
	"slices"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

// CapabilityInfo describes one shared capability tracked across all registered
// language surfaces.
type CapabilityInfo struct {
	ID          string
	Name        string
	Description string
}

// CapabilityStatus records whether a registered surface supports a shared
// capability. When Supported is false, Reason must be non-empty.
type CapabilityStatus struct {
	Supported bool
	Reason    string
}

func supportedCapability() CapabilityStatus {
	return CapabilityStatus{Supported: true}
}

func unsupportedCapability(reason string) CapabilityStatus {
	return CapabilityStatus{Supported: false, Reason: reason}
}

var adapterCapabilities = []CapabilityInfo{
	{ID: "declarations", Name: "Declarations", Description: "Test declaration discovery and skip state"},
	{ID: "checks", Name: "Checks", Description: "Assertion recognition with operand roles"},
	{ID: "fatality", Name: "Fatality", Description: "Failure paths and fatal vs. non-fatal termination"},
	{ID: "setup_scope", Name: "Setup scope", Description: "Enclosing setup hooks and inherited test setup"},
	{ID: "declared_rows", Name: "Declared rows", Description: "Static parametrized and table-driven row expansion"},
	{ID: "branches_and_loops", Name: "Branches and loops", Description: "Conditional branches, early returns, and loop iteration paths"},
	{ID: "value_flow", Name: "Value flow", Description: "Local bindings, aliases, helper summaries, and value dependencies"},
	{ID: "interactions", Name: "Interactions", Description: "Mock double setup and interaction verification checks"},
}

var derivedCapabilities = []CapabilityInfo{
	{ID: "receiver_methods", Name: "Receiver methods", Description: "Method resolution on locally constructed project receivers"},
	{ID: "expected_failures", Name: "Expected failures", Description: "Broad expected-failure root types and error-slot conventions"},
	{ID: "settlement", Name: "Settlement", Description: "Detached execution and unsettled checks"},
	{ID: "snapshots", Name: "Snapshots", Description: "Snapshot expectation conventions"},
	{ID: "tolerances", Name: "Tolerances", Description: "Numeric tolerance and delta assertion conventions"},
	{ID: "lenient_marks", Name: "Lenient marks", Description: "Non-strict expected-failure mark conventions"},
	{ID: "ambient_reads", Name: "Ambient reads", Description: "Table-bound environment and platform ambient read conventions"},
	{ID: "nullable_lookups", Name: "Nullable lookups", Description: "Adapter-registered nullable lookup patterns"},
	{ID: "auto_member_doubles", Name: "Auto-member doubles", Description: "Table-bound test doubles whose attributes auto-create truthy doubles"},
	{ID: "target_patching", Name: "Target patching", Description: "Resolved symbol patching calls that replace a production target"},
	{ID: "reversible_projections", Name: "Reversible projections", Description: "Adapter-registered reversible encoding/conversion projections"},
	{ID: "universal_quantifiers", Name: "Universal quantifiers", Description: "Adapter-registered universal quantifier lowering over iterables"},
	{ID: "membership_probes", Name: "Membership probes", Description: "Adapter-registered helper membership probe extraction"},
	{ID: "text_boundaries", Name: "Text boundaries", Description: "Adapter-registered prefix and suffix boundary checks"},
}

var sharedCapabilities = append(slices.Clone(adapterCapabilities), derivedCapabilities...)

// Capabilities returns the shared capabilities tracked across every registered
// language surface in canonical order.
func Capabilities() []CapabilityInfo {
	return slices.Clone(sharedCapabilities)
}

func knownAdapterCapability(id string) bool {
	for _, c := range adapterCapabilities {
		if c.ID == id {
			return true
		}
	}
	return false
}

func deriveCapabilities(a *adapter, conventions *fw.Set) map[string]CapabilityStatus {
	fws := conventions.Frameworks(a.name)
	fwSuffix := "bound frameworks"
	if len(fws) > 0 {
		fwSuffix = strings.Join(fws, ", ")
	}
	out := make(map[string]CapabilityStatus, len(derivedCapabilities))

	if a.receiverMethods {
		out["receiver_methods"] = supportedCapability()
	} else {
		out["receiver_methods"] = unsupportedCapability("no constructed receiver method resolution on " + a.name)
	}

	hasRootTypes := conventions.HasEntry(a.name, func(e fw.Entry) bool { return len(e.RootTypes) > 0 })
	if a.expectedFailures && hasRootTypes {
		out["expected_failures"] = supportedCapability()
	} else if !hasRootTypes {
		out["expected_failures"] = unsupportedCapability("no root failure types in " + fwSuffix)
	} else {
		out["expected_failures"] = unsupportedCapability("root failure types not lowered on " + a.name)
	}

	if a.settlement {
		out["settlement"] = supportedCapability()
	} else {
		out["settlement"] = unsupportedCapability("no detached execution conventions in " + fwSuffix)
	}

	if conventions.HasEntry(a.name, func(e fw.Entry) bool { return e.Variant == "snapshot" }) {
		out["snapshots"] = supportedCapability()
	} else {
		out["snapshots"] = unsupportedCapability("no snapshot conventions in " + fwSuffix)
	}

	if conventions.HasEntry(a.name, func(e fw.Entry) bool { return e.Kind == "allclose" }) {
		out["tolerances"] = supportedCapability()
	} else {
		out["tolerances"] = unsupportedCapability("no tolerance conventions in " + fwSuffix)
	}

	if conventions.HasEntry(a.name, func(e fw.Entry) bool { return e.Effect == fw.LenientMark }) {
		out["lenient_marks"] = supportedCapability()
	} else {
		out["lenient_marks"] = unsupportedCapability("no lenient mark conventions in " + fwSuffix)
	}

	if conventions.HasEntry(a.name, func(e fw.Entry) bool { return e.Effect == fw.Ambient }) {
		out["ambient_reads"] = supportedCapability()
	} else {
		out["ambient_reads"] = unsupportedCapability("no ambient read rows in " + fwSuffix)
	}

	if a.nullableLookup != nil {
		out["nullable_lookups"] = supportedCapability()
	} else {
		out["nullable_lookups"] = unsupportedCapability("no nullable lookup conventions on " + a.name)
	}

	if conventions.HasEntry(a.name, func(e fw.Entry) bool { return e.AutoMembers }) {
		out["auto_member_doubles"] = supportedCapability()
	} else {
		out["auto_member_doubles"] = unsupportedCapability("no auto-member double conventions in " + fwSuffix)
	}

	if a.targetPatching {
		out["target_patching"] = supportedCapability()
	} else {
		out["target_patching"] = unsupportedCapability("no target patching conventions on " + a.name)
	}

	if a.isReversible != nil {
		out["reversible_projections"] = supportedCapability()
	} else {
		out["reversible_projections"] = unsupportedCapability("no reversible projection lowering on " + a.name)
	}

	if a.quantifier != nil {
		out["universal_quantifiers"] = supportedCapability()
	} else {
		out["universal_quantifiers"] = unsupportedCapability("no universal quantifier lowering on " + a.name)
	}

	if a.membershipProbe != nil {
		out["membership_probes"] = supportedCapability()
	} else {
		out["membership_probes"] = unsupportedCapability("no membership probe lowering on " + a.name)
	}

	if a.textBoundary != nil {
		out["text_boundaries"] = supportedCapability()
	} else {
		out["text_boundaries"] = unsupportedCapability("no text boundary lowering on " + a.name)
	}

	return out
}

// DescribeLanguages formats each registered surface with its extensions,
// bound framework tables, and status for every shared capability.
func DescribeLanguages(conventions *fw.Set) string {
	if conventions == nil {
		conventions = fw.Builtin()
	}
	surfaces := SurfacesWith(conventions)
	caps := Capabilities()
	var b strings.Builder
	fmt.Fprintf(&b, "%d surfaces, %d capabilities\n", len(surfaces), len(caps))
	for _, s := range surfaces {
		exts := make([]string, len(s.Extensions))
		for i, ext := range s.Extensions {
			exts[i] = "." + ext
		}
		fws := conventions.Frameworks(s.Name)
		fwText := "(none)"
		if len(fws) > 0 {
			fwText = strings.Join(fws, ", ")
		}
		fmt.Fprintf(&b, "\n%s (%s)\n", s.DisplayName, s.Name)
		fmt.Fprintf(&b, "  extensions: %s\n", strings.Join(exts, ", "))
		fmt.Fprintf(&b, "  frameworks: %s\n", fwText)
		b.WriteString("  capabilities:\n")
		for _, c := range caps {
			st := s.Capabilities[c.ID]
			if st.Supported {
				fmt.Fprintf(&b, "    %s: supported\n", c.ID)
			} else {
				fmt.Fprintf(&b, "    %s: unsupported (%s)\n", c.ID, st.Reason)
			}
		}
	}
	return b.String()
}

// CapabilityMatrixMarkdown renders the supported-surfaces capability matrix as
// a Markdown table from the registered adapters and framework tables.
func CapabilityMatrixMarkdown(conventions *fw.Set) string {
	if conventions == nil {
		conventions = fw.Builtin()
	}
	surfaces := SurfacesWith(conventions)
	caps := Capabilities()

	headers := make([]string, 0, 3+len(caps))
	headers = append(headers, "Surface", "Extensions", "Frameworks")
	for _, c := range caps {
		headers = append(headers, c.Name)
	}

	var b strings.Builder
	writeRow := func(cols []string) {
		b.WriteString("| ")
		b.WriteString(strings.Join(cols, " | "))
		b.WriteString(" |\n")
	}
	writeRow(headers)
	sep := make([]string, len(headers))
	for i := range sep {
		sep[i] = "---"
	}
	writeRow(sep)

	for _, s := range surfaces {
		exts := make([]string, len(s.Extensions))
		for i, ext := range s.Extensions {
			exts[i] = "`." + ext + "`"
		}
		fws := conventions.Frameworks(s.Name)
		fwCols := make([]string, len(fws))
		for i, name := range fws {
			fwCols[i] = "`" + name + "`"
		}
		fwCell := "—"
		if len(fwCols) > 0 {
			fwCell = strings.Join(fwCols, ", ")
		}

		row := make([]string, 0, len(headers))
		row = append(row,
			fmt.Sprintf("%s (`%s`)", s.DisplayName, s.Name),
			strings.Join(exts, ", "),
			fwCell,
		)
		for _, c := range caps {
			st := s.Capabilities[c.ID]
			if st.Supported {
				row = append(row, "supported")
			} else {
				row = append(row, "unsupported: "+strings.ReplaceAll(st.Reason, "|", "\\|"))
			}
		}
		writeRow(row)
	}
	return b.String()
}
