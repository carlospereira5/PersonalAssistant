package whatsapp

import (
	"context"
	"fmt"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// SendText sends a plain text message to an explicit chat JID.
func (c *Client) SendText(ctx context.Context, chatJID, text string) error {
	jid, err := types.ParseJID(chatJID)
	if err != nil {
		return fmt.Errorf("whatsapp: invalid JID %q: %w", chatJID, err)
	}
	return c.send(ctx, jid, text)
}

// SendToPhone sends a plain text message to a phone number, with or without
// the leading '+'. Useful when the destination comes from configuration.
func (c *Client) SendToPhone(ctx context.Context, phone, text string) error {
	return c.send(ctx, types.NewJID(normalizeNumber(phone), types.DefaultUserServer), text)
}

func (c *Client) send(ctx context.Context, chat types.JID, text string) error {
	resp, err := c.client.SendMessage(ctx, chat, &waE2E.Message{
		Conversation: proto.String(text),
	})
	if err != nil {
		return fmt.Errorf("whatsapp: send to %s: %w", chat, err)
	}
	c.logger.Info("Text sent", "chat", chat, "chars", len(text), "message_id", resp.ID)
	return nil
}
