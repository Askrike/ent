package resume

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/anforsm/bat.dev/internal/agentproto"
)

type Dialer func(ctx context.Context) (net.Conn, error)

const (
	reconnectFor    = 10 * time.Minute
	attemptTimeout  = 20 * time.Second
	maxRetryBackoff = 5 * time.Second
)

type permanentError struct{ err error }

func (e permanentError) Error() string { return e.err.Error() }

func (e permanentError) Unwrap() error { return e.err }

func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanentError{err}
}

func isPermanent(err error) bool {
	var p permanentError
	return errors.As(err, &p)
}

func Dial(ctx context.Context, dial Dialer) (net.Conn, error) {
	return DialWatching(ctx, dial, nil)
}

func DialWatching(ctx context.Context, dial Dialer, linked func(up bool)) (net.Conn, error) {
	conn, err := dial(ctx)
	if err != nil {
		return nil, err
	}
	ac, resp, err := agentproto.Handshake(conn, agentproto.Request{Op: agentproto.OpResume, Resume: &agentproto.Resume{}})
	if err != nil {
		conn.Close()
		if strings.Contains(err.Error(), "unknown op") {
			return dial(ctx)
		}
		return nil, err
	}
	s := newSession()
	c := &client{s: s, id: resp.Session, dial: dial, linked: linked}
	s.onDetach = c.reconnect
	if _, err := s.attach(ac, resp.Received); err != nil {
		return nil, err
	}
	return s, nil
}

type client struct {
	s      *Session
	id     string
	dial   Dialer
	linked func(up bool)
}

func (c *client) tell(up bool) {
	if c.linked != nil {
		c.linked(up)
	}
}

func (c *client) reconnect() {
	c.tell(false)
	go func() {
		giveUp := time.Now().Add(reconnectFor)
		backoff := 250 * time.Millisecond
		for {
			select {
			case <-c.s.Done():
				return
			default:
			}
			err := c.attempt()
			if err == nil {
				c.tell(true)
				return
			}
			if err == ErrExpired || strings.Contains(err.Error(), ErrExpired.Error()) {
				c.s.endAfterLostPeer(ErrExpired)
				return
			}
			if isPermanent(err) {
				c.s.endAfterLostPeer(err)
				return
			}
			if time.Now().After(giveUp) {
				c.s.endAfterLostPeer(err)
				return
			}
			time.Sleep(backoff)
			backoff = min(backoff*2, maxRetryBackoff)
		}
	}()
}

func (c *client) attempt() error {
	ctx, cancel := context.WithTimeout(context.Background(), attemptTimeout)
	defer cancel()
	conn, err := c.dial(ctx)
	if err != nil {
		return err
	}
	conn.SetDeadline(time.Now().Add(attemptTimeout))
	ac, resp, err := agentproto.Handshake(conn, agentproto.Request{Op: agentproto.OpResume, Resume: &agentproto.Resume{ID: c.id, Received: c.s.takeover()}})
	if err != nil {
		conn.Close()
		return err
	}
	conn.SetDeadline(time.Time{})
	_, err = c.s.attach(ac, resp.Received)
	return err
}
