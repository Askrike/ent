package acp

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os"
	"time"

	"github.com/Askrike/ent/internal/api"
)

type Command struct {
	Op        string `json:"op"`
	Text      string `json:"text,omitempty"`
	MessageID string `json:"messageId,omitempty"`
	Interrupt bool   `json:"interrupt,omitempty"`
	Option    string `json:"option,omitempty"`
	Index     int    `json:"index,omitempty"`
	Reject    bool   `json:"reject,omitempty"`
}

type Reply struct {
	OK      bool               `json:"ok"`
	Error   string             `json:"error,omitempty"`
	State   *State             `json:"state,omitempty"`
	Deliver *api.DeliverResult `json:"deliver,omitempty"`
}

func (s *Supervisor) listen(sid string) (net.Listener, error) {
	if err := os.MkdirAll(s.Paths.Dir(), 0o700); err != nil {
		return nil, err
	}
	path := s.Paths.Socket(sid)
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	os.Chmod(path, 0o600)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return ln, nil
}

func (s *Supervisor) serve(c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(time.Minute))
	raw, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil && len(raw) == 0 {
		return
	}
	var cmd Command
	reply := Reply{OK: true}
	if err := json.Unmarshal(raw, &cmd); err != nil {
		reply = Reply{Error: "invalid command"}
	} else {
		reply = s.handle(cmd)
	}
	out, _ := json.Marshal(reply)
	c.Write(append(out, '\n'))
	if cmd.Op == "stop" && reply.OK {
		s.Stop()
	}
}

func (s *Supervisor) handle(cmd Command) Reply {
	switch cmd.Op {
	case "status":
		st := s.Status()
		return Reply{OK: true, State: &st}
	case "prompt":
		res := s.Prompt(cmd)
		return Reply{OK: true, Deliver: &res}
	case "cancel":
		s.Cancel()
		return Reply{OK: true}
	case "answer":
		if err := s.Answer(cmd); err != nil {
			return Reply{Error: err.Error()}
		}
		s.save()
		return Reply{OK: true}
	case "stop":
		return Reply{OK: true}
	}
	return Reply{Error: "unknown command " + cmd.Op}
}

var ErrNotRunning = errors.New("no ACP supervisor runs for this session")

func (p Paths) Send(sid string, cmd Command, timeout time.Duration) (Reply, error) {
	if !ValidSessionID(sid) {
		return Reply{}, errors.New("invalid session id")
	}
	c, err := net.DialTimeout("unix", p.Socket(sid), 2*time.Second)
	if err != nil {
		return Reply{}, ErrNotRunning
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(timeout))
	out, _ := json.Marshal(cmd)
	if _, err := c.Write(append(out, '\n')); err != nil {
		return Reply{}, err
	}
	raw, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		return Reply{}, err
	}
	var r Reply
	if err := json.Unmarshal(raw, &r); err != nil {
		return Reply{}, err
	}
	if !r.OK && r.Error != "" {
		return r, errors.New(r.Error)
	}
	return r, nil
}
