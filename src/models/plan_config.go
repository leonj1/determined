package models

import "time"

// PlanConfig holds everything one attended plan operation needs. During plan
// creation or review, the tool asks questions via QuestionsFile, determined
// relays them to the user, and records the replies in AnswersFile.
//
// Once a plan exists, determined checks its quality and resolves findings until
// it passes or MaxRefinePasses is reached.
type PlanConfig struct {
	Milestones     bool
	MilestonesFile string
	Operation      PlanOperation // create a plan or review an existing one
	Goal           string        // the user's goal or a file reference used to seed GoalFile
	Invocation     Invocation    // the planning tool command (print mode) run each round
	Budget         time.Duration // wall-clock budget; 0 means unlimited

	AssessInvocation   Invocation // reviews plan and step quality, writing AssessmentFile
	RefineInvocation   Invocation // resolves assessment findings in PlanFile and StepsFile
	SimplifyInvocation Invocation // removes needless plan ceremony after the initial draft
	TestsInvocation    Invocation // backfills TestsFile when a plan exists without it
	DemoInvocation     Invocation // optionally creates a trivial UI demo after planning
	AlignInvocation    Invocation // judges each test in TestsFile against the plan's functional goal
	RealignInvocation  Invocation // replaces misaligned tests in TestsFile with goal-aligned ones
	AnnotateInvocation Invocation // applies one AnnotationFile feedback item to its plan document
	MaxRefinePasses    int        // cap on assess/refine rounds; 0 disables refinement

	// MaxConsecutiveFailures aborts the run after this many consecutive failed
	// tool invocations; a success resets the count. Values below 1 mean a single
	// failure aborts immediately (no retry).
	MaxConsecutiveFailures int

	// MaxIterationDuration bounds a single planning or review tool invocation;
	// one that runs longer is killed and counts as a failed invocation toward
	// MaxConsecutiveFailures. 0 means unlimited.
	MaxIterationDuration time.Duration

	GoalFile       string // where the goal is written (GOAL.md)
	QuestionsFile  string // where the tool writes clarifying questions (QUESTIONS.md)
	AnswersFile    string // where determined appends the Q&A history (ANSWERS.md)
	PlanFile       string // a finished plan output (PLAN.md)
	StepsFile      string // a finished step list output (STEPS.md)
	TestsFile      string // recommended journey/BDD tests output (TESTS.md)
	DemoFile       string // optional trivial UI demo output (DEMO.html)
	AssessmentFile string // where the assessor lists planning issues (REFINEMENTS.md)
	AnnotationFile string // where one page annotation is staged for the tool (ANNOTATION.md)
}
