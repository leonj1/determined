package tests

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"determined/src/clients"
	"determined/src/models"
)

// limitStatusSource gives every subscriber its own buffered snapshot so many
// SSE streams can be opened at once without competing for one channel.
type limitStatusSource struct {
	snapshot models.PlanSessionStatus
}

func (s *limitStatusSource) Snapshot() models.PlanSessionStatus { return s.snapshot }

func (s *limitStatusSource) Subscribe() (<-chan models.PlanSessionStatus, func()) {
	updates := make(chan models.PlanSessionStatus, 1)
	updates <- s.snapshot
	return updates, func() {}
}

type limitTaskControlSink struct {
	skipCalls int
	stopCalls int
}

func (s *limitTaskControlSink) RequestSkipActiveTask() bool {
	s.skipCalls++
	return true
}

func (s *limitTaskControlSink) RequestStopRun() bool {
	s.stopCalls++
	return true
}

type limitStallChoiceSink struct {
	calls int
}

func (s *limitStallChoiceSink) SubmitStallChoice(models.StallDecision, string) bool {
	s.calls++
	return true
}

type limitPromptSink struct {
	calls int
}

func (s *limitPromptSink) SubmitPromptResponse(models.PromptResponse) models.PromptSubmissionResult {
	s.calls++
	return models.PromptSubmissionAccepted
}

type limitExplainSink struct {
	calls int
}

func (s *limitExplainSink) RequestExplain() { s.calls++ }

type limitChatResponder struct {
	calls int
}

func (c *limitChatResponder) Answer(models.ChatRequest) models.ChatResponse {
	c.calls++
	return models.ChatResponse{Type: models.ChatResponseReply}
}

func (c *limitChatResponder) Events(models.PlanSessionStatus, models.PlanSessionStatus) []models.ChatResponse {
	return nil
}

type limitServerSinks struct {
	annotations *fakeAnnotationSink
	implement   *fakeImplementSink
	task        *limitTaskControlSink
	stall       *limitStallChoiceSink
	prompt      *limitPromptSink
	explain     *limitExplainSink
	chat        *limitChatResponder
}

func startLimitServer(t *testing.T) (*clients.PlanStatusServer, *limitServerSinks, func()) {
	t.Helper()
	sinks := &limitServerSinks{
		annotations: &fakeAnnotationSink{},
		implement:   &fakeImplementSink{},
		task:        &limitTaskControlSink{},
		stall:       &limitStallChoiceSink{},
		prompt:      &limitPromptSink{},
		explain:     &limitExplainSink{},
		chat:        &limitChatResponder{},
	}
	server := clients.NewPlanStatusServer(&limitStatusSource{}, sinks.annotations, sinks.implement, serverClock{}).
		WithTaskControl(sinks.task).
		WithStallChoice(sinks.stall).
		WithPromptResponses(sinks.prompt).
		WithExplainSink(sinks.explain).
		WithChatResponder(sinks.chat)
	if err := server.Start(); err != nil {
		t.Fatalf("start limited server: %v", err)
	}
	return server, sinks, func() { shutdown(t, server) }
}

func postLimitedBodyWithToken(t *testing.T, server *clients.PlanStatusServer, path string, body io.Reader) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, server.URL()+path, body)
	if err != nil {
		t.Fatalf("build post %s: %v", path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(clients.StatusSessionTokenHeader, server.SessionToken())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("post %s: %v", path, err)
	}
	resp.Body.Close()
	return resp
}

func TestPlanStatusServerRejectsOversizedPostBodies(t *testing.T) {
	server, sinks, stop := startLimitServer(t)
	defer stop()

	const bodyLimit = 64 << 10
	cases := []struct {
		path string
		size int
	}{
		{path: "annotate", size: bodyLimit + 1},
		{path: "implement", size: bodyLimit + 1},
		{path: "task/skip", size: bodyLimit + 1},
		{path: "task/stop", size: bodyLimit + 1},
		{path: "stall/choice", size: bodyLimit + 1},
		{path: "prompt/respond", size: bodyLimit + 1},
		{path: "explain/start", size: bodyLimit + 1},
		{path: "chat/ask", size: (1 << 20) + 1},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			body := strings.Repeat("x", tc.size)
			resp := postLimitedBodyWithToken(t, server, tc.path, strings.NewReader(body))
			if resp.StatusCode != http.StatusRequestEntityTooLarge {
				t.Fatalf("POST /%s with %d-byte body status = %d, want 413", tc.path, tc.size, resp.StatusCode)
			}
		})
	}

	if len(sinks.annotations.annotations) != 0 || sinks.implement.requests != 0 ||
		sinks.task.skipCalls != 0 || sinks.task.stopCalls != 0 || sinks.stall.calls != 0 ||
		sinks.prompt.calls != 0 || sinks.explain.calls != 0 || sinks.chat.calls != 0 {
		t.Fatalf("oversized bodies reached a handler sink: %+v", sinks)
	}
}

// chunkedReader hides the concrete reader type so net/http sends a chunked
// request body with no Content-Length for the server to rely on.
type chunkedReader struct{ io.Reader }

func TestPlanStatusServerRejectsOversizedChunkedImplementBody(t *testing.T) {
	server, sinks, stop := startLimitServer(t)
	defer stop()

	body := chunkedReader{Reader: strings.NewReader(strings.Repeat("x", (64<<10)+1))}
	req, err := http.NewRequest(http.MethodPost, server.URL()+"implement", body)
	if err != nil {
		t.Fatalf("build chunked implement: %v", err)
	}
	req.ContentLength = -1
	req.Header.Set(clients.StatusSessionTokenHeader, server.SessionToken())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("post chunked implement: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("chunked oversized POST /implement status = %d, want 413", resp.StatusCode)
	}
	if sinks.implement.requests != 0 {
		t.Fatalf("chunked oversized body triggered %d implement requests, want 0", sinks.implement.requests)
	}
}

func newStreamLimitClient() *http.Client {
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
		ResponseHeaderTimeout: 2 * time.Second,
		DisableKeepAlives:     true,
	}
	return &http.Client{Transport: transport}
}

func TestPlanStatusServerRejectsExcessEventStreams(t *testing.T) {
	server := clients.NewPlanStatusServer(&limitStatusSource{}, &fakeAnnotationSink{}, &fakeImplementSink{}, serverClock{})
	if err := server.Start(); err != nil {
		t.Fatalf("start events server: %v", err)
	}
	defer shutdown(t, server)

	client := newStreamLimitClient()
	defer client.CloseIdleConnections()
	open := make([]*http.Response, 0)
	defer func() {
		for _, response := range open {
			response.Body.Close()
		}
	}()

	accepted := 0
	rejected := 0
	for attempt := 0; attempt < 64; attempt++ {
		resp, err := client.Get(server.URL() + "events")
		if err != nil {
			t.Fatalf("open event stream %d: %v", attempt, err)
		}
		if resp.StatusCode == http.StatusOK {
			accepted++
			open = append(open, resp)
			continue
		}
		rejected++
		if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusServiceUnavailable {
			t.Errorf("rejected event stream status = %d, want 429 or 503", resp.StatusCode)
		}
		resp.Body.Close()
		break
	}
	if accepted == 0 {
		t.Fatal("no event stream was admitted before the limit")
	}
	if rejected == 0 {
		t.Fatalf("all %d event streams were admitted, want a connection limit rejection", accepted)
	}
}

func TestPlanStatusServerRateLimitsEventStreamReconnects(t *testing.T) {
	server := clients.NewPlanStatusServer(&limitStatusSource{}, &fakeAnnotationSink{}, &fakeImplementSink{}, serverClock{})
	if err := server.Start(); err != nil {
		t.Fatalf("start events server: %v", err)
	}
	defer shutdown(t, server)

	client := newStreamLimitClient()
	defer client.CloseIdleConnections()

	accepted := 0
	rejected := 0
	for attempt := 0; attempt < 32; attempt++ {
		resp, err := client.Get(server.URL() + "events")
		if err != nil {
			t.Fatalf("open event stream %d: %v", attempt, err)
		}
		status := resp.StatusCode
		resp.Body.Close()
		if status == http.StatusOK {
			accepted++
			continue
		}
		rejected++
		if status != http.StatusTooManyRequests && status != http.StatusServiceUnavailable {
			t.Errorf("rate-limited event stream status = %d, want 429 or 503", status)
		}
		break
	}
	if accepted == 0 {
		t.Fatal("no event stream was admitted before the rate limit")
	}
	if rejected == 0 {
		t.Fatalf("all %d rapid event-stream connections were admitted, want a rate limit rejection", accepted)
	}
}

func dialChatAttempt(serverURL string) (*clients.WebSocketConn, error) {
	address := strings.Replace(serverURL, "http://", "ws://", 1) + "chat"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return clients.DialWebSocket(ctx, address)
}

func TestPlanStatusServerRejectsExcessChatConnections(t *testing.T) {
	server, _, stop := startChatServer(t)
	defer stop()

	connections := make([]*clients.WebSocketConn, 0)
	defer func() {
		for _, connection := range connections {
			connection.Close() //nolint:errcheck
		}
	}()

	rejected := false
	for attempt := 0; attempt < 32; attempt++ {
		connection, err := dialChatAttempt(server.URL())
		if err != nil {
			if !strings.Contains(err.Error(), "429") && !strings.Contains(err.Error(), "503") {
				t.Fatalf("chat dial %d error = %v, want a connection limit rejection", attempt, err)
			}
			rejected = true
			break
		}
		connections = append(connections, connection)
	}
	if len(connections) == 0 {
		t.Fatal("no chat connection was admitted before the limit")
	}
	if !rejected {
		t.Fatalf("all %d chat connections were admitted, want a connection limit rejection", len(connections))
	}
}
