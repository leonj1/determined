package services_test

import (
	"testing"

	"determined/src/models"
	"determined/src/services"
)

type fakeDocumentSink struct {
	goals []string
	plans []string
	demos []string
	tests []string
	steps [][]models.TaskStep
}

func (s *fakeDocumentSink) SetGoal(goal string)                  { s.goals = append(s.goals, goal) }
func (s *fakeDocumentSink) SetPlan(plan string)                  { s.plans = append(s.plans, plan) }
func (s *fakeDocumentSink) SetDemo(demo string)                  { s.demos = append(s.demos, demo) }
func (s *fakeDocumentSink) SetTests(tests string)                { s.tests = append(s.tests, tests) }
func (s *fakeDocumentSink) SetTaskSteps(steps []models.TaskStep) { s.steps = append(s.steps, steps) }

func documentConfig() models.PlanConfig {
	return models.PlanConfig{
		GoalFile:  "GOAL.md",
		PlanFile:  "PLAN.md",
		DemoFile:  "DEMO.html",
		TestsFile: "TESTS.md",
		StepsFile: "STEPS.md",
	}
}

func TestUserCanResumeWithAllPlanningDocuments(t *testing.T) {
	files := newFakeFileStore()
	files.data["GOAL.md"] = "ship the retry loop"
	files.data["PLAN.md"] = "# Plan\n\nBuild it."
	files.data["DEMO.html"] = "<button>Try it</button>"
	files.data["TESTS.md"] = "# Tests\n\nRetry after failure."
	files.data["STEPS.md"] = "- [x] Build status seeding\n- [ ] Add retries\n"
	sink := &fakeDocumentSink{}

	services.NewPlanDocumentPublisher(files, documentConfig()).Publish(sink)

	if len(sink.goals) != 1 || sink.goals[0] != files.data["GOAL.md"] {
		t.Fatalf("goals = %#v, want exact GOAL.md", sink.goals)
	}
	if len(sink.plans) != 1 || sink.plans[0] != files.data["PLAN.md"] {
		t.Fatalf("plans = %#v, want exact PLAN.md", sink.plans)
	}
	if len(sink.demos) != 1 || sink.demos[0] != files.data["DEMO.html"] {
		t.Fatalf("demos = %#v, want exact DEMO.html", sink.demos)
	}
	if len(sink.tests) != 1 || sink.tests[0] != files.data["TESTS.md"] {
		t.Fatalf("tests = %#v, want exact TESTS.md", sink.tests)
	}
	want := []models.TaskStep{{Text: "Build status seeding", Completed: true}, {Text: "Add retries"}}
	if len(sink.steps) != 1 || len(sink.steps[0]) != len(want) {
		t.Fatalf("steps = %+v, want %+v", sink.steps, want)
	}
	for i := range want {
		if sink.steps[0][i] != want[i] {
			t.Errorf("steps[%d] = %+v, want %+v", i, sink.steps[0][i], want[i])
		}
	}
}

func TestMissingPlanningDocumentsLeavePagePlaceholders(t *testing.T) {
	sink := &fakeDocumentSink{}

	services.NewPlanDocumentPublisher(newFakeFileStore(), documentConfig()).Publish(sink)

	if len(sink.goals) != 0 || len(sink.plans) != 0 || len(sink.demos) != 0 || len(sink.tests) != 0 || len(sink.steps) != 0 {
		t.Fatalf("published missing documents: %+v", sink)
	}
}

func TestAssumptionsReturnsSectionBody(t *testing.T) {
	files := newFakeFileStore()
	files.data["PLAN.md"] = "# Plan\n\nBuild it.\n\n## Assumptions\n\n- Postgres is the datastore\n- Retries cap at 3\n\n## Steps\n\n- do the thing\n"

	got := services.NewPlanDocumentPublisher(files, documentConfig()).Assumptions()

	want := "- Postgres is the datastore\n- Retries cap at 3"
	if got != want {
		t.Fatalf("Assumptions() = %q, want %q", got, want)
	}
}

func TestAssumptionsKeepsFencedHeadingsAndFollowingAssumptions(t *testing.T) {
	files := newFakeFileStore()
	files.data["PLAN.md"] = "# Plan\n\n## Assumptions\n\n" +
		"- Invoices cover a full month\n\n" +
		"```text\n" +
		"# Invoice for February\n\n" +
		"## Assumptions\n" +
		"Total: $0.00\n" +
		"```\n\n" +
		"- Round line items to cents before summing.\n\n" +
		"## Steps\n\n" +
		"- do the thing\n"

	got := services.NewPlanDocumentPublisher(files, documentConfig()).Assumptions()

	want := "- Invoices cover a full month\n\n" +
		"```text\n" +
		"# Invoice for February\n\n" +
		"## Assumptions\n" +
		"Total: $0.00\n" +
		"```\n\n" +
		"- Round line items to cents before summing."
	if got != want {
		t.Fatalf("Assumptions() = %q, want %q", got, want)
	}
}

func TestAssumptionsIgnoresHeadingInsideFenceBeforeRealSection(t *testing.T) {
	for _, tc := range []struct {
		name  string
		open  string
		close string
	}{
		{name: "backticks", open: "```markdown", close: "```"},
		{name: "tildes", open: "~~~markdown", close: "~~~"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := newFakeFileStore()
			files.data["PLAN.md"] = "# Plan\n\n" +
				tc.open + "\n" +
				"## Assumptions\n" +
				"- invented example\n" +
				tc.close + "\n\n" +
				"## Assumptions\n\n" +
				"- real assumption\n\n" +
				"## Steps\n\n" +
				"- do the thing\n"

			got := services.NewPlanDocumentPublisher(files, documentConfig()).Assumptions()

			if got != "- real assumption" {
				t.Fatalf("Assumptions() = %q, want %q", got, "- real assumption")
			}
		})
	}
}

func TestAssumptionsAtEndOfPlanReturnsBody(t *testing.T) {
	files := newFakeFileStore()
	files.data["PLAN.md"] = "# Plan\n\n## Assumptions\n\n- Single tenant only\n"

	got := services.NewPlanDocumentPublisher(files, documentConfig()).Assumptions()

	if got != "- Single tenant only" {
		t.Fatalf("Assumptions() = %q, want %q", got, "- Single tenant only")
	}
}

func TestAssumptionsEmptyForOldFormatPlan(t *testing.T) {
	files := newFakeFileStore()
	files.data["PLAN.md"] = "# Plan\n\nBuild it.\n\n## Steps\n\n- do the thing\n"

	if got := services.NewPlanDocumentPublisher(files, documentConfig()).Assumptions(); got != "" {
		t.Fatalf("Assumptions() = %q, want empty for plan without heading", got)
	}
}

func TestAssumptionsEmptyWhenPlanMissing(t *testing.T) {
	if got := services.NewPlanDocumentPublisher(newFakeFileStore(), documentConfig()).Assumptions(); got != "" {
		t.Fatalf("Assumptions() = %q, want empty when PLAN.md absent", got)
	}
}

func TestGoalOnlyResumePublishesNothingElse(t *testing.T) {
	files := newFakeFileStore()
	files.data["GOAL.md"] = "goal only"
	sink := &fakeDocumentSink{}

	services.NewPlanDocumentPublisher(files, documentConfig()).Publish(sink)

	if len(sink.goals) != 1 || sink.goals[0] != "goal only" {
		t.Fatalf("goals = %#v, want goal only", sink.goals)
	}
	if len(sink.plans) != 0 || len(sink.demos) != 0 || len(sink.tests) != 0 || len(sink.steps) != 0 {
		t.Fatalf("published non-goal documents: %+v", sink)
	}
}
