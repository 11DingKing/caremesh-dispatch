package ids

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
)

func New(prefix string) (string, error) {
	prefix = strings.Trim(strings.ToLower(prefix), "-_")
	if prefix == "" {
		return "", fmt.Errorf("id prefix is required")
	}
	buffer := make([]byte, 12)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate %s id: %w", prefix, err)
	}
	return prefix + "_" + hex.EncodeToString(buffer), nil
}

func MustNew(prefix string) string {
	value, err := New(prefix)
	if err != nil {
		panic(err)
	}
	return value
}
