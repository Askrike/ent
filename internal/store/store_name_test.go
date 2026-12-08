package store

import (
	"errors"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

func TestCreatingASecondSandboxWithTheSameNameSaysSo(t *testing.T) {
	s := openTestStore(t)
	rec := SandboxRecord{Sandbox: api.Sandbox{ID: "sb1", Name: "twin", State: api.SandboxCreating, CreatedAt: time.Now()}}
	if err := s.CreateSandbox(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	rec.ID = "sb2"
	if err := s.CreateSandbox(t.Context(), rec); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("got %v", err)
	}
}
