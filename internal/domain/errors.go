package domain

import "errors"

// ErrNotFound is returned when a requested entity does not exist.
// Callers test it with errors.Is instead of matching error strings.
var ErrNotFound = errors.New("not found")
