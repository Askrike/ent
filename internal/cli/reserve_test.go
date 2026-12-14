package cli

import "testing"

func TestParseHostMemory(t *testing.T) {
	for in, want := range map[string]int{"auto": 0, "AUTO": 0, "4096": 4096, "4G": 4096, "4 GB": 4096, "6.5g": 6656, "512M": 512, "512mb": 512} {
		got, err := parseHostMemory(in)
		if err != nil || got != want {
			t.Errorf("parseHostMemory(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "0", "-2G", "lots", "4T"} {
		if _, err := parseHostMemory(bad); err == nil {
			t.Errorf("parseHostMemory(%q) accepted", bad)
		}
	}
}
