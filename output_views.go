package main

import (
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/url"
	"os"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func htmlReport(r *engine.Report) error { return writeHTML(os.Stdout, r) }
func sarif(r *engine.Report) error      { return writeSARIF(os.Stdout, r) }

const reviewPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
<title>thinmint · Test review</title>
<style>
:root{font:16px/1.5 system-ui,sans-serif;color:#192d32;background:#f1f5f5;--accent:#136452}
body{max-width:68rem;margin:auto;padding:2rem 1rem}
h1,h2,h3,p{margin:0 0 .5rem}
h1{font-size:2rem;letter-spacing:-.05em}
h2{font-size:1.12rem}h3{font-size:1rem}
article{background:white;border-left:.35rem solid #3a756c;margin:1rem 0;padding:1.25rem;border-radius:.3rem;overflow-wrap:anywhere}
article.high{border-color:#af3a16}article.medium{border-color:#9e6610}
section{border-top:1px solid #d4dedd;margin-top:1rem;padding-top:1rem}
summary{cursor:pointer;color:var(--accent);font-weight:600}
details{margin:.75rem 0}
small,code,pre{font: .875rem/1.5 ui-monospace,monospace;color:#355257}
pre{white-space:pre-wrap;background:#edf3f3;padding:.65rem}
nav{display:flex;gap:.6rem;flex-wrap:wrap;align-items:center;margin:1.25rem 0}
input,select{font:inherit;color:inherit;background:white;border:1px solid #8aa19e;padding:.5rem;border-radius:.25rem}
input{flex:1;min-width:10rem}
output{font-variant-numeric:tabular-nums}
aside{border-left:4px solid #bd7e14;padding:.5rem 1rem;background:#fff4da}
</style></head><body>
<h1>thinmint · Test review</h1>
<em>No relation to the cookie</em>
<p>{{.Run.Tests}} tests · {{.Run.Checks}} checks · {{.Run.Unrecognized}} without recognized checks · {{.Run.Skipped}} skipped</p>
{{if or .Run.Warnings .Run.Truncated .Run.Unresolved}}<aside>Some declarations have unknowns or warnings. Review scan details before interpreting missing findings.</aside>{{end}}
<details><summary>Scan details · {{len .Run.Warnings}} warnings</summary>
<p>{{.Run.Files}} files · {{.Run.Support}} support files · {{.Run.Unresolved}} unresolved tests · {{.Run.Unknown}} unknown relations · {{.Run.Truncated}} truncated · {{.Run.Observations}} observations</p>
{{if .Run.Unknowns.Extents}}<p>Unknown extents {{range $k,$v := .Run.Unknowns.Extents}} · {{$k}} {{$v}}{{end}}</p>{{end}}
{{if .Run.Unknowns.Causes}}<p>Unknown causes {{range $k,$v := .Run.Unknowns.Causes}} · {{$k}} {{$v}}{{end}}</p>{{end}}
<p>Languages {{range $k,$v := .Run.Languages}} · {{$k}} {{$v}}{{end}}</p>
<p>Before filtering {{range $k,$v := .Run.Before}} · {{$k}} {{$v}}{{end}}</p>
<p>After filtering {{range $k,$v := .Run.After}} · {{$k}} {{$v}}{{end}}</p>
<pre>thinmint {{.Run.Version}} · {{.Run.Schema}} · operators {{.Run.OperatorVersion}}
Source {{.Run.Source}}
Catalog {{.Run.Catalog}}{{if .Run.Base}}
Base {{.Run.Base}}{{end}}</pre>
{{range .Run.Warnings}}<p>{{.}}</p>{{end}}
</details>
<nav aria-label="Filters">
<input type="search" aria-label="Search findings" placeholder="Search by file, test, rule or evidence">
<select aria-label="Priority"><option value="">All priorities</option><option>high</option><option>medium</option><option>low</option></select>
<output aria-live="polite">{{len .Groups}} groups</output></nav>
<main>
{{range .Groups}}<article class="{{.Severity}}">
<h2>{{.Severity}}{{with .Change}} · {{.}}{{end}} · {{.Test}}</h2>
<small>{{.Declaration.Path}}:{{.Declaration.Line}} · {{.Language}} · {{.Checks}} checks</small>
{{range .Reasons}}<p>Limit · {{.}}</p>{{end}}
{{range .Reviews}}<section>
<h3>{{.Rule.ID}} · {{.Rule.Title}}</h3>
<small>{{.Rule.Scope}} · {{.Rule.Severity}}{{if .Rule.Observation}} · observation{{end}} · {{.Span.Path}}:{{.Span.Line}}:{{.Span.Column}}</small>
<p>{{.Evidence}}</p>
{{with .Witness}}<pre>{{.Type}} · {{printf "%q" .Value}}</pre><p>{{.Assumptions}}</p>{{with .AssumedCalls}}<p>Assumes returns:{{range .}} <code>{{.Name}}</code> ({{.Span.Path}}:{{.Span.Line}}){{end}}</p>{{end}}{{end}}
<p>{{.Rule.Advice}}</p>
{{range .Additional}}<details><summary>{{.Rule.ID}} · {{.Rule.Title}} · {{.Span.Path}}:{{.Span.Line}}</summary>
<p>{{.Evidence}}</p>{{with .Witness}}<pre>{{.Type}} · {{printf "%q" .Value}}</pre><p>{{.Assumptions}}</p>{{with .AssumedCalls}}<p>Assumes returns:{{range .}} <code>{{.Name}}</code> ({{.Span.Path}}:{{.Span.Line}}){{end}}</p>{{end}}{{end}}
<p>{{.Rule.Advice}}</p><small>Finding {{.ID}}</small>{{range .Related}}<div><code>{{.Path}}:{{.Line}}:{{.Column}}</code></div>{{end}}</details>{{end}}
<details><summary>Review proof and locations</summary>
<p>{{.Rule.Risk}}</p>
<small>Finding {{.ID}}<br>Rule {{.Rule.Span.File}}:{{.Rule.Span.Line}}:{{.Rule.Span.Column}}</small>
{{range .Related}}<div><code>{{.Path}}:{{.Line}}:{{.Column}}</code></div>{{end}}
{{if .Omitted}}<p>{{.Omitted}} more locations omitted</p>{{end}}
<ol>{{range .Proof}}<li><code>{{.Op}} {{range .Args}}{{.}} {{end}}→ {{.Truth}}</code><br><small>{{.Span.File}}:{{.Span.Line}}:{{.Span.Column}}</small></li>{{end}}</ol>
</details></section>{{end}}</article>
{{else}}<p>No findings match this selection.</p>{{end}}
</main><script>
const query=document.querySelector("input"), tier=document.querySelector("select");
const groups=Array.from(document.querySelectorAll("article"),element=>[element,element.textContent.toLowerCase()]);
function update(){
 let count=0;
 const needle=query.value.trim().toLowerCase();
 for(const [element,text] of groups){
  element.hidden=(tier.value!=="" && !element.classList.contains(tier.value)) || !text.includes(needle);
  if(!element.hidden)count++;
 }
 document.querySelector("output").value=count+" groups";
}
query.addEventListener("input",update);
tier.addEventListener("change",update);
</script></body></html>`

func writeHTML(w io.Writer, r *engine.Report) error {
	t, err := template.New("review").Parse(reviewPage)
	if err != nil {
		return err
	}
	return t.Execute(w, r)
}

type properties map[string]any

func message(text string) properties { return properties{"text": text} }

func location(s graph.Span) properties {
	// Encode repository paths as relative URI references, including literal
	// fragment markers, percent signs and spaces. Keep one-based line numbers.
	uri := (&url.URL{Path: "./" + s.Path}).String()
	return properties{"physicalLocation": properties{
		"artifactLocation": properties{"uri": uri},
		"region":           properties{"startLine": max(1, s.Line)},
	}}
}

func sarifResult(g *engine.Group, f engine.Finding) properties {
	level := "note"
	if f.Rule.Severity == "high" && !f.Rule.Observation {
		level = "warning"
	}
	props := properties{"replayScope": f.ReplayScope, "change": g.Change, "binding": f.Binding, "group": g.ID, "test": g.Test, "language": g.Language, "declaration": g.Declaration, "priority": f.Rule.Severity, "scope": f.Rule.Scope, "observation": f.Rule.Observation, "limitations": g.Reasons, "omitted": f.Omitted, "proof": f.Proof, "ruleLocation": f.Rule.Span, "span": f.Span}
	detail := f.Evidence
	if f.Witness != nil {
		props["witness"] = f.Witness
		detail += fmt.Sprintf(" %s %q. %s", f.Witness.Type, f.Witness.Value, f.Witness.Assumptions)
	}
	result := properties{"ruleId": f.Rule.ID, "level": level, "message": message(detail + " " + f.Rule.Advice),
		"locations": []properties{location(f.Span)}, "partialFingerprints": properties{"thinmint/v1": f.ID}, "properties": props}
	if len(f.Related) > 0 {
		related := make([]properties, 0, len(f.Related))
		trail := []properties{{"location": location(f.Span)}}
		for i, s := range f.Related {
			loc := location(s)
			loc["id"] = i + 1
			related = append(related, loc)
			trail = append(trail, properties{"location": loc})
		}
		result["relatedLocations"] = related
		result["codeFlows"] = []properties{{"message": message("Evidence locations"), "threadFlows": []properties{{"locations": trail}}}}
	}
	return result
}

func writeSARIF(w io.Writer, r *engine.Report) error {
	rules, results := []properties{}, []properties{}
	seen := map[string]bool{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if !seen[f.Rule.ID] {
				seen[f.Rule.ID] = true
				rules = append(rules, properties{"id": f.Rule.ID, "shortDescription": message(f.Rule.Title), "fullDescription": message(f.Rule.Risk), "help": message(f.Rule.Advice)})
			}
			results = append(results, sarifResult(g, f))
		}
	}
	driver := properties{"name": "thinmint", "version": r.Run.Version, "rules": rules}
	notices := []properties{}
	warn := func(s string) { notices = append(notices, properties{"level": "warning", "message": message(s)}) }
	if len(r.Run.Warnings) > 0 || r.Run.Truncated > 0 || r.Run.Unresolved > 0 {
		warn("Analysis had unknowns or warnings.")
	}
	for _, warning := range r.Run.Warnings {
		warn(warning)
	}
	invocation := properties{"executionSuccessful": true, "toolExecutionNotifications": notices}
	run := properties{"tool": properties{"driver": driver}, "invocations": []properties{invocation}, "results": results, "properties": properties{"analysis": r.Run}}
	return json.NewEncoder(w).Encode(properties{"version": "2.1.0", "runs": []properties{run}})
}

// Redact once before selecting a renderer. Identical references inside a
// report stay linked. Neither hashes nor opaque names identify original data.
func redact(r *engine.Report) {
	ids := map[string]string{}
	token := func(kind, value string) string {
		if value == "" {
			return ""
		}
		k := kind + "\x00" + value
		if ids[k] == "" {
			ids[k] = fmt.Sprintf("%s-%d", kind, len(ids)+1)
		}
		return ids[k]
	}
	path := func(s string) string { return token("file", s) }
	r.Run.Source = token("snapshot", r.Run.Source)
	r.Run.Catalog = token("catalog", r.Run.Catalog)
	r.Run.Base = token("snapshot", r.Run.Base)
	for i, s := range r.Run.Warnings {
		r.Run.Warnings[i] = token("warning", s)
	}
	for i := range r.Diagnostics {
		d := &r.Diagnostics[i]
		d.Test = token("test", d.Test)
		d.Declaration.Path = path(d.Declaration.Path)
		if d.Trace != nil {
			for j := range d.Trace.Observations {
				obs := &d.Trace.Observations[j]
				obs.Test = d.Test
				obs.Declaration = d.Declaration
				obs.Operation.Path = path(obs.Operation.Path)
				if obs.Check != nil {
					obs.Check.Path = path(obs.Check.Path)
				}
			}
		}
		for j := range d.Causes {
			c := &d.Causes[j]
			c.Site.Path = path(c.Site.Path)
		}
	}
	for i := range r.Inventory {
		u := &r.Inventory[i]
		u.SourceHash = token("digest", u.SourceHash)
		u.Path = path(u.Path)
		u.Declaration = token("test", u.Declaration)
		u.Framework = token("framework", u.Framework)
	}
	for _, g := range r.Groups {
		g.ID = token("group", g.ID)
		g.Test = token("test", g.Test)
		g.Declaration.Path = path(g.Declaration.Path)
		for i, s := range g.Reasons {
			g.Reasons[i] = token("limit", s)
		}
		for i := range g.Findings {
			f := &g.Findings[i]
			f.ID = token("finding", f.ID)
			if f.Binding != "" {
				f.Binding = token("binding", g.ID+"."+f.Binding)
			}
			f.BindingKey = token("binding-key", f.BindingKey)
			f.Span.Path = path(f.Span.Path)
			for i, s := range f.Related {
				f.Related[i].Path = path(s.Path)
			}
			f.Rule.Span.File = path(f.Rule.Span.File)
			f.Rule.Title = token("title", f.Rule.Title)
			f.Rule.Risk = token("risk", f.Rule.Risk)
			f.Rule.Advice = token("advice", f.Rule.Advice)
			f.Evidence = token("evidence", f.Evidence)
			if f.Witness != nil {
				f.Witness.Value = token("value", f.Witness.Value)
				f.Witness.Assumptions = token("assumptions", f.Witness.Assumptions)
				for j := range f.Witness.AssumedCalls {
					f.Witness.AssumedCalls[j].Name = token("call", f.Witness.AssumedCalls[j].Name)
					f.Witness.AssumedCalls[j].Span.Path = path(f.Witness.AssumedCalls[j].Span.Path)
				}
			}
			for j := range f.Proof {
				p := &f.Proof[j]
				p.Op = token("operation", p.Op)
				p.Span.File = path(p.Span.File)
				for k, arg := range p.Args {
					p.Args[k] = token("binding", arg)
				}
			}
		}
	}
}
