package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

type probe struct {
	Name     string `json:"name"`
	Selector string `json:"selector"`
	Tail     int    `json:"tail,omitempty"`
}

var defaultProbes = []probe{
	{Name: "status", Selector: ".transcript-page .session-pill, .transcript-page .session-glyph"},
	{Name: "live", Selector: ".live"},
	{Name: "bar", Selector: ".transcript-bar"},
	{Name: "transcript", Tail: 6, Selector: ".transcript .msg-user, .transcript .msg-assistant-wrap, .transcript .tool-group, .transcript .tool:not(.tool-group .tool), .transcript .ask, .transcript .transcript-notice"},
	{Name: "labels", Tail: 6, Selector: ".transcript .msg-user-state, .transcript .msg-user-from"},
	{Name: "activity", Selector: ".transcript-working, .transcript-waiting, .transcript-loading, .transcript-empty, .transcript-earlier, .jump-latest"},
	{Name: "mailbox", Selector: ".mailbox-item"},
	{Name: "mailbox-controls", Selector: ".mailbox-label, .mailbox-from, .mailbox-actions button, .mailbox-problem, .mailbox-note"},
	{Name: "composer", Selector: ".composer-input, .composer-send, .composer-stop, .slash-menu, .quick-keys"},
	{Name: "banners", Selector: ".callout, .ask, .routine-card, [role=alert]"},
	{Name: "dialogs", Selector: "[role=dialog], [role=alertdialog]"},
	{Name: "toasts", Selector: ".toasts .toast"},
	{Name: "heading", Selector: "main h1, .transcript-title"},
}

func parseProbe(name, selector string) (probe, error) {
	p := probe{Name: name, Selector: strings.TrimSpace(selector)}
	if base, tail, ok := strings.Cut(name, ":"); ok {
		n, err := strconv.Atoi(tail)
		if err != nil || n < 1 {
			return p, fmt.Errorf("probe %q: the part after the colon must be how many matches from the end to keep", name)
		}
		p.Name, p.Tail = base, n
	}
	if p.Name == "" || p.Name == "url" {
		return p, fmt.Errorf("probe name %q is empty or reserved", name)
	}
	return p, nil
}

func setProbe(probes []probe, p probe) []probe {
	out := make([]probe, 0, len(probes)+1)
	replaced := false
	for _, existing := range probes {
		if existing.Name != p.Name {
			out = append(out, existing)
			continue
		}
		if !replaced && p.Selector != "-" {
			out = append(out, p)
		}
		replaced = true
	}
	if !replaced && p.Selector != "-" {
		out = append(out, p)
	}
	return out
}

func loadProbes(path string) ([]probe, error) {
	probes := append([]probe(nil), defaultProbes...)
	if path == "" {
		return probes, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, selector, _ := strings.Cut(line, " ")
		if strings.TrimSpace(selector) == "" {
			return nil, fmt.Errorf("probes %s: %q needs a name and a selector", path, line)
		}
		p, err := parseProbe(name, selector)
		if err != nil {
			return nil, err
		}
		probes = setProbe(probes, p)
	}
	return probes, scanner.Err()
}
