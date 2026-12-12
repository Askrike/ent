//go:build !windows

package cli

import "os"

func keyReader(int) func() ([]string, error) {
	buf := make([]byte, 8)
	return func() ([]string, error) {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			return nil, err
		}
		return splitKeys(buf[:n]), nil
	}
}
