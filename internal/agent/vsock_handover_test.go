package agent

import (
	"io"
	"os"
	"testing"
	"time"

	"github.com/mdlayher/vsock"
	"golang.org/x/sys/unix"
)

func TestVsockListenerSurvivesHandover(t *testing.T) {
	port := uint32(40000 + os.Getpid()%20000)
	old, err := ListenVsock(port)
	if err != nil {
		t.Skipf("vsock unavailable: %v", err)
	}
	defer old.Close()
	before, err := vsock.Dial(vsock.Local, port, nil)
	if err != nil {
		t.Skipf("vsock loopback unavailable: %v", err)
	}
	defer before.Close()
	served, err := old.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer served.Close()

	dup, err := listenerFromFile(dupFile(t, old.file), listenerVsock)
	if err != nil {
		t.Fatal(err)
	}
	defer dup.Close()
	old.Close()

	after, err := vsock.Dial(vsock.Local, port, nil)
	if err != nil {
		t.Fatalf("dial after the old listener closed: %v", err)
	}
	defer after.Close()
	accepted := make(chan error, 1)
	go func() {
		c, err := dup.Accept()
		if err == nil {
			c.Write([]byte("new"))
			c.Close()
		}
		accepted <- err
	}()
	select {
	case err := <-accepted:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the inherited listener did not accept")
	}
	got, _ := io.ReadAll(after)
	if string(got) != "new" {
		t.Fatalf("new connection got %q", got)
	}

	go served.Write([]byte("still here"))
	buf := make([]byte, 10)
	before.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadFull(before, buf); err != nil || string(buf) != "still here" {
		t.Fatalf("connection accepted before the handover broke: %q %v", buf, err)
	}
}

func dupFile(t *testing.T, f *os.File) *os.File {
	t.Helper()
	fd, err := unix.Dup(int(f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	return os.NewFile(uintptr(fd), "inherited")
}
