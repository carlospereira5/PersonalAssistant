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
	// ID is the WhatsApp message id. It is the correlation id along the whole
	// path: channel, handler, harness and tools all log it.
	ID          string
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

// handleEvent is the callback registered with whatsmeow. It logs connection
// lifecycle transitions and dispatches accepted messages in the background.
func (c *Client) handleEvent(evt interface{}) {
	// Connection lifecycle: make the link state visible. Before this, a dead
	// channel was silent because the whatsmeow logger runs at WARN.
	switch e := evt.(type) {
	case *events.Connected:
		c.logger.Info("Connected")
		return
	case *events.Disconnected:
		c.logger.Warn("Disconnected by server, reconnecting")
		return
	case *events.KeepAliveTimeout:
		c.logger.Warn("Keepalive timed out", "errors", e.ErrorCount)
		return
	case *events.KeepAliveRestored:
		c.logger.Info("Keepalive restored")
		return
	case *events.StreamReplaced:
		c.logger.Warn("Session replaced by another client with the same keys")
		return
	case *events.LoggedOut:
		c.logger.Error("Logged out remotely; re-pairing is required", "on_connect", e.OnConnect, "reason", e.Reason)
		return
	case *events.ConnectFailure:
		c.logger.Warn("Connect failure", "reason", e.Reason, "message", e.Message)
		return
	}

	msg, ok := evt.(*events.Message)
	if !ok {
		return
	}

	id := string(msg.Info.ID)

	// Drop the offline backlog replayed on reconnect.
	if age := time.Since(msg.Info.Timestamp); age > 30*time.Second {
		c.logger.Debug("Dropped offline backlog", "id", id, "age", age.Round(time.Second))
		return
	}

	if msg.Info.IsFromMe {
		c.logger.Debug("Ignored own message", "id", id)
		return
	}

	if c.groupJID.IsEmpty() {
		if msg.Info.IsGroup {
			c.logger.Debug("Ignored group message", "id", id)
			return
		}
	} else if msg.Info.IsGroup && msg.Info.Chat != c.groupJID {
		c.logger.Debug("Ignored other group", "id", id, "chat", msg.Info.Chat)
		return
	}

	if !c.isAllowed(msg.Info.Sender) {
		c.logger.Warn("Unauthorized sender", "id", id, "sender", msg.Info.Sender)
		return
	}

	// Strip the device component: WhatsApp rejects recipients like "123:8@lid".
	senderJID := types.NewJID(msg.Info.Sender.User, msg.Info.Sender.Server).String()
	c.mu.Lock()
	c.lastChat = msg.Info.Chat.String()
	c.mu.Unlock()

	c.logger.Info("Message received",
		"id", id,
		"sender", msg.Info.Sender,
		"chat", msg.Info.Chat)

	if c.store != nil {
		if err := c.store.Set(context.Background(), adminJIDKey, senderJID); err != nil {
			c.logger.Warn("Could not persist owner JID", "jid", senderJID, "err", err)
		}
	}

	go c.dispatch(msg, id, senderJID)
}

// dispatch converts the event into Inbound and feeds the handler.
func (c *Client) dispatch(msg *events.Message, id, senderJID string) {
	ctx := context.Background()

	defer func() {
		if r := recover(); r != nil {
			c.logger.Error("Panic in inbound handler", "id", id, "sender", msg.Info.Sender, "panic", r)
			c.reply(ctx, msg.Info.Chat, "Something went wrong. Try again.")
		}
	}()

	_ = c.client.SendChatPresence(ctx, msg.Info.Chat, types.ChatPresenceComposing, types.ChatPresenceMediaText)
	defer func() {
		_ = c.client.SendChatPresence(ctx, msg.Info.Chat, types.ChatPresencePaused, types.ChatPresenceMediaText)
	}()

	in := Inbound{
		ID:          id,
		ChatJID:     msg.Info.Chat.String(),
		SenderJID:   senderJID,
		SenderPhone: msg.Info.Sender.User,
		At:          msg.Info.Timestamp,
	}

	if audio := msg.Message.GetAudioMessage(); audio != nil {
		in.WasAudio = true
		if c.transcribe == nil {
			c.logger.Warn("Voice note rejected: transcription disabled", "id", id)
			c.reply(ctx, msg.Info.Chat, "Voice notes are not enabled.")
			return
		}
		data, err := c.client.Download(ctx, audio)
		if err != nil {
			c.logger.Error("Audio download failed", "id", id, "err", err)
			c.reply(ctx, msg.Info.Chat, "I could not download your voice note.")
			return
		}
		c.logger.Debug("Voice note downloaded", "id", id, "bytes", len(data))
		text, err := c.transcribe(ctx, data)
		if err != nil {
			c.logger.Error("Audio transcription failed", "id", id, "err", err)
			c.reply(ctx, msg.Info.Chat, "I could not transcribe your voice note.")
			return
		}
		in.Text = text
		c.logger.Info("Voice note transcribed", "id", id, "chars", len(text))
	} else {
		in.Text = getMessageText(msg)
	}

	if strings.TrimSpace(in.Text) == "" {
		c.logger.Debug("Ignored empty message", "id", id)
		return
	}

	c.mu.RLock()
	handler := c.handler
	c.mu.RUnlock()
	if handler == nil {
		c.logger.Warn("Inbound message dropped: no handler installed", "id", id)
		return
	}

	c.logger.Debug("Passing message to handler", "id", id, "audio", in.WasAudio)
	answer, err := handler(ctx, in)
	if err != nil {
		c.logger.Error("Handler failed", "id", id, "sender", senderJID, "err", err)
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
