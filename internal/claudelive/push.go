package claudelive

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"time"
)

type ChannelMeta struct {
	MsgID   string `json:"msg_id,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Sender  string `json:"sender,omitempty"`
	Routine string `json:"routine,omitempty"`
}

type ChannelPush struct {
	Content string      `json:"content"`
	Meta    ChannelMeta `json:"meta"`
}

type PushAnswer struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

func PushToChannel(socket string, p ChannelPush) error {
	conn, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	line, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if _, err := conn.Write(append(line, '\n')); err != nil {
		return err
	}
	raw, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return err
	}
	var a PushAnswer
	if err := json.Unmarshal(raw, &a); err != nil {
		return err
	}
	if !a.OK {
		if a.Error == "" {
			a.Error = "the channel refused the message"
		}
		return errors.New(a.Error)
	}
	return nil
}
