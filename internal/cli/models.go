package cli

import (
	"fmt"
	"strings"
)

var modelFamilies = []string{"fable", "opus", "sonnet", "haiku"}

var modelAliases = map[string]bool{"default": true, "best": true, "opusplan": true}

func checkModel(flag, model string) error {
	name := strings.ToLower(strings.TrimSpace(model))
	if name == "" || modelAliases[name] {
		return nil
	}
	for _, family := range modelFamilies {
		if strings.Contains(name, family) {
			return nil
		}
	}
	suggestion := ""
	if near := closestWord(name, modelFamilies); near != "" {
		suggestion = fmt.Sprintf("did you mean %s? ", near)
	}
	return fmt.Errorf("%s %q is not a Claude model: %spick fable, opus, sonnet or haiku, or a full id such as claude-opus-5-5", flag, model, suggestion)
}

func modelFlagValue(args []string) string {
	for i, a := range args {
		if a == "--model" && i+1 < len(args) {
			return args[i+1]
		}
		if value, ok := strings.CutPrefix(a, "--model="); ok {
			return value
		}
	}
	return ""
}

func checkClaudeModels(req claudeRequest) error {
	if err := checkModel("--model", modelFlagValue(req.args)); err != nil {
		return err
	}
	return checkModel("--subagent-model", req.subagents)
}

func closestWord(word string, choices []string) string {
	best, bestDistance := "", 3
	for _, choice := range choices {
		if d := editDistance(word, choice); d < bestDistance {
			best, bestDistance = choice, d
		}
	}
	return best
}
