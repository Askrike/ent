package cli

import "testing"

func TestProxyCommandQuotesAPathWithSpaces(t *testing.T) {
	if got := proxyCommandPath(`C:\Users\Ada Lovelace\AppData\Local\Programs\ent\ent.exe`); got != `"C:\Users\Ada Lovelace\AppData\Local\Programs\ent\ent.exe"` {
		t.Fatalf("got %s", got)
	}
	if got := proxyCommandPath("/home/ada/.local/bin/ent"); got != "/home/ada/.local/bin/ent" {
		t.Fatalf("got %s", got)
	}
}
