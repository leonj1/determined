package tests

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"determined/src/clients"
	"determined/src/models"
	"determined/src/services"
)

// statusDeltaPayload mirrors the wire shape of a versioned SSE delta. Keeping
// it local lets the regression test decode old full-snapshot events cleanly and
// fail on their empty changes map.
type statusDeltaPayload struct {
	Version uint64                     `json:"version"`
	Changes map[string]json.RawMessage `json:"changes"`
}

// startDeltaStatusServer wires the production status service to the status
// server so the test exercises the payload-free change subscription and delta
// SSE path the real process uses.
func startDeltaStatusServer(t *testing.T) (*clients.PlanStatusServer, *services.PlanStatusService) {
	t.Helper()
	clock := serverClock{t: planStart()}
	status := services.NewPlanStatusService(
		clock,
		models.GitContext{Remote: "git@github.com:leonj1/determined.git", Branch: "master"},
		models.ToolIdentity{Name: models.ToolNameClaude, Model: "opus"},
		services.NewCircularLogBuffer(64),
	)
	status.Start()
	status.SetGoal("build a todo CLI")
	server := clients.NewPlanStatusServer(status, status, status, clock).WithLogSource(status)
	if err := server.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	return server, status
}

func openEventStream(t *testing.T, url string) *bufio.Reader {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"events", nil)
	if err != nil {
		t.Fatalf("build events request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("open events: %v", err)
	}
	t.Cleanup(func() { resp.Body.Close() }) //nolint:errcheck
	if got := resp.Header.Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("events content type = %q, want text/event-stream", got)
	}
	return bufio.NewReader(resp.Body)
}

func TestStatusEventStreamSendsOnlyChangedFieldsAfterInitialSnapshot(t *testing.T) {
	server, status := startDeltaStatusServer(t)
	defer shutdown(t, server)
	reader := openEventStream(t, server.URL())

	initial := readEventData(t, reader)
	for _, want := range []string{
		`"goal":"build a todo CLI"`,
		`"remote":"git@github.com:leonj1/determined.git"`,
	} {
		if !strings.Contains(initial, want) {
			t.Fatalf("initial snapshot = %s, want %s", initial, want)
		}
	}

	status.AddStep("planning project")
	stepEvent := readEventData(t, reader)
	var stepDelta statusDeltaPayload
	if err := json.Unmarshal([]byte(stepEvent), &stepDelta); err != nil {
		t.Fatalf("decode step delta %s: %v", stepEvent, err)
	}
	if stepDelta.Version != 1 {
		t.Errorf("step delta version = %d, want 1", stepDelta.Version)
	}
	if len(stepDelta.Changes) != 1 {
		t.Fatalf("step delta = %s, want only steps", stepEvent)
	}
	if _, ok := stepDelta.Changes["steps"]; !ok {
		t.Errorf("step delta = %s, want steps", stepEvent)
	}
	for _, unchanged := range []string{`"goal":`, `"git":`, `"tool":`, `"startedAt":`} {
		if strings.Contains(stepEvent, unchanged) {
			t.Errorf("step delta = %s, want unchanged field %s omitted", stepEvent, unchanged)
		}
	}

	status.SetPlan("# Plan")
	planEvent := readEventData(t, reader)
	var planDelta statusDeltaPayload
	if err := json.Unmarshal([]byte(planEvent), &planDelta); err != nil {
		t.Fatalf("decode plan delta %s: %v", planEvent, err)
	}
	if planDelta.Version != 2 {
		t.Errorf("plan delta version = %d, want 2", planDelta.Version)
	}
	if len(planDelta.Changes) != 1 {
		t.Fatalf("plan delta = %s, want only plan", planEvent)
	}
	if raw, ok := planDelta.Changes["plan"]; !ok || string(raw) != `"# Plan"` {
		t.Errorf("plan delta plan = %s (ok=%v), want %q", raw, ok, `"# Plan"`)
	}
	if strings.Contains(planEvent, `"goal":`) || strings.Contains(planEvent, `"steps":`) {
		t.Errorf("plan delta = %s, want prior fields omitted", planEvent)
	}
}

func TestLateStatusSubscriberReceivesFullSnapshot(t *testing.T) {
	server, status := startDeltaStatusServer(t)
	defer shutdown(t, server)
	status.AddStep("planning project")
	status.SetPlan("# Plan")

	reader := openEventStream(t, server.URL())
	initial := readEventData(t, reader)
	for _, want := range []string{
		`"goal":"build a todo CLI"`,
		`"plan":"# Plan"`,
		`"steps":[{`,
	} {
		if !strings.Contains(initial, want) {
			t.Errorf("late subscriber initial snapshot = %s, want %s", initial, want)
		}
	}
}
