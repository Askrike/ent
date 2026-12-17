package claudelive

import "testing"

func TestEveryPasteUsesItsOwnTmuxBuffer(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		name := pasteBufferName()
		if seen[name] {
			t.Fatalf("two pastes shared the tmux buffer %q, so concurrent deliveries could type one session's message into another", name)
		}
		seen[name] = true
	}
}
