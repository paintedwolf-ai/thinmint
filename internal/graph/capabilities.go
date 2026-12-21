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

var sharedCapabilities = []CapabilityInfo{
	{ID: "declarations", Name: "Declarations", Description: "Test declaration discovery and skip state"},
	{ID: "checks", Name: "Checks", Description: "Assertion recognition with operand roles"},
	{ID: "fatality", Name: "Fatality", Description: "Failure paths and fatal vs. non-fatal termination"},
	{ID: "setup_scope", Name: "Setup scope", Description: "Enclosing setup hooks and inherited test setup"},
	{ID: "declared_rows", Name: "Declared rows", Description: "Static parametrized and table-driven row expansion"},
	{ID: "branches_and_loops", Name: "Branches and loops", Description: "Conditional branches, early returns, and loop iteration paths"},
	{ID: "regions_and_exits", Name: "Regions and exits", Description: "Typed Region and Exit lowering for control-flow structure"},
	{ID: "value_flow", Name: "Value flow", Description: "Local bindings, aliases, helper summaries, and value dependencies"},
	{ID: "unknowns", Name: "Unknowns", Description: "First-class Unknown recording preserving uncertainty"},
	{ID: "interactions", Name: "Interactions", Description: "Mock double setup and interaction verification checks"},
	{ID: "receiver_methods", Name: "Receiver methods", Description: "Method resolution on locally constructed project receivers"},
	{ID: "expected_failures", Name: "Expected failures", Description: "Expected-failure regions (block, closure, and attribute forms)"},
	{ID: "settlement", Name: "Settlement", Description: "Detached execution and unsettled checks"},
	{ID: "snapshots", Name: "Snapshots", Description: "Snapshot expectation conventions"},
	{ID: "tolerances", Name: "Tolerances", Description: "Numeric tolerance and delta assertion conventions"},
	{ID: "lenient_marks", Name: "Lenient marks", Description: "Non-strict expected-failure mark conventions"},
	{ID: "ambient_reads", Name: "Ambient reads", Description: "Environment and platform ambient read conventions"},
	{ID: "size_projections", Name: "Size projections", Description: "Demonstrated standard size projection (SizeOf) on a proven receiver (does not certify unmodeled collection constructors or opaque producers)"},
	{ID: "message_projections", Name: "Message projections", Description: "Error and value message projections (MessageOf)"},
	{ID: "nullable_lookups", Name: "Nullable lookups", Description: "Standard nullable lookup contracts (NullableLookup)"},
	{ID: "auto_member_doubles", Name: "Auto-member doubles", Description: "Unconfigured auto-member test double derivation"},
	{ID: "target_patching", Name: "Target patching", Description: "Mock patching or spying on a named production target"},
	{ID: "reversible_projections", Name: "Reversible projections", Description: "Reversible encoding/conversion projection detection"},
	{ID: "universal_quantifiers", Name: "Universal quantifiers", Description: "Universal quantifier (all/every) check lowering"},
	{ID: "membership_probes", Name: "Membership probes", Description: "Loop-iterated membership probe lowering"},
	{ID: "text_boundaries", Name: "Text boundaries", Description: "Prefix and suffix text boundary check lowering"},
}

// Capabilities returns the shared capabilities tracked across every registered
// language surface in canonical order.
func Capabilities() []CapabilityInfo {
	return slices.Clone(sharedCapabilities)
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
