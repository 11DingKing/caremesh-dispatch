package security

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

func TestTokenGenerationAndDigest(t *testing.T) {
	t.Parallel()
	plain, digest, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) < 40 {
		t.Fatalf("token too short: %d", len(plain))
	}
	if len(digest) != 64 {
		t.Fatalf("digest length=%d", len(digest))
	}
	if digest != DigestToken(plain) {
		t.Fatal("digest mismatch")
	}
	plain2, digest2, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if plain == plain2 || digest == digest2 {
		t.Fatal("tokens must be unique")
	}
	if strings.Contains(digest, plain) {
		t.Fatal("digest leaked token")
	}
}

func TestConcurrentTokenUniqueness(t *testing.T) {
	t.Parallel()
	const workers = 32
	const rounds = 50
	seen := make(map[string]bool, workers*rounds)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < rounds; j++ {
				plain, _, err := NewToken()
				if err != nil {
					t.Errorf("NewToken: %v", err)
					return
				}
				if plain == strings.Repeat("A", 43) { // all-zero 32 bytes encode as "AAAA..."
					t.Errorf("degenerated all-zero token")
				}
				mu.Lock()
				if seen[plain] {
					t.Errorf("duplicate token across concurrent logins")
				}
				seen[plain] = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
}

func TestDigestTokenIsDeterministic(t *testing.T) {
	t.Parallel()
	first := DigestToken("known-token-value")
	second := DigestToken("known-token-value")
	third := DigestToken("known-token-value-2")
	if first != second {
		t.Fatal("same token produced different digest")
	}
	if first == third {
		t.Fatal("different tokens produced same digest")
	}
}

func TestParseBearer(t *testing.T) {
	t.Parallel()
	token := strings.Repeat("a", 43)
	cases := []struct {
		name, header string
		ok           bool
	}{
		{"normal", "Bearer " + token, true}, {"case insensitive", "bearer " + token, true}, {"extra whitespace", "  Bearer   " + token + "  ", true}, {"missing", "", false}, {"basic", "Basic " + token, false}, {"short", "Bearer short", false}, {"three parts", "Bearer " + token + " trailing", false},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseBearer(tc.header)
			if tc.ok {
				if err != nil || got != token {
					t.Fatalf("got=%q err=%v", got, err)
				}
			} else if err == nil {
				t.Fatalf("expected error, got %q", got)
			}
		})
	}
}

func TestPasswordValidation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, password string
		ok             bool
	}{
		{"valid", "correct-horse-9", true}, {"unicode", "照护服务安全密码8号", true}, {"too short", "short1", false}, {"no digit", "long-password-only", false}, {"no letter", "1234567890123", false}, {"too long", strings.Repeat("a", 128) + "1", false},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			err := ValidatePassword(tc.password)
			if tc.ok && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestPasswordHashVerification(t *testing.T) {
	password := "caremesh-password-7"
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if hash == password {
		t.Fatal("password was not hashed")
	}
	if err := VerifyPassword(hash, password); err != nil {
		t.Fatalf("verification failed: %v", err)
	}
	if err := VerifyPassword(hash, "wrong-password-7"); err == nil {
		t.Fatal("wrong password accepted")
	}
	if err := VerifyPassword("", password); err == nil {
		t.Fatal("empty hash accepted")
	}
	if err := VerifyPassword(hash, ""); err == nil {
		t.Fatal("empty password accepted")
	}
}

func TestHashPasswordRejectsWeakInput(t *testing.T) {
	t.Parallel()
	_, err := HashPassword("weak")
	if err == nil {
		t.Fatal("weak password hashed")
	}
	if errors.Is(err, nil) {
		t.Fatal("unexpected nil classification")
	}
}
