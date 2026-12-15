package secretredact

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
)

const askTimeout = 500 * time.Millisecond

var (
	typedMu sync.Mutex
	typed   []string
)

func Remember(secret string) {
	if secret == "" {
		return
	}
	typedMu.Lock()
	defer typedMu.Unlock()
	for _, s := range typed {
		if s == secret {
			return
		}
	}
	typed = append(typed, secret)
}

func Remembered() []string {
	typedMu.Lock()
	defer typedMu.Unlock()
	return append([]string(nil), typed...)
}

func Dir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "/home/user"
	}
	return filepath.Join(home, ".cache", "ent", "typed-secrets")
}

type Holder struct {
	ln   net.Listener
	path string
}

func Hold(dir string) (*Holder, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	os.Chmod(dir, 0o700)
	path := filepath.Join(dir, strconv.Itoa(os.Getpid())+".sock")
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	os.Chmod(path, 0o600)
	h := &Holder{ln: ln, path: path}
	go h.serve()
	return h, nil
}

func (h *Holder) serve() {
	for {
		conn, err := h.ln.Accept()
		if err != nil {
			return
		}
		conn.SetDeadline(time.Now().Add(askTimeout))
		json.NewEncoder(conn).Encode(Remembered())
		conn.Close()
	}
}

func (h *Holder) Close() {
	h.ln.Close()
	os.Remove(h.path)
}

func Collect(dir string) []string {
	socks, _ := filepath.Glob(filepath.Join(dir, "*.sock"))
	var (
		mu  sync.Mutex
		all []string
		wg  sync.WaitGroup
	)
	for _, sock := range socks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			secrets, err := ask(sock)
			if errors.Is(err, syscall.ECONNREFUSED) {
				os.Remove(sock)
			}
			mu.Lock()
			all = append(all, secrets...)
			mu.Unlock()
		}()
	}
	wg.Wait()
	return append(all, Remembered()...)
}

func ask(sock string) ([]string, error) {
	conn, err := net.DialTimeout("unix", sock, askTimeout)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(askTimeout))
	var secrets []string
	err = json.NewDecoder(conn).Decode(&secrets)
	return secrets, err
}
