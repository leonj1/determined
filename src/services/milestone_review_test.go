package services

import (
	"context"
	"errors"
	"io"
	"strings"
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

const milestoneCheckPlan = "## Milestone 1: widget\nGoal: ship widget\nWorking state: widget tests pass\nRisks retired: none\nDepends on: none\n"

const (
	milestoneCheckOpenSteps    = "- [ ] 1. Make widget tests pass.\n  Done when: go test ./... passes.\n"
	milestoneCheckCheckedSteps = "- [x] 1. Make widget tests pass.\n  Done when: go test ./... passes.\n"
)

type milestoneCheckRunner struct {
	files              *reviewFileStore
	failCommand        string
	expectedFailure    string
	verifierSawFailure bool
}

func (r *milestoneCheckRunner) Run(_ context.Context, inv models.Invocation, out io.Writer) error {
	if inv.Binary == "go" {
		command := strings.Join(inv.Args, " ")
		if command == "build ./..." && r.failCommand == "build" {
			_, _ = io.WriteString(out, "./widget.go:1: syntax error\n")
			return errors.New("exit status 1")
		}
		if command == "test ./..." && r.failCommand == "test" {
			_, _ = io.WriteString(out, "--- FAIL: TestWidget (0.00s)\nFAIL\n")
			return errors.New("exit status 1")
		}
		if command == "test ./..." {
			_, _ = io.WriteString(out, "ok\tsample\t0.001s\n")
		}
		return nil
	}
	prompt := strings.Join(inv.Args, "\n")
	switch {
	case strings.Contains(prompt, "Elaborate milestone 1"):
		_ = r.files.Write("STEPS.md", milestoneCheckOpenSteps)
	case strings.Contains(prompt, "Check that every step traces"):
		_, _ = io.WriteString(out, "VERDICT: PASS\nRATIONALE: traces to goal.\n")
	case strings.Contains(prompt, "Work on exactly this step"):
		_ = r.files.Write("STEPS.md", milestoneCheckCheckedSteps)
	case strings.Contains(prompt, "Audit whether the implementation genuinely satisfies the plan"):
		_, _ = io.WriteString(out, "VERDICT: SATISFIED\nRATIONALE: complete.\n")
	case strings.Contains(prompt, "Update the project's existing documentation"):
		return nil
	case strings.Contains(prompt, "Verify milestone 1 working state"):
		if r.expectedFailure != "" && strings.Contains(prompt, r.expectedFailure) {
			r.verifierSawFailure = true
		}
		_, _ = io.WriteString(out, "VERDICT: PASS\nRATIONALE: verifier ignores failing checks.\n")
	case strings.Contains(prompt, "Revise MILESTONES.md from milestone"):
		return nil
	}
	return nil
}

func milestoneCheckConfig() models.Config {
	return models.Config{
		Milestones:         true,
		MilestonesFile:     "MILESTONES.md",
		MilestoneStateFile: ".determined/milestones.json",
		DivergenceFile:     "DIVERGENCE.md",
		StopFile:           "STOP.md",
		PlanFile:           "PLAN.md",
		StepsFile:          "STEPS.md",
		Tool:               models.DroidTool{},
		MaxPlanRevisions:   1,
		MaxIntentRetries:   1,
	}
}

func newMilestoneCheckOrchestrator(files *reviewFileStore, runner *milestoneCheckRunner, cfg models.Config) *MilestoneOrchestrator {
	factory := func(inner models.Config) *Orchestrator {
		return NewOrchestrator(runner, files, reviewClock{}, reviewLogs{}, io.Discard, inner)
	}
	return NewMilestoneOrchestrator(runner, files, reviewClock{}, reviewLogs{}, io.Discard, cfg, factory, nil)
}

func milestoneCheckFiles() *reviewFileStore {
	return &reviewFileStore{data: map[string]string{
		"MILESTONES.md": milestoneCheckPlan,
		"PLAN.md":       "# Plan\n",
		"go.mod":        "module sample\n",
	}, readError: map[string]error{}}
}

func TestMilestoneVerificationPassesWhenAutomatedChecksPass(t *testing.T) {
	files := milestoneCheckFiles()
	runner := &milestoneCheckRunner{files: files}
	cfg := milestoneCheckConfig()

	outcome := newMilestoneCheckOrchestrator(files, runner, cfg).Run(context.Background())

	if outcome != models.OutcomeStopped || outcome.ExitCode() != 0 {
		t.Fatalf("expected a clean completion, got %v (exit %d)", outcome, outcome.ExitCode())
	}
	state, found, err := LoadMilestoneState(files, cfg.MilestoneStateFile)
	if err != nil || !found {
		t.Fatalf("load milestone state: found=%v err=%v", found, err)
	}
	if !state.Milestones["1"].Verified {
		t.Fatal("expected milestone 1 verified when automated checks pass")
	}
	if !files.Exists("STOP.md") {
		t.Fatal("expected STOP.md after successful milestone verification")
	}
}

func TestFailedAutomatedChecksBlockMilestoneVerificationDespitePassVerdict(t *testing.T) {
	tests := []struct {
		name            string
		failCommand     string
		expectedFailure string
	}{
		{name: "build failure", failCommand: "build", expectedFailure: "syntax error"},
		{name: "test failure", failCommand: "test", expectedFailure: "--- FAIL"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			files := milestoneCheckFiles()
			runner := &milestoneCheckRunner{
				files:           files,
				failCommand:     test.failCommand,
				expectedFailure: test.expectedFailure,
			}
			cfg := milestoneCheckConfig()

			outcome := newMilestoneCheckOrchestrator(files, runner, cfg).Run(context.Background())

			if outcome == models.OutcomeStopped || outcome.ExitCode() == 0 {
				t.Fatalf("expected failed automated checks to block successful completion, got %v (exit %d)", outcome, outcome.ExitCode())
			}
			state, found, err := LoadMilestoneState(files, cfg.MilestoneStateFile)
			if err != nil || !found {
				t.Fatalf("load milestone state: found=%v err=%v", found, err)
			}
			if state.Milestones["1"].Verified {
				t.Fatal("failed automated checks must leave milestone 1 unverified even when the verifier says PASS")
			}
			if files.Exists("STOP.md") {
				t.Fatal("failed automated checks must not write STOP.md")
			}
			if !runner.verifierSawFailure {
				t.Fatalf("expected verifier prompt to carry failed check output containing %q", test.expectedFailure)
			}
		})
	}
}
