//go:build !windows

package cli

import "os"

const executableSuffix = ""

func swapBinary(next, exe string) error {
	return os.Rename(next, exe)
}
