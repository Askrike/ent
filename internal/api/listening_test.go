package api

import "testing"

func TestServesHomeFolderLooksAtTheGivenPortOnly(t *testing.T) {
	listening := []ListeningPort{{Port: 8000, ServesHome: true}, {Port: 3000}}
	if !ServesHomeFolder(listening, 8000) {
		t.Fatal("port 8000 serves the home folder")
	}
	if ServesHomeFolder(listening, 3000) || ServesHomeFolder(listening, 9000) {
		t.Fatal("only port 8000 serves the home folder")
	}
}
