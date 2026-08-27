package auth

import (
	"bytes"
	"context"
	cryptorand "crypto/rand"
	"encoding/base64"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/audit"
	"github.com/11DingKing/caremesh-dispatch/internal/clock"
	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/security"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

type stagedTokenReader struct {
	mu            sync.Mutex
	calls         int
	firstEntered  chan struct{}
	secondWritten chan struct{}
	releaseSecond sync.Once
}

func newStagedTokenReader() *stagedTokenReader {
	return &stagedTokenReader{
		firstEntered:  make(chan struct{}),
		secondWritten: make(chan struct{}),
	}
}

func (r *stagedTokenReader) Read(buffer []byte) (int, error) {
	r.mu.Lock()
	r.calls++
	call := r.calls
	r.mu.Unlock()

	switch call {
	case 1:
		for index := range buffer {
			buffer[index] = 0x11
		}
		close(r.firstEntered)
		<-r.secondWritten
	case 2:
		for index := range buffer {
			buffer[index] = 0x22
		}
		r.releaseSecond.Do(func() { close(r.secondWritten) })
	default:
		for index := range buffer {
			buffer[index] = byte(0x40 + call)
		}
	}
	return len(buffer), nil
}

type loginOutcome struct {
	result LoginResult
	err    error
}

func TestConcurrentLoginsReceiveIndependentSessionTokens(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "concurrent-login.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	now := time.Date(2026, 8, 27, 10, 0, 0, 0, time.UTC)
	passwordHash, err := security.HashPassword("valid-password-7")
	if err != nil {
		t.Fatal(err)
	}
	user := domain.User{
		ID: "usr_concurrent", Email: "caregiver@test", PasswordHash: passwordHash,
		Role: domain.RoleCaregiver, DisplayName: "Concurrent Caregiver", Active: true, CreatedAt: now,
	}
	if err := store.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	manual := clock.NewManual(now)
	service := New(store, manual, time.Hour, audit.New(store, manual.Now))

	reader := newStagedTokenReader()
	originalReader := cryptorand.Reader
	cryptorand.Reader = reader
	t.Cleanup(func() {
		reader.releaseSecond.Do(func() { close(reader.secondWritten) })
		cryptorand.Reader = originalReader
	})

	firstDone := make(chan loginOutcome, 1)
	secondDone := make(chan loginOutcome, 1)
	go func() {
		result, loginErr := service.Login(ctx, "caregiver@test", "valid-password-7")
		firstDone <- loginOutcome{result: result, err: loginErr}
	}()

	select {
	case <-reader.firstEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("first login did not start token generation")
	}
	go func() {
		result, loginErr := service.Login(ctx, "caregiver@test", "valid-password-7")
		secondDone <- loginOutcome{result: result, err: loginErr}
	}()

	var first, second loginOutcome
	select {
	case first = <-firstDone:
	case <-time.After(5 * time.Second):
		t.Fatal("first login did not finish")
	}
	select {
	case second = <-secondDone:
	case <-time.After(5 * time.Second):
		t.Fatal("second login did not finish")
	}
	if first.err != nil || second.err != nil {
		t.Fatalf("concurrent login errors: first=%v second=%v", first.err, second.err)
	}

	wantFirst := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x11}, 32))
	wantSecond := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x22}, 32))
	if first.result.Token != wantFirst || second.result.Token != wantSecond {
		t.Fatalf("tokens did not retain per-login entropy: first=%q second=%q", first.result.Token, second.result.Token)
	}
	if first.result.Token == second.result.Token {
		t.Fatal("concurrent logins returned the same session token")
	}
	if security.DigestToken(first.result.Token) == security.DigestToken(second.result.Token) {
		t.Fatal("independent session tokens produced the same digest")
	}
}
