package selfupdate

import "errors"

func signalHangup(int) error {
	return errors.New("handover is not supported on Windows")
}
