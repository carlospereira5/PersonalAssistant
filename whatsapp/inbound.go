package whatsapp

import (
	"context"
	"strings"
	"time"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// Inbound is one message received from the user, already normalized:
// voice notes are transcribed, so Text carries the content either way.
type Inbound struct {
	ChatJID     string
	SenderJID   string
	SenderPhone string
	Text        string
	WasAudio    bool
	At          time.Time
}

// Handler processes an inbound message and returns the text to answer with.
// An empty reply sends nothing. The channel replies to the originating chat.
type Handler func(ctx context.Context, in Inbound) (string, error)

// OnMessage installs the inbound handler. It must be called before Run.
func (c *Client) OnMessage(h Handler) {
	c.mu.Lock()
	c.handler = h
	c.mu.Unlock()
}

// handleEvent is the callback registered with whatsmeow. It filters events
// and dispatches accepted messages in the background.
func (c *Client) handleEvent(evt interface{}) {
	msg, ok := evt.(*events.Message)
	if !ok {
		return
	}

	c.logger.Debug("Inbound message", "sender", msg.Info.Sender, "chat", msg.Info.Chat)

	// Drop the offline backlog replayed on reconnect.
	if time.Since(msg.Info.Timestamp) > 30*time.Second {
		return
	}

	if msg.Info.IsFromMe {
		return
	}

	if c.groupJID.IsEmpty() {
		if msg.Info.IsGroup {
			return
		}
	} else if msg.Info.IsGroup && msg.Info.Chat != c.groupJID {
		return
	}

	if !c.isAllowed(msg.Info.Sender) {
		c.logger.Warn("Unauthorized sender", "sender", msg.Info.Sender)
		return
	}

	// Strip the device component: WhatsApp rejects recipients like "123:8@lid".
	senderJID := types.NewJID(msg.Info.Sender.User, msg.Info.Sender.Server).String()
	c.mu.Lock()
	c.lastChat = msg.Info.Chat.String()
	c.mu.Unlock()

	if c.store != nil {
		if err := c.store.Set(context.Background(), adminJIDKey, senderJID); err != nil {
			c.logger.Warn("Could not persist owner JID", "jid", senderJID, "err", err)
		}
	}

	go c.dispatch(msg, senderJID)
}

// dispatch converts the event into Inbound and feeds the handler.
func (c *Client) dispatch(msg *events.Message, senderJID string) {
	ctx := context.Background()

	defer func() {
		if r := recover(); r != nil {
			c.logger.Error("Panic in inbound handler", "sender", msg.Info.Sender, "panic", r)
			c.reply(ctx, msg.Info.Chat, "Something went wrong. Try again.")
		}
	}()

	_ = c.client.SendChatPresence(ctx, msg.Info.Chat, types.ChatPresenceComposing, types.ChatPresenceMediaText)
	defer func() {
		_ = c.client.SendChatPresence(ctx, msg.Info.Chat, types.ChatPresencePaused, types.ChatPresenceMediaText)
	}()

	in := Inbound{
		ChatJID:     msg.Info.Chat.String(),
		SenderJID:   senderJID,
		SenderPhone: msg.Info.Sender.User,
		At:          msg.Info.Timestamp,
	}

	if audio := msg.Message.GetAudioMessage(); audio != nil {
		in.WasAudio = true
		if c.transcribe == nil {
			c.reply(ctx, msg.Info.Chat, "Voice notes are not enabled.")
			return
		}
		data, err := c.client.Download(ctx, audio)
		if err != nil {
			c.logger.Error("Audio download failed", "err", err)
			c.reply(ctx, msg.Info.Chat, "I could not download your voice note.")
			return
		}
		text, err := c.transcribe(ctx, data)
		if err != nil {
			c.logger.Error("Audio transcription failed", "err", err)
			c.reply(ctx, msg.Info.Chat, "I could not transcribe your voice note.")
			return
		}
		in.Text = text
	} else {
		in.Text = getMessageText(msg)
	}

	if strings.TrimSpace(in.Text) == "" {
		return
	}

	c.mu.RLock()
	handler := c.handler
	c.mu.RUnlock()
	if handler == nil {
		c.logger.Warn("Inbound message dropped: no handler installed")
		return
	}

	answer, err := handler(ctx, in)
	if err != nil {
		c.logger.Error("Handler failed", "sender", senderJID, "err", err)
		c.reply(ctx, msg.Info.Chat, "Error processing your message. Try again.")
		return
	}
	if answer != "" {
		c.reply(ctx, msg.Info.Chat, answer)
	}
}

// reply sends a message and logs the failure instead of returning it: the
// inbound path has no caller to report to.
func (c *Client) reply(ctx context.Context, chat types.JID, text string) {
	if err := c.send(ctx, chat, text); err != nil {
		c.logger.Error("Reply failed", "chat", chat, "err", err)
	}
}

func getMessageText(msg *events.Message) string {
	if c := msg.Message.GetConversation(); c != "" {
		return c
	}
	if ext := msg.Message.GetExtendedTextMessage(); ext != nil {
		return ext.GetText()
	}
	return ""
}
