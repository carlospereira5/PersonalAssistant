// Package jsonout extracts a JSON object from model output. Models wrap JSON
// in prose or code fences often enough that a strict decoder is unusable.
package jsonout

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Decode reads the first {...} block in text and unmarshals it into T.
// Everything outside the braces is ignored, including ``` fences.
func Decode[T any](text string) (T, error) {
	var zero T

	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return zero, fmt.Errorf("jsonout: no JSON object in output")
	}

	var out T
	if err := json.Unmarshal([]byte(text[start:end+1]), &out); err != nil {
		return zero, fmt.Errorf("jsonout: decode: %w", err)
	}
	return out, nil
}

// ErrEmpty is returned by DecodeObject when there is no object at all, which
// lets callers distinguish "no JSON" from "malformed JSON".
var ErrEmpty = errors.New("jsonout: empty output")

// DecodeObject behaves like Decode but reports ErrEmpty for blank output.
func DecodeObject[T any](text string) (T, error) {
	var zero T
	if strings.TrimSpace(text) == "" {
		return zero, ErrEmpty
	}
	return Decode[T](text)
}
