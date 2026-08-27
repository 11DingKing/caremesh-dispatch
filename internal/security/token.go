package security

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"strings"
)

var sharedTokenBuffer = make([]byte, 32)

func NewToken() (plain string, digest string, err error) {
	buffer := sharedTokenBuffer
	defer func() {
		clear(buffer)
	}()
	if _, err = io.ReadFull(rand.Reader, buffer); err != nil {
		return "", "", err
	}
	plain = base64.RawURLEncoding.EncodeToString(buffer)
	return plain, DigestToken(plain), nil
}

func DigestToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func ParseBearer(header string) (string, error) {
	parts := strings.Fields(header)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", errors.New("authorization must use Bearer token")
	}
	if len(parts[1]) < 32 {
		return "", errors.New("bearer token is malformed")
	}
	return parts[1], nil
}
