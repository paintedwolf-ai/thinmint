package main

import (
	"bytes"
	"encoding/json"
	"html"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestMarkdownReviewEvidence(t *testing.T) {
	files := func(check string) map[string]string {
		return map[string]string{
			"prod.py":        "def bump(n): return n + 1\n",
			"test_review.py": "from prod import bump\ndef test_change():\n    assert " + check + "\n",
		}
	}
	for _, tc := range []struct{ id, before, after string }{
		{"T653", "bump(1) > 1", "bump(1) >= 1"},
		{"T501", "bump(1) == 2", "bump(1) > 0"},
		{"T405", "bump(1) == 2", "True"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			rep := scanRevisions(t, files(tc.before), files(tc.after), tc.id)
			raw, err := json.Marshal(rep)
			if err != nil {
				t.Fatal(err)
			}
			var machine engine.Report
			if err = json.Unmarshal(raw, &machine); err != nil {
				t.Fatal(err)
			}
			if len(machine.Groups) != 1 || len(machine.Groups[0].Findings) != 1 {
				t.Fatalf("expected one finding: %v", machine.Groups)
			}
			f := machine.Groups[0].Findings[0]
			var md, txt bytes.Buffer
			if err := writeMarkdown(&md, rep, nil, nil, false); err != nil {
				t.Fatal(err)
			}
			writeText(&txt, rep, false, nil)
			row := html.UnescapeString(md.String())
			for _, part := range []string{f.Rule.Title, f.Evidence, f.Witness.Assumptions} {
				if part == "" || !strings.Contains(row, part) || !strings.Contains(txt.String(), part) {
					t.Errorf("missing %q in Markdown or text:\n%s\n%s", part, row, txt.String())
				}
			}
			if tc.id != "T405" {
				if !f.Witness.Validated || f.Witness.ValidatedValue != "1" || !strings.Contains(row, "`1`") || !strings.Contains(txt.String(), f.Witness.ValidatedValue) {
					t.Errorf("alternative %v missing from review:\n%s\n%s", f.Witness, row, txt.String())
				}
				for _, check := range []string{tc.before, tc.after} {
					if !strings.Contains(row, check) {
						t.Errorf("missing revision evidence %q:\n%s", check, row)
					}
				}
			}
		})
	}
}

func TestMarkdownEvidenceLimits(t *testing.T) {
	const unsafe = "x\\|y`![a](https://invalid.invalid)\n<script>\x1b"
	f := engine.Finding{ID: "review-id", Rule: query.Rule{ID: "R", Title: unsafe, Claim: "admits"}, Evidence: unsafe, Witness: &engine.Witness{Validated: true, Value: "unvalidated", Assumptions: unsafe}, Assumed: []graph.Assumption{{Reason: "opaque", Name: unsafe}}}
	g := &engine.Group{Test: "sample", Findings: []engine.Finding{f}}
	var out bytes.Buffer
	if err := writeMarkdown(&out, &engine.Report{Groups: []*engine.Group{g}}, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	var row string
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(line, "| ") && strings.Contains(line, "review-id") {
			row = line
		}
	}
	if !strings.Contains(row, "`\"\"`") || !strings.Contains(row, "opaque") || strings.Contains(row, "unvalidated") {
		t.Fatalf("missing validated empty string or assumption: %s", out.String())
	}
	for _, raw := range []string{"<script>", "![", "\x1b"} {
		if strings.Contains(out.String(), raw) {
			t.Errorf("unsafe %q in %s", raw, out.String())
		}
	}
	if strings.Count(strings.NewReplacer("\\\\", "", "\\|", "").Replace(row), "|") != 7 {
		t.Fatalf("broken table: %s", row)
	}

	f.Assumed = nil
	f.Evidence = strings.Repeat("α", 1500)
	f.Recommendation = "Consider a tighter check"
	f.Witness = &engine.Witness{Validated: true, ValidatedValue: "a"}
	_, detail, advice := mdFinding(f, false)
	if !strings.Contains(detail, f.ID) || strings.Contains(detail, "�") || strings.Contains(detail, f.Evidence) || !strings.Contains(detail, "`a`") || advice != f.Recommendation {
		t.Errorf("clipped evidence: %s %s", detail, advice)
	}
	_, detail, advice = mdFinding(f, true)
	if !strings.Contains(detail, "`a`") || advice == f.Recommendation {
		t.Errorf("incomplete: %s %s", detail, advice)
	}
}

func TestMarkdownClippedChangeLookup(t *testing.T) {
	fn := strings.Repeat("calculate", 14)
	files := func(check string) map[string]string {
		return map[string]string{
			"prod.py":       "def " + fn + "(n): return n + 1\n",
			"test_value.py": "from prod import " + fn + "\ndef test_value():\n    assert " + fn + "(1) " + check + "\n",
		}
	}
	rep := scanRevisions(t, files("== 2"), files("> 0"), "T501")
	if len(rep.Groups) != 1 || len(rep.Groups[0].Findings) != 1 {
		t.Fatalf("expected one change: %v", rep.Groups)
	}
	f := rep.Groups[0].Findings[0]
	var md bytes.Buffer
	if err := writeMarkdown(&md, rep, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	row := html.UnescapeString(md.String())
	if !strings.Contains(row, rep.Run.Base) || !strings.Contains(row, "`"+f.ID+"`") || strings.Contains(row, f.Evidence) {
		t.Fatalf("expected clipped evidence and a finding ID: %s", row)
	}
	full, err := captureStdout(t, func() error {
		return run([]string{"explain", "--changed", rep.Run.Base, "--direct", f.ID})
	})
	if err != nil || !strings.Contains(full, f.Evidence) {
		t.Fatalf("lookup of %s: %v\n%s", f.ID, err, full)
	}
}

func TestMarkdownScope(t *testing.T) {
	for _, specific := range []string{"", "When the response is empty"} {
		f := engine.Finding{Rule: query.Rule{ID: "R", Risk: "Unexpected length"}, Evidence: "box.__len__()", Witness: &engine.Witness{Assumptions: specific}}
		g := &engine.Group{Incomplete: true, Findings: []engine.Finding{f}}
		rep := &engine.Report{Groups: []*engine.Group{g}}
		var text, md bytes.Buffer
		writeText(&text, rep, false, nil)
		if err := writeMarkdown(&md, rep, nil, nil, false); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(md.String(), "__len__") {
			t.Fatalf("unescaped emphasis: %s", md.String())
		}
		msg := sarifResult(g, f, nil, "")["message"].(properties)["text"].(string)
		want := specific
		if want == "" {
			want = f.Rule.Risk
		}
		for _, s := range []string{text.String(), html.UnescapeString(md.String()), msg} {
			if strings.Contains(s, `""`) || strings.Count(s, want) != 1 || !strings.Contains(s, f.Evidence) {
				t.Errorf("want %q with %q in %s", want, f.Evidence, s)
			}
		}
		text.Reset()
		writeText(&text, rep, true, nil)
		if strings.Count(text.String(), f.Rule.Risk) != 1 {
			t.Errorf("risk in explain: %s", text.String())
		}
	}
}

func TestMarkdownEmptyAlternative(t *testing.T) {
	r := lossScan(t, nil, map[string]string{
		"prod.py":        "def decorate(s): return str(s + '!')\n",
		"test_output.py": "from prod import decorate\ndef test_output():\n    text = decorate('x')\n    assert 'forbidden' not in text\n",
	})
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID != "T306" {
				continue
			}
			if w := f.Witness; w == nil || !w.Validated || w.ValidatedValue != "" || w.Value != "" {
				t.Fatalf("expected accepted empty string, got %+v", w)
			}
			f.Recommendation = ""
			g = &engine.Group{Incomplete: true, Findings: []engine.Finding{f}}
			rep := &engine.Report{Groups: []*engine.Group{g}}
			var text, md bytes.Buffer
			writeText(&text, rep, false, nil)
			if err := writeMarkdown(&md, rep, nil, nil, false); err != nil {
				t.Fatal(err)
			}
			msg := sarifResult(g, f, nil, "")["message"].(properties)["text"].(string)
			for _, s := range []string{text.String(), md.String(), msg} {
				if !strings.Contains(s, `""`) || strings.Contains(s, `\"\"`) {
					t.Errorf("expected empty alternative in %s", s)
				}
			}
			return
		}
	}
	t.Fatal("no accepted empty alternative")
}
