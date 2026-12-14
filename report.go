package main

import (
	"encoding/json"
	"html/template"
	"net/url"
	"os"

	"github.com/paintedwolf-ai/thin/internal/analyze"
)

type object = map[string]any

func sarif(r analyze.Report) error {
	results := []object{}
	for _, f := range r.Findings {
		uri := (&url.URL{Path: f.Path}).EscapedPath()
		physical := object{"artifactLocation": object{"uri": uri}, "region": object{"startLine": f.Line}}
		results = append(results, object{"ruleId": f.Rule, "level": "note", "message": object{"text": f.Test + ": " + f.Evidence + " " + f.Recommendation}, "locations": []object{{"physicalLocation": physical}}, "properties": object{"confidence": f.Confidence, "related": f.Related}})
	}
	run := object{"tool": object{"driver": object{"name": "thin"}}, "results": results, "properties": object{"warnings": r.Warnings, "skippedTests": r.Skipped}}
	return json.NewEncoder(os.Stdout).Encode(object{"version": "2.1.0", "runs": []object{run}})
}
func htmlReport(r analyze.Report) error {
	t, err := template.New("report").Funcs(template.FuncMap{"title": func(id string) string { return analyze.Rules[id].Title }}).Parse(page)
	if err != nil {
		return err
	}
	return t.Execute(os.Stdout, r)
}

const page = `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Thin · Test review</title>
<style>
body{font:16px/1.55 system-ui;color:#193134;background:#f4f6f3;max-width:60rem;margin:3rem auto;padding:0 1rem}
h1{letter-spacing:-.05em;margin:0}h2{font-size:1.1rem;margin:0}small,summary{color:#496561}article{background:white;padding:1.3rem;margin:1rem 0;border-left:4px solid #59857b;overflow-wrap:anywhere}
article.high{border-color:#ba5726}code{display:block;margin:.7rem 0;padding:.6rem;background:#edf3f1}input{padding:.7rem;width:65%;font:inherit}summary{cursor:pointer}p{margin:.45rem 0}
</style><h1>Thin · Test review</h1>
<p>{{.Tests}} tests · {{.Checks}} recognized checks · {{.Unrecognized}} without recognized checks · {{.Skipped}} skipped</p>
<details><summary>{{len .Warnings}} file warnings</summary>{{range .Warnings}}<p>{{.}}</p>{{end}}</details>
<p>What rule would go unchecked if you removed this assertion?</p>
<input type="search" aria-label="Filter findings" placeholder="Filter by path, test, rule or confidence"> <output>{{len .Findings}}</output> findings
{{range .Findings}}<article class="{{.Confidence}}"><h2>{{.Rule}} · {{title .Rule}} · {{.Confidence}}</h2>
<small>{{.Path}}:{{.Line}} · {{.Test}}</small><code>{{.Expression}}</code><p>{{.Evidence}}</p>
<details><summary>Review evidence and alternatives</summary><code>{{.Observed}}</code><p>{{.Checks}} recognized checks</p><p>{{.Counterexample}}</p><p>{{.Recommendation}}</p>
{{range .Related}}<code>{{.}}</code>{{end}}</details></article>{{end}}
<script>document.querySelector('input').oninput=function(){let n=0;for(const a of document.querySelectorAll('article')){a.hidden=!a.textContent.toLowerCase().includes(this.value.toLowerCase());if(!a.hidden)n++}document.querySelector('output').value=n}</script></html>`

// Rows are unlabeled. Keep the detector's hypothesis separate from human decisions.
func rows(findings []analyze.Finding) error {
	enc := json.NewEncoder(os.Stdout)
	for _, f := range findings {
		if err := enc.Encode(object{"schema": "thin.review/1", "candidate": f, "disposition": nil, "invariant": nil, "rationale": nil}); err != nil {
			return err
		}
	}
	return nil
}
