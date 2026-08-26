package security

import (
	"errors"
	"unicode"

	"golang.org/x/crypto/bcrypt"
)

func ValidatePassword(password string) error {
	if len(password) < 12 || len(password) > 128 {
		return errors.New("password must contain between 12 and 128 bytes")
	}
	var letter, digit bool
	for _, value := range password {
		letter = letter || unicode.IsLetter(value)
		digit = digit || unicode.IsDigit(value)
	}
	if !letter || !digit {
		return errors.New("password must contain a letter and a digit")
	}
	return nil
}

func HashPassword(password string) (string, error) {
	if err := ValidatePassword(password); err != nil {
		return "", err
	}
	value, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(value), err
}

func VerifyPassword(hash, password string) error {
	if hash == "" || password == "" {
		return errors.New("credentials are required")
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
}
