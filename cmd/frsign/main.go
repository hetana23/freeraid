// Command frsign makes update signing keys and signs release indexes.
//
//	frsign keygen <dir>          writes signing.key (private, 0600) and signing.pub
//	frsign sign <key> <file>     writes <file>.sig (base64 ed25519 signature)
//
// The private key never goes into the repository or an image; images carry
// only *.pub files (/usr/share/freeraid/update-keys). docs/ko/design-os-image.md §6.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "frsign:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 2 && args[0] == "keygen":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(args[1], 0o700); err != nil {
			return err
		}
		kp := filepath.Join(args[1], "signing.key")
		if _, err := os.Stat(kp); err == nil {
			return fmt.Errorf("%s exists; refusing to overwrite a signing key", kp)
		}
		if err := os.WriteFile(kp, []byte(base64.StdEncoding.EncodeToString(priv)+"\n"), 0o600); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(args[1], "signing.pub"), []byte(base64.StdEncoding.EncodeToString(pub)+"\n"), 0o644)
	case len(args) == 3 && args[0] == "sign":
		b, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		priv, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
		if err != nil || len(priv) != ed25519.PrivateKeySize {
			return fmt.Errorf("%s is not an ed25519 signing key", args[1])
		}
		data, err := os.ReadFile(args[2])
		if err != nil {
			return err
		}
		sig := ed25519.Sign(ed25519.PrivateKey(priv), data)
		return os.WriteFile(args[2]+".sig", []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o644)
	}
	return fmt.Errorf("usage: frsign keygen <dir> | frsign sign <key> <file>")
}
