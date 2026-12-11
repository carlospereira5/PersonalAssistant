// Package whatsapp is a transport channel for WhatsApp.
//
// It owns the whatsmeow connection: QR login, persistence, inbound filtering
// and outbound text. It knows nothing about the agent: inbound messages are
// delivered to a Handler and outbound messages are sent through SendText or
// SendToPhone. Wiring the two together is the caller's job (cmd/assistant).
package whatsapp

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	charm "github.com/charmbracelet/log"
	"github.com/mdp/qrterminal/v3"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
	_ "modernc.org/sqlite"
)

// adminJIDKey is the KV key where the last sender is persisted so the
// harness can reach the owner after a restart.
const adminJIDKey = "admin_jid"

// Connection supervision. whatsmeow reconnects on its own, but it dials with
// context.Background() and an unbounded HTTP client: a handshake that connects
// TCP/TLS yet never receives the 101 can block the reconnect loop forever. We
// bound that handshake and watch the link so a dead channel is visible and,
// if it is half-dead, forcibly reset.
const (
	// handshakeTimeout caps a single websocket handshake (dial + TLS + 101).
	// coder/websocket scopes the client Timeout to the handshake only, so it
	// never truncates the live socket.
	handshakeTimeout = 30 * time.Second
	// watchdogInterval is how often the watchdog samples the link.
	watchdogInterval = 30 * time.Second
	// watchdogResetAfter is how long the socket may stay connected but
	// unauthenticated before the watchdog forces a reconnect.
	watchdogResetAfter = 2 * time.Minute
	// maxReconnectDelay caps whatsmeow's linear reconnect backoff
	// (AutoReconnectErrors * 2s). That counter only resets on a successful
	// auth, so after a long outage the next retry could be minutes away; capping
	// it keeps attempts frequent once the network returns.
	maxReconnectDelay = 30 * time.Second
	// maxReconnectErrors is the AutoReconnectErrors value that yields
	// maxReconnectDelay (delay = errors * 2s).
	maxReconnectErrors = int(maxReconnectDelay / (2 * time.Second))
)

// KVStore persists the tiny amount of channel state we keep (the owner JID).
// It matches the shape of a key-value repository; the channel does not care
// where it is backed.
type KVStore interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string) error
}

// Transcriber turns a voice note into text. When nil, audio is rejected.
type Transcriber func(ctx context.Context, audio []byte) (string, error)

// Config holds everything the transport needs to start.
type Config struct {
	// DBPath is the whatsmeow session store (separate from app data).
	DBPath string
	// AllowedNumbers authorizes senders. Empty means "accept everyone",
	// which is only sensible for local testing.
	AllowedNumbers []string
	// GroupJID switches the channel to group mode. Empty means DM mode.
	GroupJID string
	// Store persists the owner JID. Optional: without it, the owner JID
	// stays in memory and is lost on restart.
	Store KVStore
	// Transcribe enables voice notes. Optional: without it audio is rejected.
	Transcribe Transcriber
	// OnReady runs once the connection is live, whether it came from a saved
	// session or a fresh QR login. The harness uses it to defer work that
	// needs a live channel (startup catch-up, the background ticker).
	OnReady func(ctx context.Context)
	Logger  *charm.Logger
}

// Client is a WhatsApp transport bound to one conversation.
type Client struct {
	client     *whatsmeow.Client
	allowed    map[string]bool
	groupJID   types.JID
	store      KVStore
	transcribe Transcriber
	onReady    func(ctx context.Context)
	logger     *charm.Logger

	mu       sync.RWMutex
	handler  Handler
	lastChat string
}

// New builds a Client ready to connect. It does not connect yet: see Run.
func New(ctx context.Context, cfg Config) (*Client, error) {
	if cfg.DBPath == "" {
		return nil, fmt.Errorf("whatsapp: DBPath is required")
	}

	logger := cfg.Logger
	if logger == nil {
		logger = charm.Default()
	}

	dsn := "file:" + cfg.DBPath + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	container, err := sqlstore.New(ctx, "sqlite", dsn, waLog.Stdout("DB", "WARN", true))
	if err != nil {
		return nil, fmt.Errorf("whatsapp: session store: %w", err)
	}

	deviceStore, err := container.GetFirstDevice(ctx)
	if err != nil {
		return nil, fmt.Errorf("whatsapp: device store: %w", err)
	}

	wac := whatsmeow.NewClient(deviceStore, waLog.Stdout("WA", "WARN", true))
	// The same bounded handshake client serves pre-login (QR) and post-login
	// reconnect dials.
	dialClient := newDialClient()
	wac.SetPreLoginHTTPClient(dialClient)
	wac.SetWebsocketHTTPClient(dialClient)

	c := &Client{
		client:     wac,
		allowed:    normalizeNumbers(cfg.AllowedNumbers),
		store:      cfg.Store,
		transcribe: cfg.Transcribe,
		onReady:    cfg.OnReady,
		logger:     logger.WithPrefix("WhatsApp"),
	}

	// Cap the internal reconnect backoff and surface every failed attempt with
	// our logger. Returning true keeps whatsmeow retrying: without a supervisor
	// we must never give up on the link.
	wac.AutoReconnectHook = func(err error) bool {
		wac.AutoReconnectErrors = capReconnectErrors(wac.AutoReconnectErrors)
		c.logger.Warn("Reconnect attempt failed, retrying",
			"attempt", wac.AutoReconnectErrors,
			"delay", time.Duration(wac.AutoReconnectErrors)*2*time.Second,
			"err", err)
		return true
	}

	if cfg.GroupJID != "" {
		parsed, err := types.ParseJID(cfg.GroupJID)
		if err != nil || parsed.Server != types.GroupServer {
			return nil, fmt.Errorf("whatsapp: %q is not a valid group JID (@g.us)", cfg.GroupJID)
		}
		c.groupJID = parsed
		logger.Info("Group mode enabled", "jid", parsed)
	} else {
		logger.Info("DM mode enabled (no group configured)")
	}

	return c, nil
}

// Run connects and blocks until ctx is cancelled. On first run it prints a QR
// code to stdout for pairing.
func (c *Client) Run(ctx context.Context) error {
	c.client.AddEventHandler(c.handleEvent)

	if c.client.Store.ID == nil {
		c.logger.Info("No saved session — starting QR login")
		if err := c.loginWithQR(ctx); err != nil {
			return fmt.Errorf("whatsapp QR login: %w", err)
		}
	} else {
		if err := c.client.Connect(); err != nil {
			return fmt.Errorf("whatsapp connect: %w", err)
		}
		c.logger.Info("Connected with existing session")
	}

	// Defense in depth on top of whatsmeow's own reconnect loop: log link
	// transitions and reset a socket that is up but never authenticates.
	go c.watchdog(ctx)

	if c.onReady != nil {
		go c.onReady(ctx)
	}

	<-ctx.Done()
	c.logger.Info("Disconnecting...")
	c.client.Disconnect()
	return nil
}

// watchdog samples the link and acts on a socket that is connected but not
// authenticated. It never terminates the process: without a supervisor, exiting
// would leave the assistant dead until a manual restart. It stops with ctx.
func (c *Client) watchdog(ctx context.Context) {
	ticker := time.NewTicker(watchdogInterval)
	defer ticker.Stop()

	var downSince time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		connected := c.client.IsConnected()
		if connected && c.client.IsLoggedIn() {
			if !downSince.IsZero() {
				c.logger.Info("Link recovered",
					"down_for", time.Since(downSince).Round(time.Second))
				downSince = time.Time{}
			}
			continue
		}

		if downSince.IsZero() {
			downSince = time.Now()
			c.logger.Warn("Link down, waiting for reconnection")
			continue
		}

		// A socket that reports connected yet never authenticates is not handled
		// by whatsmeow's keepalive (which only fires on failed pings). Force a
		// reset so the internal reconnect loop starts over.
		if down := time.Since(downSince); down >= watchdogResetAfter && connected {
			c.logger.Warn("Link connected but unauthenticated, forcing reset",
				"down_for", down.Round(time.Second))
			c.client.ResetConnection()
			downSince = time.Now()
		}
	}
}

// capReconnectErrors clamps whatsmeow's AutoReconnectErrors so its linear
// backoff (errors * 2s) never exceeds maxReconnectDelay.
func capReconnectErrors(errors int) int {
	if errors > maxReconnectErrors {
		return maxReconnectErrors
	}
	return errors
}

// newDialClient builds the HTTP client used for the websocket handshake:
// bounded dial, TLS handshake and response headers, so a half-open network
// cannot stall whatsmeow's reconnect loop indefinitely.
func newDialClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext
	transport.TLSHandshakeTimeout = 10 * time.Second
	transport.ResponseHeaderTimeout = 20 * time.Second

	return &http.Client{
		Timeout:   handshakeTimeout,
		Transport: transport,
	}
}

// LastChat returns the JID of the most recent conversation. It is the natural
// destination for proactive messages in DM mode.
func (c *Client) LastChat() (string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.lastChat, c.lastChat != ""
}

// AdminJID returns the persisted owner JID, if any.
func (c *Client) AdminJID(ctx context.Context) (string, bool) {
	if c.store == nil {
		return "", false
	}
	jid, err := c.store.Get(ctx, adminJIDKey)
	if err != nil || jid == "" {
		return "", false
	}
	return jid, true
}

// isAllowed reports whether a sender may talk to us. LIDs are resolved to the
// real phone number through the whatsmeow store.
func (c *Client) isAllowed(jid types.JID) bool {
	if len(c.allowed) == 0 {
		return true
	}

	if c.allowed[normalizeUser(jid.User)] {
		return true
	}

	if jid.Server == types.HiddenUserServer {
		pn, err := c.client.Store.GetAltJID(context.Background(), jid)
		if err == nil && !pn.IsEmpty() && c.allowed[normalizeUser(pn.User)] {
			c.logger.Debug("LID resolved to allowed phone number", "lid", jid.User, "pn", pn.User)
			return true
		}
	}

	return false
}

// loginWithQR starts the pairing flow and blocks until the code is scanned,
// expires, or ctx is cancelled.
func (c *Client) loginWithQR(ctx context.Context) error {
	qrChan, _ := c.client.GetQRChannel(ctx)
	if err := c.client.Connect(); err != nil {
		return err
	}

	for evt := range qrChan {
		switch evt.Event {
		case "code":
			fmt.Print("\n  Scan this QR with WhatsApp:\n\n")
			qrterminal.GenerateWithConfig(evt.Code, qrterminal.Config{
				Level: qrterminal.L, Writer: os.Stdout, HalfBlocks: true,
				BlackChar: qrterminal.BLACK_BLACK, WhiteChar: qrterminal.WHITE_WHITE, QuietZone: 1,
			})
		case "success":
			c.logger.Info("QR login succeeded")
			return nil
		case "timeout":
			return fmt.Errorf("QR expired — restart the process to generate a new one")
		}
	}
	return nil
}

// normalizeNumbers strips '+', whitespace and any server suffix, so that
// "+54911..." and "54911...@s.whatsapp.net" match the same entry.
func normalizeNumbers(numbers []string) map[string]bool {
	allowed := make(map[string]bool, len(numbers))
	for _, n := range numbers {
		if clean := normalizeNumber(n); clean != "" {
			allowed[clean] = true
		}
	}
	return allowed
}

func normalizeNumber(number string) string {
	clean := strings.TrimSpace(number)
	clean = strings.TrimPrefix(clean, "+")
	if idx := strings.Index(clean, "@"); idx != -1 {
		clean = clean[:idx]
	}
	return clean
}

// normalizeUser drops multi-device suffixes such as ".1" or ":5".
func normalizeUser(user string) string {
	if idx := strings.IndexAny(user, ".:"); idx != -1 {
		return user[:idx]
	}
	return user
}
