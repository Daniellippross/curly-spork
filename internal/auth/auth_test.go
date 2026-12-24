package auth

import (
	"strings"
	"testing"
)

func TestHashAndVerify(t *testing.T) {
	hash := Hash("correct horse battery")
	if strings.Contains(hash, "horse") || hash == Hash("correct horse battery") {
		t.Errorf("hash %q is not salted and one-way", hash)
	}
	if !Verify("correct horse battery", hash) {
		t.Error("the right password was refused")
	}
	for _, wrong := range []string{"", "correct horse batter", "Correct horse battery"} {
		if Verify(wrong, hash) {
			t.Errorf("wrong password %q was accepted", wrong)
		}
	}
	for _, bad := range []string{"", "plain", "$argon2id$v=19$m=1,t=0,p=0$$", "$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$"} {
		if Verify("", bad) {
			t.Errorf("malformed hash %q was accepted", bad)
		}
	}
}

func TestNormalizeEmail(t *testing.T) {
	if got, err := NormalizeEmail("  Ada@Example.COM "); err != nil || got != "ada@example.com" {
		t.Errorf("got %q, %v", got, err)
	}
	for _, bad := range []string{"", "ada", "ada@", "Ada <ada@example.com>", "a@b.c, d@e.f", strings.Repeat("a", 250) + "@example.com"} {
		if got, err := NormalizeEmail(bad); err == nil {
			t.Errorf("NormalizeEmail(%q) = %q, want an error", bad, got)
		}
	}
}

func TestCheckPassword(t *testing.T) {
	for password, ok := range map[string]bool{"": false, "ninechars": false, "tencharsss": true, "пароль1234": true, strings.Repeat("x", 201): false} {
		if err := CheckPassword(password); (err == nil) != ok {
			t.Errorf("CheckPassword(%q) = %v", password, err)
		}
	}
}
