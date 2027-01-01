package tests

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"determined/src/clients"
	"determined/src/models"
)

// These tests prove the browser-borne defenses from FIXES.md (2026-08-02,
// second finding): a Host allowlist against DNS rebinding, a per-session token
// against cross-site request forgery, and Origin validation on the chat
// WebSocket upgrade.

// sendWithHost issues a request whose Host header names an arbitrary origin —
// the shape a DNS-rebound page produces — over a plain loopback connection.
func sendWithHost(t *testing.T, server *clients.PlanStatusServer, method, path, host, token string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, server.URL()+path, nil)
	if err != nil {
		t.Fatalf("build %s %s: %v", method, path, err)
	}
	req.Host = host
	if token != "" {
		req.Header.Set(clients.StatusSessionTokenHeader, token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	resp.Body.Close()
	return resp
}

func TestHostGuardRejectsForeignHostUnderDefaultBind(t *testing.T) {
	server, _, implement, stop := startAnnotateServer(t)
	defer stop()

	if resp := sendWithHost(t, server, http.MethodGet, "", "attacker.example", ""); resp.StatusCode != http.StatusForbidden {
		t.Errorf("GET / with foreign Host status = %d, want 403", resp.StatusCode)
	}
	post := sendWithHost(t, server, http.MethodPost, "implement", "attacker.example", server.SessionToken())
	if post.StatusCode != http.StatusForbidden {
		t.Errorf("POST /implement with foreign Host status = %d, want 403", post.StatusCode)
	}
	if implement.requests != 0 {
		t.Errorf("implement requests = %d, want 0 after rebound requests", implement.requests)
	}
	wrongPort := fmt.Sprintf("127.0.0.1:%d", server.Port()+1)
	if resp := sendWithHost(t, server, http.MethodGet, "", wrongPort, ""); resp.StatusCode != http.StatusForbidden {
		t.Errorf("GET / with Host %s status = %d, want 403", wrongPort, resp.StatusCode)
	}
	for _, host := range []string{fmt.Sprintf("localhost:%d", server.Port()), fmt.Sprintf("127.0.0.1:%d", server.Port()), "localhost"} {
		if resp := sendWithHost(t, server, http.MethodGet, "", host, ""); resp.StatusCode != http.StatusOK {
			t.Errorf("GET / with local Host %s status = %d, want 200", host, resp.StatusCode)
		}
	}
}

func TestStateChangingPostsRequireSessionToken(t *testing.T) {
	server, annotations, implement, stop := startAnnotateServer(t)
	defer stop()

	paths := []string{"implement", "annotate", "task/skip", "task/stop", "stall/choice", "explain/start", "chat/ask"}
	for _, path := range paths {
		resp, err := http.Post(server.URL()+path, "text/plain", strings.NewReader("{}"))
		if err != nil {
			t.Fatalf("post %s: %v", path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("tokenless POST /%s status = %d, want 403", path, resp.StatusCode)
		}
	}
	if implement.requests != 0 || len(annotations.annotations) != 0 {
		t.Fatalf("sinks saw %d implement requests and %+v annotations, want none from tokenless posts", implement.requests, annotations.annotations)
	}

	req, err := http.NewRequest(http.MethodPost, server.URL()+"implement", nil)
	if err != nil {
		t.Fatalf("build tokened implement: %v", err)
	}
	req.Header.Set(clients.StatusSessionTokenHeader, pageEmbeddedToken(t, server))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("post tokened implement: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("page-token POST /implement status = %d, want 202", resp.StatusCode)
	}
	if implement.requests != 1 {
		t.Fatalf("implement requests = %d, want exactly 1 from the page flow", implement.requests)
	}
}

// pageEmbeddedToken fetches the served page and pulls the credential out of
// its session-token meta tag — the exact flow the browser page uses.
func pageEmbeddedToken(t *testing.T, server *clients.PlanStatusServer) string {
	t.Helper()
	return pageTokenAtURL(t, server.URL())
}

func pageTokenAtURL(t *testing.T, pageURL string) string {
	t.Helper()
	resp, err := http.Get(pageURL)
	if err != nil {
		t.Fatalf("get page: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read page: %v", err)
	}
	match := regexp.MustCompile(`name="session-token" content="([0-9a-f]{64})"`).FindSubmatch(body)
	if match == nil {
		t.Fatal("served page does not embed a session token")
	}
	return string(match[1])
}

// upgradeStatus performs a raw, otherwise-valid WebSocket handshake against
// /chat with the supplied Origin and returns the HTTP status line.
func upgradeStatus(t *testing.T, server *clients.PlanStatusServer, origin string) string {
	t.Helper()
	return upgradeStatusWithToken(t, server, origin, pageEmbeddedToken(t, server))
}

func upgradeStatusWithToken(t *testing.T, server *clients.PlanStatusServer, origin, token string) string {
	t.Helper()
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", server.Port()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	tokenHeader := ""
	if token != "" {
		tokenHeader = fmt.Sprintf("%s: %s\r\n", clients.StatusSessionTokenHeader, token)
	}
	request := "GET /chat HTTP/1.1\r\n" +
		fmt.Sprintf("Host: 127.0.0.1:%d\r\n", server.Port()) +
		"Connection: Upgrade\r\nUpgrade: websocket\r\n" +
		"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: AAAAAAAAAAAAAAAAAAAAAA==\r\n" +
		tokenHeader +
		fmt.Sprintf("Origin: %s\r\n\r\n", origin)
	if _, err := conn.Write([]byte(request)); err != nil {
		t.Fatalf("write upgrade: %v", err)
	}
	status, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatalf("read status line: %v", err)
	}
	return strings.TrimSpace(status)
}

func TestChatUpgradeRejectsForeignOrigin(t *testing.T) {
	server, _, stop := startChatServer(t)
	defer stop()

	foreign := upgradeStatus(t, server, "http://attacker.example")
	if !strings.Contains(foreign, "403") {
		t.Errorf("foreign-Origin upgrade status = %q, want 403", foreign)
	}
	local := upgradeStatus(t, server, fmt.Sprintf("http://localhost:%d", server.Port()))
	if !strings.Contains(local, "101") {
		t.Errorf("local-Origin upgrade status = %q, want 101", local)
	}
}

func TestChatUpgradeRequiresSessionToken(t *testing.T) {
	server, _, stop := startChatServer(t)
	defer stop()
	origin := fmt.Sprintf("http://localhost:%d", server.Port())

	if got := upgradeStatusWithToken(t, server, origin, ""); !strings.Contains(got, "403") {
		t.Errorf("tokenless upgrade status = %q, want 403", got)
	}
	if got := upgradeStatusWithToken(t, server, origin, "not-the-token"); !strings.Contains(got, "403") {
		t.Errorf("wrong-token upgrade status = %q, want 403", got)
	}
	if got := upgradeStatusWithToken(t, server, origin, server.SessionToken()); !strings.Contains(got, "101") {
		t.Errorf("tokened upgrade status = %q, want 101", got)
	}
}

func TestReadEndpointsRequireSessionToken(t *testing.T) {
	source := newFakePlanStatusSource(models.PlanSessionStatus{Goal: "private session output"})
	source.logBatch = models.LogBatch{
		Lines: []models.LogLine{{Sequence: 1, Stream: models.LogStreamExec, Entry: 0, Text: "secret tool output\n"}},
		Next:  1, Latest: 1,
	}
	server := clients.NewPlanStatusServer(source, &fakeAnnotationSink{}, &fakeImplementSink{}, serverClock{}).
		WithLogSource(source)
	if err := server.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer shutdown(t, server)

	for _, path := range []string{"events", "events?token=wrong", "logs", "logs?since=0", "logs?before=5"} {
		resp, err := http.Get(server.URL() + path)
		if err != nil {
			t.Fatalf("get %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("tokenless GET /%s status = %d, want 403", path, resp.StatusCode)
		}
		if strings.Contains(string(body), "private session output") || strings.Contains(string(body), "secret tool output") {
			t.Errorf("tokenless GET /%s leaked session output: %q", path, body)
		}
	}
	if source.beforeCalls != 0 {
		t.Fatalf("tokenless /logs?before reached the source %d times, want 0", source.beforeCalls)
	}

	logs := getWithToken(t, server, "logs?since=0")
	logsBody, _ := io.ReadAll(logs.Body)
	logs.Body.Close()
	if logs.StatusCode != http.StatusOK || !strings.Contains(string(logsBody), "secret tool output") {
		t.Fatalf("tokened /logs status/body = %d/%s, want 200 with the session output", logs.StatusCode, logsBody)
	}

	queryLogs, err := http.Get(server.URL() + "logs?since=0&token=" + server.SessionToken())
	if err != nil {
		t.Fatalf("get query-tokened logs: %v", err)
	}
	queryLogs.Body.Close()
	if queryLogs.StatusCode != http.StatusOK {
		t.Errorf("query-tokened /logs status = %d, want 200", queryLogs.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL()+"events?token="+server.SessionToken(), nil)
	if err != nil {
		t.Fatalf("build query-tokened events: %v", err)
	}
	events, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("open query-tokened events: %v", err)
	}
	events.Body.Close()
	if events.StatusCode != http.StatusOK || events.Header.Get("Content-Type") != "text/event-stream" {
		t.Errorf("query-tokened /events status/type = %d/%q, want 200/text/event-stream", events.StatusCode, events.Header.Get("Content-Type"))
	}
}
