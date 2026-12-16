package server

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
)

const (
	rfbSetPixelFormat           = 0
	rfbSetEncodings             = 2
	rfbFramebufferUpdateRequest = 3
	rfbKeyEvent                 = 4
	rfbPointerEvent             = 5
	rfbClientCutText            = 6
	rfbEnableContinuousUpdates  = 150
	rfbClientFence              = 248
	rfbSetDesktopSize           = 251
	rfbSecurityNone             = 1
	rfbMaxCutText               = 1 << 20
	rfbMaxEncodings             = 1024
	rfbMaxScreens               = 64
)

var errViewOnlyRFB = errors.New("this desktop is shared with you to watch only")

type viewOnlyRFB struct {
	io.ReadWriteCloser
	in      *bufio.Reader
	pending []byte
	stage   int
	legacy  bool
}

func newViewOnlyRFB(client io.ReadWriteCloser) *viewOnlyRFB {
	return &viewOnlyRFB{ReadWriteCloser: client, in: bufio.NewReader(client)}
}

func (v *viewOnlyRFB) Read(p []byte) (int, error) {
	for len(v.pending) == 0 {
		chunk, err := v.next()
		if err != nil {
			return 0, err
		}
		v.pending = chunk
	}
	n := copy(p, v.pending)
	v.pending = v.pending[n:]
	return n, nil
}

func (v *viewOnlyRFB) take(n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := io.ReadFull(v.in, b)
	return b, err
}

func (v *viewOnlyRFB) skip(n int) error {
	_, err := v.in.Discard(n)
	return err
}

func (v *viewOnlyRFB) next() ([]byte, error) {
	switch v.stage {
	case 0:
		version, err := v.take(12)
		if err != nil {
			return nil, err
		}
		v.legacy = string(version) == "RFB 003.003\n"
		v.stage = 1
		if v.legacy {
			v.stage = 2
		}
		return version, nil
	case 1:
		security, err := v.take(1)
		if err != nil {
			return nil, err
		}
		if security[0] != rfbSecurityNone {
			return nil, errViewOnlyRFB
		}
		v.stage = 2
		return security, nil
	case 2:
		if _, err := v.take(1); err != nil {
			return nil, err
		}
		v.stage = 3
		return []byte{1}, nil
	}
	return v.message()
}

func (v *viewOnlyRFB) message() ([]byte, error) {
	head, err := v.in.Peek(1)
	if err != nil {
		return nil, err
	}
	switch head[0] {
	case rfbSetPixelFormat:
		return v.take(20)
	case rfbFramebufferUpdateRequest, rfbEnableContinuousUpdates:
		return v.take(10)
	case rfbSetEncodings:
		fixed, err := v.in.Peek(4)
		if err != nil {
			return nil, err
		}
		count := int(binary.BigEndian.Uint16(fixed[2:4]))
		if count > rfbMaxEncodings {
			return nil, errViewOnlyRFB
		}
		return v.take(4 + 4*count)
	case rfbClientFence:
		fixed, err := v.in.Peek(9)
		if err != nil {
			return nil, err
		}
		return v.take(9 + int(fixed[8]))
	case rfbKeyEvent:
		return nil, v.skip(8)
	case rfbPointerEvent:
		return nil, v.skip(6)
	case rfbClientCutText:
		fixed, err := v.in.Peek(8)
		if err != nil {
			return nil, err
		}
		length := int32(binary.BigEndian.Uint32(fixed[4:8]))
		if length < 0 {
			length = -length
		}
		if length > rfbMaxCutText {
			return nil, errViewOnlyRFB
		}
		return nil, v.skip(8 + int(length))
	case rfbSetDesktopSize:
		fixed, err := v.in.Peek(8)
		if err != nil {
			return nil, err
		}
		screens := int(fixed[6])
		if screens > rfbMaxScreens {
			return nil, errViewOnlyRFB
		}
		return nil, v.skip(8 + 16*screens)
	}
	return nil, errViewOnlyRFB
}
