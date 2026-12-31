package tests

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"determined/src/clients"
)

// startRawUpgradeServer serves the exported UpgradeWebSocket handler so a raw
// handshake can be driven with arbitrary Origin headers. This exercises the
// handshake helper itself rather than the /chat handler's separate guard.
func startRawUpgradeServer(t *testing.T) (string, func()) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, err := clients.UpgradeWebSocket(w, r)
		if err != nil {
			return
		}
		connection.Close() //nolint:errcheck
	}))
	return strings.TrimPrefix(server.URL, "http://"), func() { server.Close() }
}

func rawUpgradeStatus(t *testing.T, address, origin string) string {
	t.Helper()
	connection, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatalf("dial upgrade server: %v", err)
	}
	defer connection.Close()
	handshake := "GET /chat HTTP/1.1\r\n" +
		fmt.Sprintf("Host: %s\r\n", address) +
		"Connection: Upgrade\r\nUpgrade: websocket\r\n" +
		"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n"
	if origin != "" {
		handshake += fmt.Sprintf("Origin: %s\r\n", origin)
	}
	if _, err := connection.Write([]byte(handshake + "\r\n")); err != nil {
		t.Fatalf("write upgrade handshake: %v", err)
	}
	status, err := bufio.NewReader(connection).ReadString('\n')
	if err != nil {
		t.Fatalf("read upgrade status: %v", err)
	}
	return strings.TrimSpace(status)
}

// TestWebSocketUpgradeRejectsForeignOrigin proves UpgradeWebSocket validates
// the Origin header itself. Before the fix, any origin completed the 101
// handshake.
func TestWebSocketUpgradeRejectsForeignOrigin(t *testing.T) {
	address, stop := startRawUpgradeServer(t)
	defer stop()

	for _, origin := range []string{
		"http://attacker.example",
		"https://attacker.example:8443",
		"http://localhost.attacker.example",
		"http://attacker.example/localhost",
		"http://attacker.example@localhost",
		"null",
		"not a url",
	} {
		status := rawUpgradeStatus(t, address, origin)
		if !strings.Contains(status, "400") {
			t.Errorf("Origin %q status = %q, want 400 rejection", origin, status)
		}
	}
}

// TestWebSocketUpgradeAdmitsLocalAndAbsentOrigin keeps the CLI dialer (no
// Origin) and the page served over loopback working after the validation.
func TestWebSocketUpgradeAdmitsLocalAndAbsentOrigin(t *testing.T) {
	address, stop := startRawUpgradeServer(t)
	defer stop()

	for name, origin := range map[string]string{
		"absent":            "",
		"localhost":         "http://localhost:3000",
		"loopback IPv4":     "http://127.0.0.1:3000",
		"loopback IPv6":     "http://[::1]:3000",
		"https on localhost": "https://localhost:3000",
	} {
		status := rawUpgradeStatus(t, address, origin)
		if !strings.Contains(status, "101") {
			t.Errorf("%s Origin %q status = %q, want 101 switching protocols", name, origin, status)
		}
	}
}
