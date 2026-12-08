package cli

import (
	"bytes"
	"strings"
	"testing"
)

const sampleStream = `{"type":"system","subtype":"init","model":"claude-opus-5-5","cwd":"/home/user","session_id":"3f9a"}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"python3 hello.py"}}]}}
{"type":"assistant","message":{"content":[{"type":"text","text":"It printed hi."}]}}
{"type":"result","subtype":"success","result":"It printed hi.","session_id":"3f9a","total_cost_usd":0.01,"duration_ms":2500,"num_turns":2,"is_error":false}
`

func TestRenderStreamCollectsTheResult(t *testing.T) {
	var out bytes.Buffer
	result, finished := renderStream(strings.NewReader(sampleStream), &out, streamResult)
	if !finished {
		t.Fatal("no result event seen")
	}
	if out.Len() != 0 {
		t.Fatalf("result mode wrote %q", out.String())
	}
	want := promptResult{Result: "It printed hi.", SessionID: "3f9a", Model: "claude-opus-5-5", Cwd: "/home/user", NumTurns: 2, DurationMS: 2500, CostUSD: 0.01}
	if result != want {
		t.Fatalf("result = %+v, want %+v", result, want)
	}
}

func TestRenderStreamPrettyAndRaw(t *testing.T) {
	var pretty bytes.Buffer
	renderStream(strings.NewReader(sampleStream), &pretty, streamPretty)
	if got := pretty.String(); !strings.Contains(got, "Bash(python3 hello.py)") || !strings.Contains(got, "It printed hi.\n") {
		t.Fatalf("pretty output = %q", got)
	}
	var raw bytes.Buffer
	renderStream(strings.NewReader(sampleStream), &raw, streamRaw)
	if raw.String() != sampleStream {
		t.Fatalf("raw output = %q", raw.String())
	}
}

func TestPromptTextReadsStdinForDashOrNothing(t *testing.T) {
	for _, args := range [][]string{nil, {"-"}} {
		text, err := promptText(args, strings.NewReader("  fix the tests\n"))
		if err != nil || text != "fix the tests" {
			t.Fatalf("promptText(%q) = %q, %v", args, text, err)
		}
	}
	if text, _ := promptText([]string{"fix", "it"}, strings.NewReader("ignored")); text != "fix it" {
		t.Fatalf("promptText from args = %q", text)
	}
	if _, err := promptText(nil, strings.NewReader(" \n")); err == nil {
		t.Fatal("an empty stdin prompt should be an error")
	}
}
