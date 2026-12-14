package browsercookies

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
)

var dpapiPrefix = []byte("DPAPI")

func windowsChromiumKey(localStatePath string) ([]byte, error) {
	raw, err := os.ReadFile(localStatePath)
	if err != nil {
		return nil, err
	}
	var state struct {
		OSCrypt struct {
			EncryptedKey string `json:"encrypted_key"`
		} `json:"os_crypt"`
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, err
	}
	sealed, err := base64.StdEncoding.DecodeString(state.OSCrypt.EncryptedKey)
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(sealed, dpapiPrefix) {
		return nil, errors.New("the key is not protected with DPAPI")
	}
	return unprotectForCurrentUser(sealed[len(dpapiPrefix):])
}
