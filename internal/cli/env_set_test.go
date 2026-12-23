package cli

import (
	"io"
	"maps"
	"strings"
	"testing"
)

func TestEnvSetWithOnlyAKeyReadsTheValueInsteadOfTheCommandLine(t *testing.T) {
	asked := ""
	read := func(prompt string) (string, error) {
		asked = prompt
		return "sk-secret", nil
	}
	got, err := envToSet([]string{"OPENAI_API_KEY"}, read)
	if err != nil || !maps.Equal(got, map[string]string{"OPENAI_API_KEY": "sk-secret"}) || asked != "Value for OPENAI_API_KEY (not shown): " {
		t.Fatalf("got %v %v, asked %q", got, err, asked)
	}
	asked = ""
	got, err = envToSet([]string{"A=1", "B=2"}, read)
	if err != nil || !maps.Equal(got, map[string]string{"A": "1", "B": "2"}) || asked != "" {
		t.Fatalf("pairs: got %v %v, asked %q", got, err, asked)
	}
	if _, err := envToSet([]string{"A=1", "B"}, read); err == nil {
		t.Fatal("a bare key among pairs was accepted")
	}
	if _, err := envToSet([]string{"A"}, func(string) (string, error) { return "", io.EOF }); err == nil || err.Error() != "no value for A: type it, pipe it in, or give A=VALUE" {
		t.Fatalf("empty stdin: %v", err)
	}
}

func TestEnvSetRefusesAnEmptyTypedValueButKeepsAnExplicitEmptyPair(t *testing.T) {
	empty := func(string) (string, error) { return "", nil }
	if _, err := envToSet([]string{"A"}, empty); err == nil || err.Error() != "the value was empty, so A was not saved: type or paste it, or give A= to save an empty value" {
		t.Fatalf("empty typed value: %v", err)
	}
	got, err := envToSet([]string{"A="}, empty)
	if err != nil || !maps.Equal(got, map[string]string{"A": ""}) {
		t.Fatalf("explicit empty pair: %v %v", got, err)
	}
}

func TestEnvRmOfAMissingKeySaysItIsNotSet(t *testing.T) {
	if got := notSetError([]string{"A"}).Error(); got != "A is not set, so nothing to remove: ent env ls lists the variables you have" {
		t.Fatalf("got %q", got)
	}
	if got := notSetError([]string{"A", "B"}).Error(); !strings.HasPrefix(got, "A, B are not set") {
		t.Fatalf("got %q", got)
	}
}
