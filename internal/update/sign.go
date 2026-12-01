package update

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Keys are the update signing keys this image trusts: base64 raw ed25519
// public keys, one per *.pub file (e.g. /usr/share/freeraid/update-keys).
func LoadKeys(dir string) ([]ed25519.PublicKey, error) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.pub"))
	var keys []ed25519.PublicKey
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
		if err != nil || len(k) != ed25519.PublicKeySize {
			return nil, errors.New("bad update key " + f)
		}
		keys = append(keys, ed25519.PublicKey(k))
	}
	return keys, nil
}

// Verify checks a base64 signature over data against any trusted key.
func Verify(keys []ed25519.PublicKey, data []byte, sig string) bool {
	s, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sig))
	if err != nil {
		return false
	}
	for _, k := range keys {
		if ed25519.Verify(k, data, s) {
			return true
		}
	}
	return false
}
