package main

import (
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var urlOrigin = regexp.MustCompile(`[a-z]+://[^/\s]*`)

func mermaidLabel(text string) string {
	text = urlOrigin.ReplaceAllString(text, "")
	text = strings.NewReplacer(`"`, "#quot;", "\n", " ", "<", "#lt;", ">", "#gt;", "|", "#124;", "`", "'").Replace(text)
	return clipText(text, 90)
}

func mermaidSource(graph stateGraph) string {
	var b strings.Builder
	b.WriteString("flowchart TD\n")
	b.WriteString("  classDef flicker fill:#fde2e1,stroke:#d93025,stroke-width:2px\n")
	b.WriteString("  classDef bounce fill:#fef3c7,stroke:#b7791f,stroke-width:2px\n")
	for _, node := range graph.Nodes {
		fmt.Fprintf(&b, "  %s[\"%s · %d× %.0fms<br/>%s\"]\n", node.ID, node.ID, node.Visits, node.DwellMs, mermaidLabel(node.Summary))
		switch {
		case contains(node.Flags, "flicker"):
			fmt.Fprintf(&b, "  class %s flicker\n", node.ID)
		case contains(node.Flags, "bounce"):
			fmt.Fprintf(&b, "  class %s bounce\n", node.ID)
		}
	}
	for _, edge := range graph.Edges {
		label := fmt.Sprintf("%d× %s", edge.Count, edge.Steps[0])
		if len(edge.Steps) > 1 {
			label += fmt.Sprintf(" +%d", len(edge.Steps)-1)
		}
		arrow := "-->"
		if edge.Spontaneous == edge.Count {
			arrow = "-.->"
			label = "spontaneous " + label
		}
		fmt.Fprintf(&b, "  %s %s|\"%s\"| %s\n", edge.From, arrow, mermaidLabel(clipText(label, 50)), edge.To)
	}
	return b.String()
}

var statesTemplate = template.Must(template.New("states").Funcs(template.FuncMap{
	"ms":   func(v float64) string { return fmt.Sprintf("%.0f ms", v) },
	"join": strings.Join,
}).Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>States: {{.Graph.Dir}}</title>
<style>
body { font: 14px/1.45 system-ui, sans-serif; margin: 24px; color: #1f2328; background: #fff; }
h1 { font-size: 20px; } h2 { font-size: 16px; margin-top: 32px; }
table { border-collapse: collapse; width: 100%; }
th, td { border-top: 1px solid #d0d7de; padding: 8px; vertical-align: top; text-align: left; }
th { background: #f6f8fa; position: sticky; top: 0; }
td:first-child { width: 28%; } td:last-child { width: 42%; }
img.thumb { width: 320px; border: 1px solid #d0d7de; border-radius: 4px; }
.flag { display: inline-block; padding: 0 6px; border-radius: 9px; font-size: 12px; margin-right: 4px; background: #eaeef2; }
.flag-flicker { background: #fde2e1; color: #a40e26; } .flag-bounce { background: #fef3c7; color: #7a4d00; } .flag-spontaneous { background: #ddf4ff; color: #0550ae; }
.diff { font: 12px/1.4 ui-monospace, monospace; white-space: pre-wrap; word-break: break-word; margin: 0; }
.del { color: #a40e26; } .add { color: #116329; } .probe { font-weight: 600; }
.mermaid { overflow: auto; }
.timeline { display: flex; flex-wrap: wrap; gap: 4px; }
.timeline span { padding: 2px 6px; border-radius: 4px; background: #eaeef2; font: 12px ui-monospace, monospace; }
.timeline span.flagged { background: #fde2e1; }
.muted { color: #57606a; }
@media (prefers-color-scheme: dark) { body { background: #0d1117; color: #e6edf3; } th { background: #161b22; } th, td { border-color: #30363d; } .timeline span, .flag { background: #30363d; } .muted { color: #8b949e; } }
</style>
</head>
<body>
<h1>States of {{.Graph.Dir}}</h1>
<p class="muted">{{len .Graph.Nodes}} distinct states, {{len .Graph.Edges}} transitions, {{len .Graph.Timeline}} visits. Flicker: a visit shorter than {{ms .Graph.FlickerMs}}. Bounce: A→B→A with B shorter than 1000 ms. Spontaneous: no click, key, navigation or shell command in the 1500 ms before.</p>
<h2>Diagram</h2>
<pre class="mermaid">{{.Mermaid}}</pre>
<h2>Timeline</h2>
<div class="timeline">{{range .Graph.Timeline}}<span class="{{if .Flags}}flagged{{end}}" title="{{.Step}} {{join .Flags ", "}}">{{.State}} {{ms .DwellMs}}</span>{{end}}</div>
<h2>States</h2>
<table>
<tr><th>State</th><th>Frame</th><th>Change from the state before</th></tr>
{{range .Graph.Nodes}}
<tr id="{{.ID}}">
<td><strong>{{.ID}}</strong> {{range .Flags}}<span class="flag flag-{{.}}">{{.}}</span>{{end}}<br>
{{.Summary}}<br>
<span class="muted">first at {{ms .FirstSeen}} during <code>{{.Step}}</code><br>{{.Visits}} visits, {{ms .DwellMs}} in total, shortest {{ms .ShortestMs}}</span></td>
<td>{{if .Frame}}<a href="{{.Frame}}"><img class="thumb" src="{{.Frame}}" alt="{{.ID}}" loading="lazy"></a>{{end}}</td>
<td>{{if .Previous}}<div class="muted">from <a href="#{{.Previous}}">{{.Previous}}</a></div>{{end}}<pre class="diff">{{range .Diff}}<span class="probe">{{.Probe}}</span>
{{range .Removed}}<span class="del">- {{.}}</span>
{{end}}{{range .Added}}<span class="add">+ {{.}}</span>
{{end}}{{end}}</pre></td>
</tr>
{{end}}
</table>
<h2>Transitions</h2>
<table>
<tr><th>From</th><th>To</th><th>Count</th><th>Triggered by</th><th>When</th></tr>
{{range .Graph.Edges}}
<tr><td><a href="#{{.From}}">{{.From}}</a></td><td><a href="#{{.To}}">{{.To}}</a></td><td>{{.Count}}{{if .Spontaneous}} <span class="flag flag-spontaneous">{{.Spontaneous}} spontaneous</span>{{end}}</td>
<td>{{range .Steps}}<code>{{.}}</code><br>{{end}}</td>
<td class="muted">{{range .Occurrences}}{{ms .T}} ({{ms .AfterMs}} after)<br>{{end}}</td></tr>
{{end}}
</table>
<script type="module">
import mermaid from "https://cdn.jsdelivr.net/npm/mermaid@11.4.1/dist/mermaid.esm.min.mjs";
mermaid.initialize({ startOnLoad: true, maxTextSize: 500000, maxEdges: 2000, securityLevel: "strict", theme: matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "default" });
</script>
</body>
</html>
`))

func writeStatesHTML(graph stateGraph) error {
	file, err := os.Create(filepath.Join(graph.Dir, "states.html"))
	if err != nil {
		return err
	}
	defer file.Close()
	return statesTemplate.Execute(file, map[string]any{
		"Graph":   graph,
		"Mermaid": mermaidSource(graph),
	})
}
