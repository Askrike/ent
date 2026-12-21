package cli

import (
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
)

func TestTokenNamedTakesAnIdOrAUniqueName(t *testing.T) {
	tokens := []api.APIToken{{ID: "aaa111", Name: "ci"}, {ID: "bbb222", Name: "deploy"}, {ID: "ccc333", Name: "deploy"}, {ID: "ddd444", Name: "aaa111"}}
	if got, err := tokenNamed(tokens, "ci"); err != nil || got.ID != "aaa111" {
		t.Fatalf("by name: %v, %v", got, err)
	}
	if got, err := tokenNamed(tokens, "ccc333"); err != nil || got.ID != "ccc333" {
		t.Fatalf("by id: %v, %v", got, err)
	}
	if got, err := tokenNamed(tokens, "aaa111"); err != nil || got.ID != "aaa111" {
		t.Fatalf("an id wins over a name: %v, %v", got, err)
	}
	if _, err := tokenNamed(tokens, "deploy"); err == nil || !strings.Contains(err.Error(), "2 tokens are named deploy: revoke one by its id (bbb222, ccc333)") {
		t.Fatalf("two tokens with one name: %v", err)
	}
	if _, err := tokenNamed(tokens, "nope"); err == nil || !strings.Contains(err.Error(), "ent tokens ls lists yours") {
		t.Fatalf("unknown: %v", err)
	}
}
