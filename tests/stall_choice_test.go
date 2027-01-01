package tests

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"determined/src/clients"
	"determined/src/models"
	"determined/src/services"
)

func waitForStallSnapshot(t *testing.T, service *services.PlanStatusService, ready func(models.PlanSessionStatus) bool) models.PlanSessionStatus {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if snapshot := service.Snapshot(); ready(snapshot) {
			return snapshot
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("stall status condition never became true")
	return models.PlanSessionStatus{}
}

func TestPlanStatusServerRejectsDelayedStallChoiceAfterNextStallOpens(t *testing.T) {
	clock := newSteppingClock(planStart())
	service := services.NewPlanStatusService(
		clock, models.GitContext{}, models.ToolIdentity{}, services.NewCircularLogBuffer(20))
	server := clients.NewPlanStatusServer(service, nil, nil, clock).WithStallChoice(service)
	if err := server.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer shutdown(t, server)

	first := make(chan models.StallGuidance, 1)
	go func() {
		first <- service.AwaitStallChoice(context.Background(), models.StallPrompt{StepTitle: "Import receipt"})
	}()
	firstSnap := waitForStallSnapshot(t, service, func(s models.PlanSessionStatus) bool {
		return s.AwaitingStallChoice && s.StallChoicePrompt == "Import receipt"
	})
	firstBody := fmt.Sprintf(`{"id":%d,"decision":"accept-worker","comment":""}`, firstSnap.StallChoiceID)
	if resp := postWithToken(t, server, "stall/choice", firstBody); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("first stall response status = %d, want 202", resp.StatusCode)
	}
	if got := <-first; got.Decision != models.StallDecisionAcceptWorker {
		t.Fatalf("first stall got %+v, want accept-worker", got)
	}
	waitForStallSnapshot(t, service, func(s models.PlanSessionStatus) bool { return !s.AwaitingStallChoice })

	second := make(chan models.StallGuidance, 1)
	go func() {
		second <- service.AwaitStallChoice(context.Background(), models.StallPrompt{StepTitle: "Export receipt"})
	}()
	secondSnap := waitForStallSnapshot(t, service, func(s models.PlanSessionStatus) bool {
		return s.AwaitingStallChoice && s.StallChoicePrompt == "Export receipt"
	})
	if secondSnap.StallChoiceID == firstSnap.StallChoiceID {
		t.Fatalf("next stall prompt reused id %d", secondSnap.StallChoiceID)
	}

	// Replaying the delayed first response must not resolve the export stall.
	if resp := postWithToken(t, server, "stall/choice", firstBody); resp.StatusCode != http.StatusConflict {
		t.Fatalf("delayed response status = %d, want 409", resp.StatusCode)
	}
	select {
	case got := <-second:
		t.Fatalf("delayed response resolved the current stall with %+v", got)
	default:
	}
	if snap := service.Snapshot(); !snap.AwaitingStallChoice || snap.StallChoiceID != secondSnap.StallChoiceID || snap.StallChoicePrompt != "Export receipt" {
		t.Fatalf("delayed response consumed the current stall prompt: %+v", snap)
	}

	secondBody := fmt.Sprintf(`{"id":%d,"decision":"hold-reviewer","comment":""}`, secondSnap.StallChoiceID)
	if resp := postWithToken(t, server, "stall/choice", secondBody); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("current stall response status = %d, want 202", resp.StatusCode)
	}
	if got := <-second; got.ID != secondSnap.StallChoiceID || got.Decision != models.StallDecisionHoldReviewer {
		t.Fatalf("second stall got %+v, want hold-reviewer for prompt %d", got, secondSnap.StallChoiceID)
	}
}
