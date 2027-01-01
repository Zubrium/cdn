package shop

import "errors"

var (
	ErrInvalid     = errors.New("invalid shop request")
	ErrConflict    = errors.New("shop revision or ownership conflict")
	ErrNotFound    = errors.New("shop record not found")
	ErrUnavailable = errors.New("shop unavailable")
)
