package domain

import (
	"errors"
	"fmt"
)

var (
	ErrInvalid         = errors.New("invalid input")
	ErrUnauthenticated = errors.New("unauthenticated")
	ErrForbidden       = errors.New("forbidden")
	ErrNotFound        = errors.New("not found")
	ErrConflict        = errors.New("conflict")
	ErrExpired         = errors.New("expired")
	ErrUnavailable     = errors.New("unavailable")
	ErrVersion         = errors.New("version conflict")
	ErrTerminal        = errors.New("terminal state")
)

type FieldError struct {
	Field   string
	Message string
}

func (e *FieldError) Error() string {
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

func (e *FieldError) Unwrap() error { return ErrInvalid }

type ConflictError struct {
	Resource string
	Reason   string
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("%s conflict: %s", e.Resource, e.Reason)
}

func (e *ConflictError) Unwrap() error { return ErrConflict }

type PermissionError struct {
	Role   Role
	Action string
}

func (e *PermissionError) Error() string {
	return fmt.Sprintf("role %s cannot %s", e.Role, e.Action)
}

func (e *PermissionError) Unwrap() error { return ErrForbidden }

func Require(value, field string) error {
	if value == "" {
		return &FieldError{Field: field, Message: "is required"}
	}
	return nil
}
