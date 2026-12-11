package whatsapp

import (
	"net/http"
	"testing"
	"time"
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

// TestCapReconnectErrors pins the backoff cap: whatsmeow computes the retry
// delay as AutoReconnectErrors * 2s, so clamping that counter bounds the wait.
func TestCapReconnectErrors(t *testing.T) {
	if time.Duration(maxReconnectErrors)*2*time.Second != maxReconnectDelay {
		t.Fatalf("maxReconnectErrors*2s = %v, want %v", time.Duration(maxReconnectErrors)*2*time.Second, maxReconnectDelay)
	}

	cases := []struct {
		in   int
		want int
	}{
		{in: 0, want: 0},
		{in: 3, want: 3},
		{in: maxReconnectErrors, want: maxReconnectErrors},
		{in: maxReconnectErrors + 1, want: maxReconnectErrors},
		{in: 10_000, want: maxReconnectErrors},
	}
	for _, tc := range cases {
		if got := capReconnectErrors(tc.in); got != tc.want {
			t.Errorf("capReconnectErrors(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}
