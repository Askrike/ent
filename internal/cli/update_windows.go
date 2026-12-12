package cli

import "os"

const executableSuffix = ".exe"

func swapBinary(next, exe string) error {
	previous := exe + ".old"
	os.Remove(previous)
	if err := os.Rename(exe, previous); err != nil {
		return err
	}
	if err := os.Rename(next, exe); err != nil {
		os.Rename(previous, exe)
		return err
	}
	return nil
}
