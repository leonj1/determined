package tests

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"determined/src/clients"
	"determined/src/models"
)

const (
	statusRateLimitStreams = 5
	statusRateLimitMutates = 10
)

// TestStatusServerCapsConcurrentEventStreamsPerIP proves the SSE endpoint
// refuses new long-lived streams once one peer holds the per-IP cap.
func TestStatusServerCapsConcurrentEventStreamsPerIP(t *testing.T) {
	source := newFakePlanStatusSource(models.PlanSessionStatus{})
	server := clients.NewPlanStatusServer(source, &fakeAnnotationSink{}, &fakeImplementSink{}, serverClock{t: time.Date(2026, 8, 2, 10, 0, 0, 0, time.UTC)}).
		WithLogSource(source)
	if err := server.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer shutdown(t, server)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	streams := make([]*http.Response, 0, statusRateLimitStreams)
	defer func() {
		for _, stream := range streams {
			stream.Body.Close()
		}
	}()
	for i := 0; i < statusRateLimitStreams; i++ {
		streams = append(streams, openStatusEventStream(t, ctx, server.URL()+"events"))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL()+"events", nil)
	if err != nil {
		t.Fatalf("build sixth events request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("open sixth events stream: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("sixth /events status = %d, want 429", resp.StatusCode)
	}
}

func openStatusEventStream(t *testing.T, ctx context.Context, url string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("build events request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("open events stream: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("events status = %d, want 200", resp.StatusCode)
	}
	return resp
}

// TestStatusServerCapsConcurrentWebSocketStreamsPerIP proves /chat enforces
// the same per-IP concurrent stream cap as SSE.
func TestStatusServerCapsConcurrentWebSocketStreamsPerIP(t *testing.T) {
	server, _, stop := startChatServer(t)
	defer stop()

	connections := make([]*clients.WebSocketConn, 0, statusRateLimitStreams)
	defer func() {
		for _, connection := range connections {
			connection.Close() //nolint:errcheck
		}
	}()
	for i := 0; i < statusRateLimitStreams; i++ {
		connections = append(connections, dialChat(t, server.URL()))
	}

	status := upgradeStatus(t, server, fmt.Sprintf("http://localhost:%d", server.Port()))
	if !strings.Contains(status, "429") {
		t.Fatalf("sixth /chat upgrade status = %q, want 429", status)
	}
}

// TestStatusServerRateLimitsMutatingEndpointsPerIP proves a burst of accepted
// mutations exhausts the token bucket and blocks the next mutation.
func TestStatusServerRateLimitsMutatingEndpointsPerIP(t *testing.T) {
	server, annotations, implement, stop := startAnnotateServer(t)
	defer stop()

	for i := 0; i < statusRateLimitMutates; i++ {
		resp := postAnnotation(t, server, `{"section":"plan","comment":"note"}`)
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("annotation %d status = %d, want 202", i+1, resp.StatusCode)
		}
	}
	if len(annotations.annotations) != statusRateLimitMutates {
		t.Fatalf("sink annotations = %d, want %d", len(annotations.annotations), statusRateLimitMutates)
	}

	resp := postWithToken(t, server, "implement", "")
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("POST /implement over mutation burst status = %d, want 429", resp.StatusCode)
	}
	if implement.requests != 0 {
		t.Fatalf("implement requests = %d, want 0 after rate limiting", implement.requests)
	}
}

// TestStatusServerRateLimitsLogRequestsPerIP proves flooding /logs is bounded
// even though it is a read endpoint.
func TestStatusServerRateLimitsLogRequestsPerIP(t *testing.T) {
	source := newFakePlanStatusSource(models.PlanSessionStatus{})
	server := clients.NewPlanStatusServer(source, &fakeAnnotationSink{}, &fakeImplementSink{}, serverClock{t: time.Date(2026, 8, 2, 10, 0, 0, 0, time.UTC)}).
		WithLogSource(source)
	if err := server.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer shutdown(t, server)

	throttled := false
	for i := 0; i < 100; i++ {
		resp, err := http.Get(server.URL() + "logs?since=0")
		if err != nil {
			t.Fatalf("fetch logs: %v", err)
		}
		io.Copy(io.Discard, resp.Body) //nolint:errcheck
		resp.Body.Close()
		if resp.StatusCode == http.StatusTooManyRequests {
			throttled = true
			break
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("logs status = %d, want 200 or 429", resp.StatusCode)
		}
	}
	if !throttled {
		t.Fatal("flooding /logs was never rate limited")
	}
}

type statusOversizedStallSink struct{ calls int }

func (s *statusOversizedStallSink) SubmitStallChoice(models.StallDecision, string) bool {
	s.calls++
	return true
}

type statusOversizedExplainSink struct{ calls int }

func (s *statusOversizedExplainSink) RequestExplain() { s.calls++ }

type statusOversizedChatResponder struct{ calls int }

func (c *statusOversizedChatResponder) Answer(models.ChatRequest) models.ChatResponse {
	c.calls++
	return models.ChatResponse{Type: models.ChatResponseReply}
}

func (c *statusOversizedChatResponder) Events(models.PlanSessionStatus, models.PlanSessionStatus) []models.ChatResponse {
	return nil
}

// TestStatusServerRejectsOversizedPostBodies proves every POST endpoint carries
// the body-size bound and rejects oversized bodies before touching a sink.
func TestStatusServerRejectsOversizedPostBodies(t *testing.T) {
	source := newFakePlanStatusSource(models.PlanSessionStatus{})
	annotations := &fakeAnnotationSink{}
	implement := &fakeImplementSink{}
	tasks := &fakeTaskControlSink{accept: true}
	stall := &statusOversizedStallSink{}
	prompts := &recordingPromptSink{result: models.PromptSubmissionAccepted}
	explain := &statusOversizedExplainSink{}
	chat := &statusOversizedChatResponder{}
	server := clients.NewPlanStatusServer(source, annotations, implement, serverClock{t: time.Date(2026, 8, 2, 10, 0, 0, 0, time.UTC)}).
		WithTaskControl(tasks).
		WithStallChoice(stall).
		WithPromptResponses(prompts).
		WithExplainSink(explain).
		WithChatResponder(chat)
	if err := server.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer shutdown(t, server)

	huge := strings.Repeat("x", 1<<20+16)
	bodies := map[string]string{
		"annotate":       `{"section":"plan","comment":"` + huge + `"}`,
		"implement":      huge,
		"task/skip":      huge,
		"task/stop":      huge,
		"stall/choice":   `{"decision":"other","comment":"` + huge + `"}`,
		"prompt/respond": `{"id":1,"answer":"` + huge + `"}`,
		"explain/start":  huge,
		"chat/ask":       `{"text":"` + huge + `"}`,
	}
	for path, body := range bodies {
		resp := postWithTokenExpectingContinue(t, server, path, body)
		if resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Errorf("POST /%s with oversized body status = %d, want 413", path, resp.StatusCode)
		}
	}
	if len(annotations.annotations) != 0 || implement.requests != 0 ||
		tasks.skips != 0 || tasks.stops != 0 || stall.calls != 0 ||
		len(prompts.responses) != 0 || explain.calls != 0 || chat.calls != 0 {
		t.Fatal("an oversized POST reached a sink instead of being rejected")
	}
}

// TestStatusServerBoundsChunkedPostBodies proves bodies with no declared
// Content-Length are still cut off by MaxBytesReader rather than fully
// decoded.
func TestStatusServerBoundsChunkedPostBodies(t *testing.T) {
	server, annotations, _, stop := startAnnotateServer(t)
	defer stop()

	huge := strings.Repeat("x", 1<<20+16)
	body := `{"section":"plan","comment":"` + huge + `"}`
	req, err := http.NewRequest(http.MethodPost, server.URL()+"annotate", strings.NewReader(body))
	if err != nil {
		t.Fatalf("build chunked annotation: %v", err)
	}
	req.ContentLength = -1
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(clients.StatusSessionTokenHeader, server.SessionToken())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("post chunked annotation: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("chunked oversized annotation status = %d, want 413", resp.StatusCode)
	}
	if len(annotations.annotations) != 0 {
		t.Fatalf("sink received %+v, want no oversized annotation", annotations.annotations)
	}
}

func postWithTokenExpectingContinue(t *testing.T, server *clients.PlanStatusServer, path, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, server.URL()+path, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build post %s: %v", path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(clients.StatusSessionTokenHeader, server.SessionToken())
	req.Header.Set("Expect", "100-continue")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("post %s: %v", path, err)
	}
	resp.Body.Close()
	return resp
}
