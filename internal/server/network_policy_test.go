package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseNetworkPolicy(t *testing.T) {
	empty, err := parseNetworkPolicy("")
	if err != nil || len(empty.BlockedTCPPorts) != 0 {
		t.Errorf("empty setting gave %+v, %v", empty, err)
	}
	policy, err := parseNetworkPolicy("587, 25,465,25")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(policy.BlockedTCPPorts) != "[25 465 587]" {
		t.Errorf("got %v", policy.BlockedTCPPorts)
	}
	tooMany := make([]string, 65)
	for i := range tooMany {
		tooMany[i] = fmt.Sprint(i + 1)
	}
	for _, bad := range []string{"0", "65536", "-1", "smtp", "25-30", "25;465", strings.Join(tooMany, ",")} {
		if _, err := parseNetworkPolicy(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
