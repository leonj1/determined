package tests

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"

	"determined/src/clients"
)

func TestWebSocketAcceptKeyMatchesRFCExample(t *testing.T) {
	got := clients.WebSocketAcceptKey("dGhlIHNhbXBsZSBub25jZQ==")
	if got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("accept key = %q, want RFC 6455 example", got)
	}
}

func rawWebSocket(t *testing.T, serverURL string) (net.Conn, *bufio.Reader) {
	t.Helper()
	target, err := url.Parse(serverURL)
	if err != nil {
		t.Fatalf("parse server URL: %v", err)
	}
	connection, err := net.DialTimeout("tcp", target.Host, 2*time.Second)
	if err != nil {
		t.Fatalf("dial raw websocket: %v", err)
	}
	request := fmt.Sprintf("GET /chat HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n", target.Host)
	if _, err := io.WriteString(connection, request); err != nil {
		t.Fatalf("write raw handshake: %v", err)
	}
	reader := bufio.NewReader(connection)
	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatalf("read raw handshake: %v", err)
	}
	if response.StatusCode != http.StatusSwitchingProtocols || response.Header.Get("Sec-WebSocket-Accept") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("handshake = %s headers=%v", response.Status, response.Header)
	}
	connection.SetDeadline(time.Now().Add(2 * time.Second)) //nolint:errcheck
	return connection, reader
}

func writeMaskedFrame(t *testing.T, connection net.Conn, first byte, payload []byte) {
	t.Helper()
	mask := []byte{0x37, 0xfa, 0x21, 0x3d}
	frame := []byte{first, 0x80 | byte(len(payload))}
	frame = append(frame, mask...)
	for i, value := range payload {
		frame = append(frame, value^mask[i%4])
	}
	if _, err := connection.Write(frame); err != nil {
		t.Fatalf("write masked frame: %v", err)
	}
}

func readRawFrame(t *testing.T, reader *bufio.Reader) (byte, []byte) {
	t.Helper()
	header := make([]byte, 2)
	if _, err := io.ReadFull(reader, header); err != nil {
		t.Fatalf("read raw frame header: %v", err)
	}
	length := int(header[1] & 0x7f)
	payload := make([]byte, length)
	if _, err := io.ReadFull(reader, payload); err != nil {
		t.Fatalf("read raw frame payload: %v", err)
	}
	return header[0] & 0x0f, payload
}

func TestWebSocketAnswersPingWithPong(t *testing.T) {
	chatServer, _, stop := startChatServer(t)
	defer stop()
	connection, reader := rawWebSocket(t, chatServer.URL())
	defer connection.Close()

	writeMaskedFrame(t, connection, 0x89, []byte("alive"))
	opcode, payload := readRawFrame(t, reader)
	if opcode != 0x0a || string(payload) != "alive" {
		t.Fatalf("frame opcode=%d payload=%q, want matching pong", opcode, payload)
	}
}

func TestWebSocketRejectsUnsupportedFrames(t *testing.T) {
	for name, first := range map[string]byte{"binary": 0x82, "fragmented": 0x01} {
		t.Run(name, func(t *testing.T) {
			chatServer, _, stop := startChatServer(t)
			defer stop()
			connection, reader := rawWebSocket(t, chatServer.URL())
			defer connection.Close()
			writeMaskedFrame(t, connection, first, nil)
			opcode, payload := readRawFrame(t, reader)
			if opcode != 0x08 || len(payload) < 2 || binary.BigEndian.Uint16(payload[:2]) != 1003 {
				t.Fatalf("close frame opcode=%d payload=%v, want code 1003", opcode, payload)
			}
		})
	}
}

func TestWebSocketRejectsOversizedFrameBeforeReadingPayload(t *testing.T) {
	chatServer, _, stop := startChatServer(t)
	defer stop()
	connection, reader := rawWebSocket(t, chatServer.URL())
	defer connection.Close()
	header := []byte{0x81, 0xff, 0, 0, 0, 0, 0, 0x10, 0, 0x01}
	if _, err := connection.Write(header); err != nil {
		t.Fatalf("write oversized header: %v", err)
	}
	opcode, payload := readRawFrame(t, reader)
	if opcode != 0x08 || len(payload) < 2 || binary.BigEndian.Uint16(payload[:2]) != 1009 {
		t.Fatalf("close frame opcode=%d payload=%v, want code 1009", opcode, payload)
	}
}

func TestWebSocketCloseInterruptsStalledWrite(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for stalled peer: %v", err)
	}
	defer listener.Close()

	type dialResult struct {
		connection *clients.WebSocketConn
		err        error
	}
	dialed := make(chan dialResult, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		connection, err := clients.DialWebSocket(ctx, "ws://"+listener.Addr().String())
		dialed <- dialResult{connection: connection, err: err}
	}()

	peer, err := listener.Accept()
	if err != nil {
		t.Fatalf("accept stalled peer: %v", err)
	}
	defer peer.Close()
	if tcpPeer, ok := peer.(*net.TCPConn); ok {
		if err := tcpPeer.SetReadBuffer(1024); err != nil {
			t.Fatalf("shrink peer receive buffer: %v", err)
		}
	}
	peerReader := bufio.NewReader(peer)
	request, err := http.ReadRequest(peerReader)
	if err != nil {
		t.Fatalf("read client handshake: %v", err)
	}
	response := fmt.Sprintf("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", clients.WebSocketAcceptKey(request.Header.Get("Sec-WebSocket-Key")))
	if _, err := io.WriteString(peer, response); err != nil {
		t.Fatalf("write server handshake: %v", err)
	}
	result := <-dialed
	if result.err != nil {
		t.Fatalf("dial websocket: %v", result.err)
	}
	connection := result.connection
	defer func() {
		peer.Close()
		connection.Close() //nolint:errcheck
	}()

	writes := make(chan error, 1)
	go func() {
		payload := bytes.Repeat([]byte("x"), 1<<20)
		for i := 0; i < 32; i++ {
			if err := connection.WriteText(payload); err != nil {
				writes <- err
				return
			}
		}
		writes <- nil
	}()
	select {
	case err := <-writes:
		t.Fatalf("large writes completed before close: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	closed := make(chan error, 1)
	go func() { closed <- connection.Close() }()
	closeReturned := false
	select {
	case <-closed:
		closeReturned = true
	case <-time.After(250 * time.Millisecond):
	}

	var writeErr error
	writeReturned := false
	if closeReturned {
		select {
		case writeErr = <-writes:
			writeReturned = true
		case <-time.After(250 * time.Millisecond):
		}
	}
	peer.Close()
	if !closeReturned {
		<-closed
	}
	if !writeReturned {
		writeErr = <-writes
	}

	if !closeReturned {
		t.Fatal("Close blocked behind a stalled WriteText instead of closing the socket")
	}
	if !writeReturned {
		t.Fatal("Close did not interrupt the stalled WriteText")
	}
	if writeErr == nil {
		t.Fatal("stalled WriteText completed without an error after Close")
	}
}
