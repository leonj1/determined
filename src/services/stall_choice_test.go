package services_test

import (
	"context"
	"testing"
	"time"

	"determined/src/models"
	"determined/src/services"
)

func newStallService() *services.PlanStatusService {
	return services.NewPlanStatusService(
		&fakeClock{now: time.Now()}, models.GitContext{}, models.ToolIdentity{},
		services.NewCircularLogBuffer(20))
}

func TestAwaitStallChoiceReturnsSubmittedGuidance(t *testing.T) {
	svc := newStallService()
	prompt := models.StallPrompt{
		StepTitle: "2. Verify migrations",
		Options: []models.StallOption{
			{Decision: models.StallDecisionAcceptWorker, Title: "Accept", Synopsis: "trust the worker"},
			{Decision: models.StallDecisionHoldReviewer, Title: "Hold", Synopsis: "trust the reviewer"},
		},
	}
	got := make(chan models.StallGuidance, 1)
	go func() {
		got <- svc.AwaitStallChoice(context.Background(), prompt)
	}()

	// Wait until the run has parked and published the modal flag, then submit.
	waitFor(t, func() bool { return svc.Snapshot().AwaitingStallChoice })
	snap := svc.Snapshot()
	if snap.StallChoicePrompt != "2. Verify migrations" {
		t.Fatalf("expected the step title published to the page, got %q", snap.StallChoicePrompt)
	}
	if len(snap.StallChoiceOptions) != 2 || snap.StallChoiceOptions[0].Title != "Accept" {
		t.Fatalf("expected both recommendations published to the page, got %+v", snap.StallChoiceOptions)
	}
	if snap.StallChoiceID == 0 {
		t.Fatal("expected a unique id published for the stall prompt")
	}
	if !svc.SubmitStallChoice(models.StallGuidance{
		ID:       snap.StallChoiceID,
		Decision: models.StallDecisionOther,
		Comment:  "hold on the SQLite job",
	}) {
		t.Fatal("submit should report a pending wait")
	}

	guidance := <-got
	if guidance.ID != snap.StallChoiceID || guidance.Decision != models.StallDecisionOther || guidance.Comment != "hold on the SQLite job" {
		t.Fatalf("expected the exact submitted guidance, got %+v", guidance)
	}
	if snap := svc.Snapshot(); snap.AwaitingStallChoice || snap.StallChoiceID != 0 || snap.StallChoicePrompt != "" || snap.StallChoiceOptions != nil {
		t.Fatalf("the modal flag should be cleared after a choice, got %+v", snap)
	}
}

func TestAwaitStallChoiceCancelsOnContextDone(t *testing.T) {
	svc := newStallService()
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan models.StallGuidance, 1)
	go func() { got <- svc.AwaitStallChoice(ctx, models.StallPrompt{StepTitle: "step"}) }()

	waitFor(t, func() bool { return svc.Snapshot().AwaitingStallChoice })
	cancel()

	guidance := <-got
	if guidance.Decision != models.StallDecisionCancel {
		t.Fatalf("a cancelled run should yield StallDecisionCancel, got %+v", guidance)
	}
	if svc.Snapshot().AwaitingStallChoice {
		t.Fatal("the modal flag should be cleared after cancellation")
	}
}

func TestSubmitStallChoiceReportsFalseWhenNoWaitPending(t *testing.T) {
	svc := newStallService()
	if svc.SubmitStallChoice(models.StallGuidance{ID: 1, Decision: models.StallDecisionAcceptWorker}) {
		t.Fatal("submit should report false when no run is parked")
	}
}

func TestDelayedStallChoiceDoesNotResolveTheNextStall(t *testing.T) {
	svc := newStallService()
	ctx := context.Background()

	first := make(chan models.StallGuidance, 1)
	go func() {
		first <- svc.AwaitStallChoice(ctx, models.StallPrompt{StepTitle: "Import receipt"})
	}()
	waitFor(t, func() bool { return svc.Snapshot().AwaitingStallChoice })
	firstID := svc.Snapshot().StallChoiceID
	if firstID == 0 {
		t.Fatal("first stall prompt should publish a non-zero id")
	}
	if !svc.SubmitStallChoice(models.StallGuidance{ID: firstID, Decision: models.StallDecisionAcceptWorker}) {
		t.Fatal("first prompt should accept its own response")
	}
	if got := <-first; got.ID != firstID || got.Decision != models.StallDecisionAcceptWorker {
		t.Fatalf("first stall got %+v, want accept-worker for prompt %d", got, firstID)
	}
	waitFor(t, func() bool { return !svc.Snapshot().AwaitingStallChoice })

	second := make(chan models.StallGuidance, 1)
	go func() {
		second <- svc.AwaitStallChoice(ctx, models.StallPrompt{StepTitle: "Export receipt"})
	}()
	waitFor(t, func() bool { return svc.Snapshot().AwaitingStallChoice })
	snap := svc.Snapshot()
	secondID := snap.StallChoiceID
	if secondID == 0 || secondID == firstID {
		t.Fatalf("second stall prompt id = %d, want a fresh non-zero id distinct from %d", secondID, firstID)
	}
	if snap.StallChoicePrompt != "Export receipt" {
		t.Fatalf("active stall prompt = %q, want Export receipt", snap.StallChoicePrompt)
	}

	// A delayed duplicate of the first response arrives after the next stall opens.
	if svc.SubmitStallChoice(models.StallGuidance{ID: firstID, Decision: models.StallDecisionAcceptWorker}) {
		t.Fatal("stale response for an earlier stall prompt should be rejected")
	}
	select {
	case got := <-second:
		t.Fatalf("stale response resolved the current stall with %+v", got)
	default:
	}
	if snap := svc.Snapshot(); !snap.AwaitingStallChoice || snap.StallChoiceID != secondID || snap.StallChoicePrompt != "Export receipt" {
		t.Fatalf("stale response consumed the current stall prompt: %+v", snap)
	}

	if !svc.SubmitStallChoice(models.StallGuidance{ID: secondID, Decision: models.StallDecisionHoldReviewer}) {
		t.Fatal("current prompt should still accept its own response after a stale one")
	}
	if got := <-second; got.ID != secondID || got.Decision != models.StallDecisionHoldReviewer {
		t.Fatalf("current stall got %+v, want hold-reviewer for prompt %d", got, secondID)
	}
}

// waitFor polls cond until true or the deadline passes, so a test never wedges
// on a state that never arrives.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("condition never became true")
}
