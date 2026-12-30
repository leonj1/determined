package services

import (
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"determined/src/models"
)

type reviewFileStore struct {
	data      map[string]string
	readError map[string]error
	writeErr  error
}

func (f *reviewFileStore) Exists(path string) bool { _, ok := f.data[path]; return ok }
func (f *reviewFileStore) Read(path string) (string, error) {
	if err := f.readError[path]; err != nil {
		return "", err
	}
	value, ok := f.data[path]
	if !ok {
		return "", errors.New("missing file")
	}
	return value, nil
}
func (f *reviewFileStore) Write(path, content string) error {
	if f.writeErr != nil {
		return f.writeErr
	}
	f.data[path] = content
	return nil
}
func (f *reviewFileStore) Append(path, content string) error { f.data[path] += content; return nil }
func (f *reviewFileStore) Remove(path string) error          { delete(f.data, path); return nil }

type reviewRunner struct{}

func (reviewRunner) Run(context.Context, models.Invocation, io.Writer) error { return nil }

type reviewClock struct{}

func (reviewClock) Now() time.Time { return time.Unix(0, 0) }

type reviewLogs struct{}

func (reviewLogs) OpenIteration(int) (io.WriteCloser, error) {
	return reviewWriteCloser{Writer: io.Discard}, nil
}

type reviewWriteCloser struct{ io.Writer }

func (reviewWriteCloser) Close() error { return nil }

func TestMilestoneParserIgnoresTrailerHeadingsInsideFences(t *testing.T) {
	content := "# Milestones\n\n## Milestone 1: first\nGoal: ship first\nWorking state: works\nRisks retired: none\nDepends on: none\n```markdown\n## Not a trailer\n```\n\n## Milestone 2: second\nGoal: ship second\nWorking state: works too\nRisks retired: none\nDepends on: 1\n"
	doc, err := ParseMilestones(content)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Milestones) != 2 {
		t.Fatalf("expected both milestones, got %d", len(doc.Milestones))
	}
}

func TestMilestoneTransitionsReturnIndependentState(t *testing.T) {
	doc, err := ParseMilestones("## Milestone 1: first\nGoal: ship\nWorking state: works\nRisks retired: none\nDepends on: none\n")
	if err != nil {
		t.Fatal(err)
	}
	original := NewMilestoneState(doc)
	approved := ApproveIntent(original, 1)
	if original.Milestones["1"].IntentChecked {
		t.Fatal("transition mutated the input state")
	}
	if !approved.Milestones["1"].IntentChecked {
		t.Fatal("returned state was not approved")
	}
}

func TestMilestoneDefinitionChangeInvalidatesVerifiedState(t *testing.T) {
	first, _ := ParseMilestones("## Milestone 1: first\nGoal: old goal\nWorking state: works\nRisks retired: none\nDepends on: none\n")
	changed, _ := ParseMilestones("## Milestone 1: first\nGoal: new goal\nWorking state: works\nRisks retired: none\nDepends on: none\n")
	state := MarkVerified(NewMilestoneState(first), 1)
	if sameMilestones(state, changed) {
		t.Fatal("changed goal must invalidate the persisted definition")
	}
	merged := mergeMilestoneState(state, changed)
	if merged.Milestones["1"].Verified {
		t.Fatal("changed milestone must not stay verified")
	}
}

func TestMilestoneRunStopsWhenInitialStateCannotPersist(t *testing.T) {
	files := &reviewFileStore{data: map[string]string{"MILESTONES.md": "## Milestone 1: first\nGoal: ship\nWorking state: works\nRisks retired: none\nDepends on: none\n"}, readError: map[string]error{}, writeErr: errors.New("disk full")}
	cfg := models.Config{MilestonesFile: "MILESTONES.md", MilestoneStateFile: ".determined/milestones.json"}
	o := NewMilestoneOrchestrator(reviewRunner{}, files, reviewClock{}, reviewLogs{}, io.Discard, cfg, nil, nil)
	if got := o.Run(context.Background()); got != models.OutcomeDroidFailed {
		t.Fatalf("expected persistence failure, got %v", got)
	}
}

func TestDivergenceReadFailureStopsInnerLoop(t *testing.T) {
	files := &reviewFileStore{data: map[string]string{"PLAN.md": "# Plan\n", "STEPS.md": "- [ ] work\n", "DIVERGENCE.md": "signal"}, readError: map[string]error{"DIVERGENCE.md": errors.New("permission denied")}}
	cfg := models.Config{PlanFile: "PLAN.md", StepsFile: "STEPS.md", DivergenceFile: "DIVERGENCE.md", Milestones: true, Tool: models.DroidTool{}, MaxConsecutiveFailures: 1}
	o := NewOrchestrator(reviewRunner{}, files, reviewClock{}, reviewLogs{}, io.Discard, cfg)
	if got := o.Run(context.Background()); got != models.OutcomeDroidFailed {
		t.Fatalf("expected read failure to abort, got %v", got)
	}
}

func TestMilestonePlanningPreservesSelectedMode(t *testing.T) {
	if prompt := BuildMilestonePlanningPrompts(models.PlanModeMVP).Plan; !strings.Contains(prompt, "This is MVP mode") {
		t.Fatalf("MVP quality missing from prompt: %s", prompt)
	}
	if prompt := BuildMilestonePlanningPrompts(models.PlanModePrototype).Plan; !strings.Contains(prompt, "prototype mode") {
		t.Fatalf("prototype quality missing from prompt: %s", prompt)
	}
}

func TestInvalidMilestonesDoNotDeleteSteps(t *testing.T) {
	files := &reviewFileStore{data: map[string]string{"PLAN.md": "# Plan\n", "MILESTONES.md": "invalid\n", "STEPS.md": "keep me\n"}, readError: map[string]error{}}
	o := &PlanOrchestrator{files: files, cfg: models.PlanConfig{Milestones: true, PlanFile: "PLAN.md", MilestonesFile: "MILESTONES.md", StepsFile: "STEPS.md"}}
	if o.planDrafted() {
		t.Fatal("invalid milestones must not be a complete draft")
	}
	if files.data["STEPS.md"] != "keep me\n" {
		t.Fatal("invalid milestone validation deleted STEPS.md")
	}
}

// sigintOnIntentCheckRunner writes the elaboration draft on the first
// invocation, then sends SIGINT to the process while the intent check runs,
// like a user pressing Ctrl+C during that gate.
type sigintOnIntentCheckRunner struct {
	files *reviewFileStore
	draft string
	calls int
}

func (r *sigintOnIntentCheckRunner) Run(ctx context.Context, _ models.Invocation, _ io.Writer) error {
	r.calls++
	if r.calls == 1 {
		return r.files.Write("STEPS.md", r.draft)
	}
	if r.calls == 2 {
		if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
			return err
		}
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestSigintDuringMilestoneIntentCheckPreservesRetriesAndDraft(t *testing.T) {
	const milestones = "## Milestone 1: first\nGoal: ship\nWorking state: works\nRisks retired: none\nDepends on: none\n"
	const draft = "- [ ] draft step\n"
	files := &reviewFileStore{
		data:      map[string]string{"MILESTONES.md": milestones},
		readError: map[string]error{},
	}
	doc, err := ParseMilestones(milestones)
	if err != nil {
		t.Fatalf("parse milestones: %v", err)
	}
	seeded := NewMilestoneState(doc)
	status := seeded.Milestones["1"]
	status.IntentRetries = 1
	seeded.Milestones["1"] = status
	if err := SaveMilestoneState(files, ".determined/milestones.json", seeded); err != nil {
		t.Fatalf("seed milestone state: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT)
	defer stop()
	runner := &sigintOnIntentCheckRunner{files: files, draft: draft}
	cfg := models.Config{
		Milestones:         true,
		MilestonesFile:     "MILESTONES.md",
		MilestoneStateFile: ".determined/milestones.json",
		DivergenceFile:     "DIVERGENCE.md",
		StepsFile:          "STEPS.md",
		MaxIntentRetries:   2,
		Tool:               models.DroidTool{},
	}
	o := NewMilestoneOrchestrator(runner, files, reviewClock{}, reviewLogs{}, io.Discard, cfg, nil, nil)

	if got := o.Run(ctx); got != models.OutcomeInterrupted {
		t.Fatalf("outcome = %v, want %v", got, models.OutcomeInterrupted)
	}
	if runner.calls != 2 {
		t.Fatalf("invocations = %d, want 2 (elaboration and interrupted intent check only)", runner.calls)
	}
	state, found, err := LoadMilestoneState(files, cfg.MilestoneStateFile)
	if err != nil || !found {
		t.Fatalf("load milestone state: found=%v err=%v", found, err)
	}
	if retries := state.Milestones["1"].IntentRetries; retries != 1 {
		t.Fatalf("intentRetries = %d, want 1 preserved", retries)
	}
	if got := files.data["STEPS.md"]; got != draft {
		t.Fatalf("STEPS.md = %q, want preserved draft %q", got, draft)
	}
	if fixes, ok := files.data["FIXES.md"]; ok {
		t.Fatalf("FIXES.md should not record an interrupted intent check: %q", fixes)
	}
}
