package agentproto

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"
)

type Conn struct {
	net.Conn
	R *bufio.Reader
}

func (c *Conn) Read(p []byte) (int, error) {
	return c.R.Read(p)
}

func Handshake(conn net.Conn, req Request) (*Conn, Response, error) {
	if err := WriteJSONLine(conn, req); err != nil {
		return nil, Response{}, err
	}
	r := bufio.NewReader(conn)
	var resp Response
	if err := ReadJSONLine(r, &resp); err != nil {
		return nil, resp, err
	}
	if !resp.OK {
		if resp.Error == "" {
			resp.Error = "request failed"
		}
		return nil, resp, errors.New(resp.Error)
	}
	return &Conn{Conn: conn, R: r}, resp, nil
}

type ExecIO struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	Resize <-chan Resize
	Signal <-chan string
}

func RunExec(conn net.Conn, ex Exec, eio ExecIO) (int, error) {
	c, _, err := Handshake(conn, Request{Op: OpExec, Exec: &ex})
	if err != nil {
		return -1, err
	}
	fw := NewFrameWriter(conn)
	done := make(chan struct{})
	defer close(done)
	if eio.Stdin != nil {
		go func() {
			buf := make([]byte, 32<<10)
			for {
				n, err := eio.Stdin.Read(buf)
				if n > 0 {
					if werr := fw.Write(FrameStdin, buf[:n]); werr != nil {
						return
					}
				}
				if err != nil {
					fw.Write(FrameCloseStdin, nil)
					return
				}
			}
		}()
	} else {
		fw.Write(FrameCloseStdin, nil)
	}
	if eio.Resize != nil || eio.Signal != nil {
		go func() {
			for {
				select {
				case <-done:
					return
				case rs, ok := <-eio.Resize:
					if !ok {
						return
					}
					fw.WriteJSON(FrameResize, rs)
				case sig, ok := <-eio.Signal:
					if !ok {
						return
					}
					fw.Write(FrameSignal, []byte(sig))
				}
			}
		}()
	}
	for {
		t, payload, err := ReadFrame(c)
		if err != nil {
			return -1, err
		}
		switch t {
		case FrameStdout:
			if eio.Stdout != nil {
				eio.Stdout.Write(payload)
			}
		case FrameStderr:
			if eio.Stderr != nil {
				eio.Stderr.Write(payload)
			} else if eio.Stdout != nil {
				eio.Stdout.Write(payload)
			}
		case FrameExit:
			var st ExitStatus
			json.Unmarshal(payload, &st)
			if st.Error != "" {
				return st.Code, errors.New(st.Error)
			}
			return st.Code, nil
		}
	}
}

func Ping(conn net.Conn, timeout time.Duration) (Response, error) {
	conn.SetDeadline(time.Now().Add(timeout))
	defer conn.SetDeadline(time.Time{})
	_, resp, err := Handshake(conn, Request{Op: OpPing})
	return resp, err
}
