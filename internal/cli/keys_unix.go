//go:build !windows

package cli

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

const keyPollInterval = 200 * time.Millisecond

func keyReader(fd int) (func() ([]string, error), func()) {
	resized, stop := watchTerminalResize()
	buf := make([]byte, 64)
	return func() ([]string, error) {
		for {
			select {
			case <-resized:
				return nil, nil
			case <-interrupted:
				return nil, context.Canceled
			default:
			}
			var set unix.FdSet
			set.Zero()
			set.Set(fd)
			timeout := unix.NsecToTimeval(keyPollInterval.Nanoseconds())
			n, err := unix.Select(fd+1, &set, nil, nil, &timeout)
			if errors.Is(err, unix.EINTR) || (err == nil && n == 0) {
				continue
			}
			if err != nil {
				break
			}
			read, err := os.Stdin.Read(buf)
			if err != nil {
				return nil, err
			}
			return splitKeys(buf[:read]), nil
		}
		read, err := os.Stdin.Read(buf)
		if err != nil {
			return nil, err
		}
		return splitKeys(buf[:read]), nil
	}, stop
}
