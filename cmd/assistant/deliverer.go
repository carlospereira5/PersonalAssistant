package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// channel is the outbound side of the WhatsApp transport. The concrete
// client also owns the inbound handler, which is why the wiring is indirect.
type channel interface {
	LastChat() (string, bool)
	AdminJID(ctx context.Context) (string, bool)
	SendText(ctx context.Context, chatJID, text string) error
}

// deliverer is the harness Outbound. The channel needs the harness as its
// inbound handler, and the harness needs the channel to speak, so the client
// is attached after both exist.
type deliverer struct {
	mu sync.RWMutex
	ch channel
}

// attach binds the channel. It is called once, before the connection opens.
func (d *deliverer) attach(ch channel) {
	d.mu.Lock()
	d.ch = ch
	d.mu.Unlock()
}

// Send delivers one message to the user. The last inbound chat wins; after a
// restart, the persisted owner JID is the fallback.
func (d *deliverer) Send(ctx context.Context, text string) error {
	d.mu.RLock()
	ch := d.ch
	d.mu.RUnlock()

	if ch == nil {
		return errors.New("deliverer: channel not attached")
	}
	if chat, ok := ch.LastChat(); ok {
		return ch.SendText(ctx, chat, text)
	}
	if jid, ok := ch.AdminJID(ctx); ok {
		return ch.SendText(ctx, jid, text)
	}
	return fmt.Errorf("deliverer: no destination yet: the user never wrote")
}
