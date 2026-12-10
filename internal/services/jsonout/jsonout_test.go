package jsonout

import (
	"errors"
	"testing"
)

type sample struct {
	Topic   string   `json:"topic"`
	Message string   `json:"message"`
	Items   []string `json:"items"`
}

func TestDecodePlainObject(t *testing.T) {
	got, err := Decode[sample](`{"topic":"trote","message":"¿fuiste?","items":["a","b"]}`)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got.Topic != "trote" || got.Message != "¿fuiste?" || len(got.Items) != 2 {
		t.Fatalf("got = %+v", got)
	}
}

func TestDecodeStripsCodeFenceAndProse(t *testing.T) {
	text := "Claro, acá va:\n```json\n{\"topic\":\"agua\",\"message\":\"tomá agua\"}\n```\nListo."
	got, err := Decode[sample](text)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got.Topic != "agua" {
		t.Fatalf("got = %+v", got)
	}
}

func TestDecodeMissingObjectFails(t *testing.T) {
	if _, err := Decode[sample]("no hay nada acá"); err == nil {
		t.Fatal("expected error")
	}
}

func TestDecodeMalformedObjectFails(t *testing.T) {
	if _, err := Decode[sample](`{"topic":`); err == nil {
		t.Fatal("expected error")
	}
}

func TestDecodeObjectReportsEmpty(t *testing.T) {
	if _, err := DecodeObject[sample]("   "); !errors.Is(err, ErrEmpty) {
		t.Fatalf("err = %v", err)
	}
}
