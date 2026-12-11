package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/client"
)

type streamMode int

const (
	streamPretty streamMode = iota
	streamRaw
	streamResult
)

type promptResult struct {
	Result     string  `json:"result"`
	IsError    bool    `json:"isError"`
	SessionID  string  `json:"sessionId,omitempty"`
	Model      string  `json:"model,omitempty"`
	Cwd        string  `json:"cwd,omitempty"`
	NumTurns   int     `json:"numTurns"`
	DurationMS int     `json:"durationMs"`
	CostUSD    float64 `json:"costUsd"`
}

func promptArgs(cmd *cobra.Command, args []string) error {
	if !isTTY(os.Stdin) {
		return cobra.MinimumNArgs(1)(cmd, args)
	}
	return cobra.MinimumNArgs(2)(cmd, args)
}

func promptText(args []string, stdin io.Reader) (string, error) {
	text := strings.Join(args, " ")
	if text != "" && text != "-" {
		return text, nil
	}
	b, err := io.ReadAll(stdin)
	if err != nil {
		return "", err
	}
	if text = strings.TrimSpace(string(b)); text == "" {
		return "", errors.New("the prompt is empty")
	}
	return text, nil
}

func promptCmd() *cobra.Command {
	var cwd, model string
	var cont, raw bool
	cmd := &cobra.Command{
		Use:     "prompt <sandbox> <prompt...>",
		GroupID: "access",
		Short:   "Give Claude Code a task inside a sandbox and stream what it does",
		Long: "Runs claude -p in the sandbox in auto permission mode, with the session model set in Settings unless --model is given, and shows what it does.\n" +
			"With - as the prompt, or no prompt and piped stdin, the prompt is read from stdin.\n" +
			"When the output is piped, it prints one JSON object with the result, session id, turns, duration and cost; --raw prints Claude's stream-json events instead.",
		Example:           "  bat prompt salty-sloop \"fix the failing tests in mumis and open a PR\"\n  bat prompt salty-sloop --continue \"now add a changelog entry\"\n  cat task.md | bat prompt salty-sloop\n  bat prompt salty-sloop \"summarize the repo\" | jq -r .result",
		Args:              promptArgs,
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := mustClient()
			if err != nil {
				return err
			}
			text, err := promptText(args[1:], os.Stdin)
			if err != nil {
				return err
			}
			claudeArgs := []string{"-p", text, "--output-format", "stream-json", "--verbose"}
			if cont {
				claudeArgs = append(claudeArgs, "--continue")
			} else {
				id := client.NewSessionID()
				claudeArgs = append(claudeArgs, "--session-id", id)
				c.RecordSpawningSession(ctx, args[0], id)
			}
			if model != "" {
				claudeArgs = append(claudeArgs, "--model", model)
			}
			argv := append([]string{"claude"}, withClaudeDefaults(ctx, c, claudeArgs)...)
			conn, err := c.Connect(ctx, args[0])
			if err != nil {
				return err
			}
			defer conn.Close()
			go func() {
				<-ctx.Done()
				conn.Close()
			}()
			mode := streamPretty
			switch {
			case raw:
				mode = streamRaw
			case wantJSON():
				mode = streamResult
			}
			pr, pw := io.Pipe()
			done := make(chan struct{})
			var result promptResult
			var finished bool
			go func() {
				defer close(done)
				result, finished = renderStream(pr, os.Stdout, mode)
				io.Copy(io.Discard, pr)
			}()
			code, err := agentproto.RunExec(conn, agentproto.Exec{Cmd: argv, Cwd: cwd}, agentproto.ExecIO{Stdout: pw, Stderr: os.Stderr})
			pw.Close()
			<-done
			if mode == streamResult && finished {
				printJSON(result)
			}
			return exitWith(code, err)
		},
	}
	cmd.Flags().StringVar(&cwd, "cwd", "", "directory to run in (relative to /home/user)")
	cmd.Flags().StringVar(&model, "model", "", "Claude model to use (default: the session model in Settings)")
	cmd.Flags().BoolVarP(&cont, "continue", "c", false, "continue the most recent conversation in that directory")
	cmd.Flags().BoolVar(&raw, "raw", false, "print Claude's raw stream-json events")
	return cmd
}

type streamEvent struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	Message struct {
		Content []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
	} `json:"message"`
	Result     string  `json:"result"`
	SessionID  string  `json:"session_id"`
	Cost       float64 `json:"total_cost_usd"`
	DurationMS int     `json:"duration_ms"`
	NumTurns   int     `json:"num_turns"`
	IsError    bool    `json:"is_error"`
	APIError   string  `json:"api_error"`
	Model      string  `json:"model"`
	Cwd        string  `json:"cwd"`
}

func renderStream(r io.Reader, w io.Writer, mode streamMode) (promptResult, bool) {
	var result promptResult
	finished := false
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if mode == streamRaw {
			w.Write(append(line, '\n'))
			continue
		}
		var ev streamEvent
		if json.Unmarshal(line, &ev) != nil {
			if mode == streamPretty {
				fmt.Fprintln(w, string(line))
			}
			continue
		}
		switch ev.Type {
		case "system":
			if ev.Subtype == "init" {
				result.Model, result.Cwd, result.SessionID = ev.Model, ev.Cwd, ev.SessionID
				if mode == streamPretty {
					fmt.Fprintln(os.Stderr, dim(fmt.Sprintf("› claude · %s · %s", ev.Model, ev.Cwd)))
				}
			}
		case "assistant":
			if mode != streamPretty {
				continue
			}
			for _, part := range ev.Message.Content {
				switch part.Type {
				case "text":
					if strings.TrimSpace(part.Text) != "" {
						fmt.Fprintln(w, part.Text)
					}
				case "tool_use":
					fmt.Fprintln(w, cyan("⏺ ")+bold(part.Name)+dim("("+summarizeInput(part.Input)+")"))
				}
			}
		case "result":
			finished = true
			result.Result, result.IsError, result.NumTurns, result.DurationMS, result.CostUSD = ev.Result, ev.IsError, ev.NumTurns, ev.DurationMS, ev.Cost
			result.SessionID = firstNonEmpty(ev.SessionID, result.SessionID)
			if ev.IsError && (ev.APIError == "no_credential" || strings.Contains(ev.Result, "Not logged in")) {
				fmt.Fprintln(os.Stderr, yellow("› Claude has no credentials in this sandbox: run 'bat config claude' to sign sandboxes in"))
			}
			if mode != streamPretty {
				continue
			}
			status := green("done")
			if ev.IsError {
				status = red("failed")
				if ev.Result != "" {
					fmt.Fprintln(os.Stderr, red(ev.Result))
				}
			}
			fmt.Fprintln(os.Stderr, dim(fmt.Sprintf("› %s in %.1fs · %s", status, float64(ev.DurationMS)/1000, plural(ev.NumTurns, "turn"))))
		}
	}
	return result, finished
}

func summarizeInput(raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, k := range []string{"command", "file_path", "path", "pattern", "url", "description", "prompt"} {
		if v, ok := m[k].(string); ok {
			v = strings.ReplaceAll(v, "\n", " ")
			if len(v) > 80 {
				v = v[:77] + "..."
			}
			return v
		}
	}
	return ""
}
