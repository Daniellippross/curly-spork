// Package auth checks and hashes the credentials people sign up with.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/mail"
	"runtime"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

var (
	ErrEmail    = errors.New("enter a valid email address")
	ErrPassword = errors.New("passwords need 10 to 200 characters")
)

// NormalizeEmail returns the form of an email address that identifies an
// account, so that capitals and stray spaces do not lock anyone out.
func NormalizeEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || len(email) > 254 {
		return "", ErrEmail
	}
	return email, nil
}

// CheckPassword reports whether a new password is acceptable. Length is the
// only rule: it matters far more than a mix of symbols.
func CheckPassword(password string) error {
	if n := utf8.RuneCountInString(password); n < 10 || n > 200 {
		return ErrPassword
	}
	return nil
}

// The argon2id settings recommended by OWASP. They are stored with each hash,
// so they can be raised later without breaking existing passwords.
const (
	memoryKiB = 19 * 1024
	passes    = 2
	threads   = 1
	saltBytes = 16
	keyBytes  = 32
	hashForm  = "$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s"
)

// Hashing is slow and uses a lot of memory on purpose. This limits how many
// run at once, so that a flood of logins cannot exhaust the machine.
var slots = make(chan struct{}, runtime.GOMAXPROCS(0))

func derive(password string, salt []byte, t, m uint32, p uint8, size uint32) []byte {
	slots <- struct{}{}
	defer func() { <-slots }()
	return argon2.IDKey([]byte(password), salt, t, m, p, size)
}

// Hash returns a salted hash of the password, safe to store.
func Hash(password string) string {
	salt := make([]byte, saltBytes)
	rand.Read(salt) // never fails: the program aborts if the system has no randomness
	key := derive(password, salt, passes, memoryKiB, threads, keyBytes)
	b64 := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf(hashForm, argon2.Version, memoryKiB, passes, threads, b64(salt), b64(key))
}

// Verify reports whether the password is the one that was hashed.
func Verify(password, hash string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return false
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil || t == 0 || p == 0 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare(derive(password, salt, t, m, p, uint32(len(want))), want) == 1
}
