package server

import (
	"net"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
)

func TestAbandonUnblocksAReadFromASilentSandbox(t *testing.T) {
	left, right := net.Pipe()
	client, err := yamux.Client(left, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := yamux.Server(right, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		if stream, err := server.Accept(); err == nil {
			defer stream.Close()
			time.Sleep(time.Minute)
		}
	}()
	stream, err := client.Open()
	if err != nil {
		t.Fatal(err)
	}
	stream.Write([]byte("hello"))
	read := make(chan error, 1)
	go func() {
		_, err := stream.Read(make([]byte, 1))
		read <- err
	}()
	time.Sleep(50 * time.Millisecond)
	abandon(stream)
	select {
	case <-read:
	case <-time.After(2 * time.Second):
		t.Fatal("a read from a silent sandbox stayed blocked after abandon")
	}
}
