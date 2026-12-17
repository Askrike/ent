package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type element map[string]any

type stateSignature map[string][]element

type stateEvent struct {
	T   float64        `json:"t"`
	K   string         `json:"k"`
	Sig stateSignature `json:"sig"`
}

type stateNode struct {
	ID         string         `json:"id"`
	Summary    string         `json:"summary"`
	FirstSeen  float64        `json:"firstSeenMs"`
	LastSeen   float64        `json:"lastSeenMs"`
	DwellMs    float64        `json:"dwellMs"`
	Visits     int            `json:"visits"`
	ShortestMs float64        `json:"shortestVisitMs"`
	Frame      string         `json:"frame,omitempty"`
	Flags      []string       `json:"flags,omitempty"`
	Step       string         `json:"firstStep"`
	Previous   string         `json:"previous,omitempty"`
	Diff       []probeDiff    `json:"diffFromPrevious,omitempty"`
	Signature  stateSignature `json:"signature"`
	key        string
}

type probeDiff struct {
	Probe   string   `json:"probe"`
	Removed []string `json:"removed,omitempty"`
	Added   []string `json:"added,omitempty"`
}

type transition struct {
	T       float64 `json:"tMs"`
	Step    string  `json:"step"`
	AfterMs float64 `json:"afterStepMs"`
}

type stateEdge struct {
	From        string       `json:"from"`
	To          string       `json:"to"`
	Count       int          `json:"count"`
	Steps       []string     `json:"steps"`
	Spontaneous int          `json:"spontaneous"`
	Occurrences []transition `json:"occurrences"`
}

type visit struct {
	State   string   `json:"state"`
	T       float64  `json:"tMs"`
	DwellMs float64  `json:"dwellMs"`
	Step    string   `json:"step"`
	Flags   []string `json:"flags,omitempty"`
}

type stateGraph struct {
	Dir       string       `json:"dir"`
	FlickerMs float64      `json:"flickerMs"`
	Start     float64      `json:"startEpochMs"`
	Nodes     []*stateNode `json:"nodes"`
	Edges     []*stateEdge `json:"edges"`
	Timeline  []visit      `json:"timeline"`
}

const (
	bounceWindowMs      = 1000
	spontaneousAfterMs  = 1500
	identityTextLimit   = 32
	summaryElementLimit = 3
)

var passiveSteps = map[string]bool{"wait": true, "waitfor": true, "waitgone": true, "expect": true, "mark": true, "shot": true}

func renderElement(e element, full bool) string {
	keys := make([]string, 0, len(e))
	for k := range e {
		if k != "tag" && k != "text" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(fmt.Sprint(e["tag"]))
	for _, k := range keys {
		if v, ok := e[k].(bool); ok && v {
			fmt.Fprintf(&b, "[%s]", k)
			continue
		}
		fmt.Fprintf(&b, "[%s=%v]", k, e[k])
	}
	if text, ok := e["text"].(string); ok && text != "" {
		if !full && len([]rune(text)) > identityTextLimit {
			text = "…"
		}
		fmt.Fprintf(&b, " %q", text)
	}
	return b.String()
}

func probeNames(sigs ...stateSignature) []string {
	seen := map[string]bool{}
	var names []string
	for _, sig := range sigs {
		for name := range sig {
			if !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}
	sort.Slice(names, func(i, j int) bool {
		if (names[i] == "url") != (names[j] == "url") {
			return names[i] == "url"
		}
		return names[i] < names[j]
	})
	return names
}

func identityKey(sig stateSignature) string {
	var b strings.Builder
	for _, name := range probeNames(sig) {
		b.WriteString(name)
		b.WriteString(":")
		for _, e := range sig[name] {
			b.WriteString(renderElement(e, false))
			b.WriteString("|")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func diffSignatures(from, to stateSignature) []probeDiff {
	var diffs []probeDiff
	for _, name := range probeNames(from, to) {
		a := renderAll(from[name])
		b := renderAll(to[name])
		removed, added := diffLines(a, b)
		if len(removed) > 0 || len(added) > 0 {
			diffs = append(diffs, probeDiff{Probe: name, Removed: removed, Added: added})
		}
	}
	return diffs
}

func renderAll(list []element) []string {
	out := make([]string, len(list))
	for i, e := range list {
		out[i] = renderElement(e, true)
	}
	return out
}

func diffLines(a, b []string) (removed, added []string) {
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			removed = append(removed, a[i])
			i++
		default:
			added = append(added, b[j])
			j++
		}
	}
	removed = append(removed, a[i:]...)
	added = append(added, b[j:]...)
	return removed, added
}

func summarize(sig stateSignature) string {
	var parts []string
	for _, name := range probeNames(sig) {
		list := sig[name]
		if name == "url" {
			if len(list) > 0 {
				parts = append(parts, fmt.Sprint(list[0]["path"]))
			}
			continue
		}
		var labels []string
		for i, e := range list {
			if i == summaryElementLimit {
				labels = append(labels, fmt.Sprintf("+%d", len(list)-i))
				break
			}
			labels = append(labels, shortLabel(e))
		}
		parts = append(parts, name+": "+strings.Join(labels, ", "))
	}
	return strings.Join(parts, " · ")
}

func shortLabel(e element) string {
	for _, k := range []string{"state", "status", "label", "tone"} {
		if v, ok := e[k]; ok {
			label := fmt.Sprint(v)
			if text, ok := e["text"].(string); ok && text != "" && k != "label" {
				label += " " + clipText(text, 20)
			}
			return decorate(label, e)
		}
	}
	if text, ok := e["text"].(string); ok && text != "" {
		return decorate(clipText(text, 24), e)
	}
	if v, ok := e["placeholder"]; ok {
		return decorate(fmt.Sprintf("%v (%v chars)", v, e["valueLength"]), e)
	}
	return decorate(fmt.Sprint(e["tag"]), e)
}

func decorate(label string, e element) string {
	if e["disabled"] == true {
		label += " (disabled)"
	}
	if e["spinner"] == true {
		label += " (spinner)"
	}
	return label
}

func clipText(text string, n int) string {
	r := []rune(text)
	if len(r) <= n {
		return text
	}
	return string(r[:n]) + "…"
}

func stepCommand(label string) string {
	command, _, _ := strings.Cut(strings.TrimSpace(label), " ")
	return command
}

type actionIndex struct {
	times  []float64
	labels []string
}

func (a actionIndex) before(t float64) (string, float64) {
	i := sort.SearchFloat64s(a.times, t+0.001) - 1
	if i < 0 {
		return "(page load)", -1
	}
	return a.labels[i], t - a.times[i]
}

func buildStateGraph(dir string, events []event, states []stateEvent, frames []frameInfo, flickerMs float64) stateGraph {
	graph := stateGraph{Dir: dir, FlickerMs: flickerMs}
	var steps, actions actionIndex
	end := 0.0
	for _, e := range events {
		end = max(end, e.T)
		switch e.K {
		case "step":
			steps.times = append(steps.times, e.T)
			steps.labels = append(steps.labels, e.Label)
			if !passiveSteps[stepCommand(e.Label)] {
				actions.times = append(actions.times, e.T)
				actions.labels = append(actions.labels, e.Label)
			}
		case "sh-output", "spawn-done":
			actions.times = append(actions.times, e.T)
			actions.labels = append(actions.labels, e.K+" "+clipText(e.Label, 60))
		}
	}
	for _, f := range frames {
		end = max(end, f.T)
	}
	sort.SliceStable(states, func(i, j int) bool { return states[i].T < states[j].T })
	if len(states) == 0 {
		return graph
	}
	graph.Start = states[0].T
	if len(steps.times) > 0 {
		graph.Start = min(graph.Start, steps.times[0])
	}
	byKey := map[string]*stateNode{}
	for _, s := range states {
		end = max(end, s.T)
		key := identityKey(s.Sig)
		node, ok := byKey[key]
		if !ok {
			node = &stateNode{ID: fmt.Sprintf("S%02d", len(graph.Nodes)+1), key: key, Signature: s.Sig, Summary: summarize(s.Sig), FirstSeen: s.T - graph.Start}
			node.Step, _ = steps.before(s.T)
			if len(graph.Timeline) > 0 {
				previous := graph.Timeline[len(graph.Timeline)-1].State
				node.Previous = previous
				node.Diff = diffSignatures(nodeByID(graph.Nodes, previous).Signature, s.Sig)
			}
			byKey[key] = node
			graph.Nodes = append(graph.Nodes, node)
		}
		if n := len(graph.Timeline); n > 0 && graph.Timeline[n-1].State == node.ID {
			continue
		}
		step, _ := steps.before(s.T)
		graph.Timeline = append(graph.Timeline, visit{State: node.ID, T: s.T - graph.Start, Step: step})
	}
	end -= graph.Start
	for i := range graph.Timeline {
		next := end
		if i+1 < len(graph.Timeline) {
			next = graph.Timeline[i+1].T
		}
		graph.Timeline[i].DwellMs = max(0, next-graph.Timeline[i].T)
	}
	edges := map[string]*stateEdge{}
	for i, v := range graph.Timeline {
		node := nodeByID(graph.Nodes, v.State)
		node.Visits++
		node.DwellMs += v.DwellMs
		node.LastSeen = v.T
		if node.Visits == 1 || v.DwellMs < node.ShortestMs {
			node.ShortestMs = v.DwellMs
		}
		last := i == len(graph.Timeline)-1
		if !last && v.DwellMs < flickerMs {
			graph.Timeline[i].Flags = append(graph.Timeline[i].Flags, "flicker")
			addFlag(node, "flicker")
		}
		if i >= 1 && !last && graph.Timeline[i-1].State == graph.Timeline[i+1].State && v.DwellMs < bounceWindowMs {
			graph.Timeline[i].Flags = append(graph.Timeline[i].Flags, "bounce")
			addFlag(node, "bounce")
		}
		if i == 0 {
			continue
		}
		from := graph.Timeline[i-1].State
		key := from + ">" + v.State
		edge, ok := edges[key]
		if !ok {
			edge = &stateEdge{From: from, To: v.State}
			edges[key] = edge
			graph.Edges = append(graph.Edges, edge)
		}
		edge.Count++
		action, after := actions.before(v.T + graph.Start)
		if after < 0 || after > spontaneousAfterMs {
			edge.Spontaneous++
			graph.Timeline[i].Flags = append(graph.Timeline[i].Flags, "spontaneous")
		}
		if !contains(edge.Steps, action) {
			edge.Steps = append(edge.Steps, action)
		}
		if len(edge.Occurrences) < 20 {
			edge.Occurrences = append(edge.Occurrences, transition{T: v.T, Step: action, AfterMs: after})
		}
	}
	return graph
}

func addFlag(node *stateNode, flag string) {
	if !contains(node.Flags, flag) {
		node.Flags = append(node.Flags, flag)
	}
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

func nodeByID(nodes []*stateNode, id string) *stateNode {
	for _, n := range nodes {
		if n.ID == id {
			return n
		}
	}
	return &stateNode{}
}

func analyzeStates(dir string, flickerMs float64) (stateGraph, error) {
	events := readJSONLines[event](filepath.Join(dir, "events.jsonl"))
	sort.SliceStable(events, func(i, j int) bool { return events[i].T < events[j].T })
	var states []stateEvent
	for _, s := range readJSONLines[stateEvent](filepath.Join(dir, "events.jsonl")) {
		if s.K == "state" && s.Sig != nil {
			states = append(states, s)
		}
	}
	frames := readJSONLines[frameInfo](filepath.Join(dir, "frames.jsonl"))
	sort.SliceStable(frames, func(i, j int) bool { return frames[i].T < frames[j].T })
	graph := buildStateGraph(dir, events, states, frames, flickerMs)
	outDir := filepath.Join(dir, "states")
	os.RemoveAll(outDir)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return graph, err
	}
	for _, node := range graph.Nodes {
		appeared := node.FirstSeen + graph.Start
		i := sort.Search(len(frames), func(i int) bool { return frames[i].T > appeared })
		if i == len(frames) && i > 0 {
			i--
		}
		if i < len(frames) {
			node.Frame = "states/" + node.ID + ".png"
			copyFile(filepath.Join(dir, "frames", frames[i].File), filepath.Join(dir, node.Frame))
		}
	}
	data, _ := json.MarshalIndent(graph, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "states.json"), data, 0o644); err != nil {
		return graph, err
	}
	return graph, writeStatesHTML(graph)
}
