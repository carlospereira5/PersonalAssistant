package main

import (
	"context"
	"errors"
	"testing"
)

type fakeChannel struct {
	lastChat string
	admin    string
	sentTo   string
	sentText string
	err      error
}

func (f *fakeChannel) LastChat() (string, bool) { return f.lastChat, f.lastChat != "" }

func (f *fakeChannel) AdminJID(context.Context) (string, bool) { return f.admin, f.admin != "" }

func (f *fakeChannel) SendText(_ context.Context, chatJID, text string) error {
	if f.err != nil {
		return f.err
	}
	f.sentTo = chatJID
	f.sentText = text
	return nil
}

func TestDelivererPrefersTheLastChat(t *testing.T) {
	ch := &fakeChannel{lastChat: "chat@s.whatsapp.net", admin: "admin@s.whatsapp.net"}
	var d deliverer
	d.attach(ch)

	if err := d.Send(context.Background(), "hola"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if ch.sentTo != "chat@s.whatsapp.net" || ch.sentText != "hola" {
		t.Fatalf("sent to %q: %q", ch.sentTo, ch.sentText)
	}
}

func TestDelivererFallsBackToTheAdminJID(t *testing.T) {
	ch := &fakeChannel{admin: "admin@s.whatsapp.net"}
	var d deliverer
	d.attach(ch)

	if err := d.Send(context.Background(), "reporte"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if ch.sentTo != "admin@s.whatsapp.net" {
		t.Fatalf("sent to %q", ch.sentTo)
	}
}

func TestDelivererFailsWithoutDestination(t *testing.T) {
	var d deliverer
	d.attach(&fakeChannel{})

	if err := d.Send(context.Background(), "x"); err == nil {
		t.Fatal("expected error")
	}
}

func TestDelivererFailsBeforeAttach(t *testing.T) {
	var d deliverer
	if err := d.Send(context.Background(), "x"); err == nil {
		t.Fatal("expected error")
	}
}

func TestDelivererPropagatesChannelErrors(t *testing.T) {
	ch := &fakeChannel{lastChat: "chat@s.whatsapp.net", err: errors.New("offline")}
	var d deliverer
	d.attach(ch)

	if err := d.Send(context.Background(), "x"); err == nil {
		t.Fatal("expected error")
	}
}

func TestAttachIsRaceFreeWhenReadConcurrently(t *testing.T) {
	ch := &fakeChannel{lastChat: "chat@s.whatsapp.net"}
	var d deliverer
	d.attach(ch)

	done := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			_ = d.Send(context.Background(), "x")
		}
		close(done)
	}()
	d.attach(ch)
	<-done
}
