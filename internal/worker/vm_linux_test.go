package worker

import (
	"fmt"
	"sync"
	"testing"

	"github.com/anforsm/bat.dev/internal/api"
)

func TestConcurrentCreatesGetDistinctAddresses(t *testing.T) {
	n, err := ParseNetwork("10.99.0.0/24")
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(Paths{}, n, nil)
	const count = 40
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := m.reserve(api.SandboxSpec{ID: fmt.Sprintf("sb%d", i)}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	seen := map[string]string{}
	for id, v := range m.vms {
		if other, dup := seen[v.IP]; dup {
			t.Fatalf("%s and %s were both given %s, so each could read the other's metadata", id, other, v.IP)
		}
		seen[v.IP] = id
	}
	if len(seen) != count {
		t.Fatalf("got %d sandboxes, want %d", len(seen), count)
	}
}
