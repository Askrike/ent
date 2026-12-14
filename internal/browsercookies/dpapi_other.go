//go:build !windows

package browsercookies

import "errors"

func unprotectForCurrentUser([]byte) ([]byte, error) {
	return nil, errors.New("DPAPI only exists on Windows")
}

func explainLockedFile(err error, _ string) error {
	return err
}
