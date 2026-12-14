// Package anahtar derives Kalkan's file keys from a passphrase, so that
// no key file has to sit next to the data it protects.
//
// Without a passphrase, the audit log and the vault keep a random key in
// "<file>.anahtar". That is convenient, but a copied folder (a USB stick,
// a backup) then carries both the lock and the key. With KALKAN_PAROLA
// set, each key is derived with PBKDF2-SHA256 from the passphrase and a
// random, non-secret salt kept in "<file>.tuz"; nothing secret is
// written to disk.
package anahtar

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Env is the environment variable that holds the passphrase.
const Env = "KALKAN_PAROLA"

// MinLen is the shortest passphrase accepted.
const MinLen = 12

// Iterations is the PBKDF2 work factor (OWASP 2023 öneri değeri).
var Iterations = 600_000

// Passphrase returns the passphrase from the environment, or "" if unset.
func Passphrase() string { return os.Getenv(Env) }

// Derive returns a 32-byte key for the file at path. purpose separates
// keys of different files that share a passphrase ("denetim", "kasa").
// The salt is read from "<path>.tuz" or created there.
//
// It refuses to run when "<path>.anahtar" exists: that file holds the key
// the data was written with, and silently switching keys would make the
// vault unreadable and the audit fingerprints unsearchable.
func Derive(path, purpose, pass string) ([]byte, error) {
	if len([]rune(pass)) < MinLen {
		return nil, fmt.Errorf("%s en az %d karakter olmalı", Env, MinLen)
	}
	if _, err := os.Stat(path + ".anahtar"); err == nil {
		return nil, fmt.Errorf("%s.anahtar dosyası var; veri o anahtarla yazılmış. Parolaya geçmek için %s değişkenini kaldırın ya da veriyi ve anahtar dosyasını yeni bir klasöre taşıyıp baştan başlayın", path, Env)
	}
	salt, err := loadSalt(path + ".tuz")
	if err != nil {
		return nil, err
	}
	return pbkdf2.Key(sha256.New, pass, append([]byte("kvkk-kalkan/"+purpose+"/"), salt...), Iterations, 32)
}

func loadSalt(path string) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil {
		s, err := hex.DecodeString(strings.TrimSpace(string(b)))
		if err != nil || len(s) < 16 {
			return nil, fmt.Errorf("%s bozuk: 32 hex karakter bekleniyordu", path)
		}
		return s, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	s := make([]byte, 16)
	if _, err := rand.Read(s); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(s)+"\n"), 0o600); err != nil {
		return nil, err
	}
	return s, nil
}
