package main

import (
	"reflect"
	"strings"
	"testing"
)

func sigOf(probes map[string][]element) stateSignature {
	sig := stateSignature{"url": {{"path": "/sessions/x"}}}
	for name, list := range probes {
		sig[name] = list
	}
	return sig
}

func TestDiffSignaturesShowsOnlyChangedProbes(t *testing.T) {
	from := sigOf(map[string][]element{
		"composer": {{"tag": "button", "label": "Send message", "disabled": true}},
		"labels":   {{"tag": "span", "text": "Queued"}},
	})
	to := sigOf(map[string][]element{
		"composer": {{"tag": "button", "label": "Send message"}},
		"labels":   {{"tag": "span", "text": "Queued"}, {"tag": "span", "text": "Sending"}},
	})
	got := diffSignatures(from, to)
	want := []probeDiff{
		{Probe: "composer", Removed: []string{"button[disabled][label=Send message]"}, Added: []string{"button[label=Send message]"}},
		{Probe: "labels", Added: []string{`span "Sending"`}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diff = %#v, want %#v", got, want)
	}
}

func TestIdentityKeyIgnoresLongTextButKeepsShortLabels(t *testing.T) {
	a := sigOf(map[string][]element{"transcript": {{"tag": "div", "text": "a long assistant answer that keeps on streaming more words"}}})
	b := sigOf(map[string][]element{"transcript": {{"tag": "div", "text": "a long assistant answer that keeps on streaming even more words"}}})
	if identityKey(a) != identityKey(b) {
		t.Fatal("long text changes made a new state")
	}
	c := sigOf(map[string][]element{"transcript": {{"tag": "span", "text": "Queued"}}})
	d := sigOf(map[string][]element{"transcript": {{"tag": "span", "text": "Sending"}}})
	if identityKey(c) == identityKey(d) {
		t.Fatal("short labels were merged")
	}
}

func TestBuildStateGraphFlagsFlickerBounceAndSpontaneous(t *testing.T) {
	idle := sigOf(map[string][]element{"composer": {{"tag": "button", "label": "Send"}}})
	busy := sigOf(map[string][]element{"composer": {{"tag": "button", "label": "Send", "spinner": true}}})
	working := sigOf(map[string][]element{"status": {{"tag": "span", "tone": "working"}}})
	events := []event{
		{T: 1000, K: "step", Label: "goto https://example.test/sessions"},
		{T: 2000, K: "step", Label: "click text=Send"},
		{T: 2500, K: "step", Label: "wait 6000"},
	}
	states := []stateEvent{
		{T: 1100, K: "state", Sig: idle},
		{T: 2050, K: "state", Sig: busy},
		{T: 2100, K: "state", Sig: idle},
		{T: 6000, K: "state", Sig: working},
	}
	graph := buildStateGraph("rec", events, states, nil, 150)
	if len(graph.Nodes) != 3 || len(graph.Timeline) != 4 || len(graph.Edges) != 3 {
		t.Fatalf("nodes %d timeline %d edges %d", len(graph.Nodes), len(graph.Timeline), len(graph.Edges))
	}
	s2 := graph.Nodes[1]
	if !contains(s2.Flags, "flicker") || !contains(s2.Flags, "bounce") {
		t.Fatalf("S02 flags = %v", s2.Flags)
	}
	if graph.Nodes[0].Visits != 2 {
		t.Fatalf("S01 visits = %d", graph.Nodes[0].Visits)
	}
	var toWorking *stateEdge
	for _, e := range graph.Edges {
		if e.To == "S03" {
			toWorking = e
		}
	}
	if toWorking == nil || toWorking.Spontaneous != 1 || toWorking.Steps[0] != "click text=Send" {
		t.Fatalf("edge to S03 = %+v", toWorking)
	}
	if graph.Edges[0].Spontaneous != 0 || graph.Edges[0].Occurrences[0].AfterMs != 50 {
		t.Fatalf("first edge = %+v", graph.Edges[0])
	}
	if !strings.Contains(mermaidSource(graph), "S01 -.->") {
		t.Fatalf("spontaneous edge is not dashed:\n%s", mermaidSource(graph))
	}
}

func TestSetProbeReplacesAddsAndRemoves(t *testing.T) {
	probes := []probe{{Name: "a", Selector: ".a"}, {Name: "b", Selector: ".b"}}
	p, err := parseProbe("a:3", ".x")
	if err != nil {
		t.Fatal(err)
	}
	probes = setProbe(probes, p)
	probes = setProbe(probes, probe{Name: "c", Selector: ".c"})
	probes = setProbe(probes, probe{Name: "b", Selector: "-"})
	want := []probe{{Name: "a", Selector: ".x", Tail: 3}, {Name: "c", Selector: ".c"}}
	if !reflect.DeepEqual(probes, want) {
		t.Fatalf("probes = %+v", probes)
	}
	if _, err := parseProbe("url", ".x"); err == nil {
		t.Fatal("url is reserved")
	}
}
