package whatsapp

import (
	"net/http"
	"testing"
)

// TestNewDialClientBoundsHandshake pins the fix for the reconnect hang: the
// websocket handshake must carry a deadline, so a TCP/TLS connection that never
// receives the 101 cannot stall whatsmeow's reconnect loop forever.
func TestNewDialClientBoundsHandshake(t *testing.T) {
	client := newDialClient()

	if client.Timeout != handshakeTimeout {
		t.Fatalf("client timeout = %v, want %v", client.Timeout, handshakeTimeout)
	}

	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport type = %T, want *http.Transport", client.Transport)
	}
	if transport.DialContext == nil {
		t.Fatal("DialContext is nil: the dial would be unbounded")
	}
	if transport.TLSHandshakeTimeout <= 0 {
		t.Fatalf("TLSHandshakeTimeout = %v, want > 0", transport.TLSHandshakeTimeout)
	}
	if transport.ResponseHeaderTimeout <= 0 {
		t.Fatalf("ResponseHeaderTimeout = %v, want > 0", transport.ResponseHeaderTimeout)
	}
}
