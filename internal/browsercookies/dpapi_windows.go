package browsercookies

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

func unprotectForCurrentUser(sealed []byte) ([]byte, error) {
	if len(sealed) == 0 {
		return nil, errors.New("empty key")
	}
	in := windows.DataBlob{Size: uint32(len(sealed)), Data: &sealed[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}

func explainLockedFile(err error, browser string) error {
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return fmt.Errorf("%s keeps its cookies locked while it runs: close every %s window, then try again (%w)", browser, browser, err)
	}
	return err
}
