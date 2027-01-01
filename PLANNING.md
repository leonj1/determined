# Planning behaviour

Plan mode (`./determined --plan "build a todo CLI"`) is the attended half of
determined: it interviews you about the goal, writes the files an execution
run needs (`PLAN.md`, `STEPS.md`, `TESTS.md`), and keeps refining them until an
independent assessor reports no blocking findings. Nothing is implemented
during planning, and the plan files are left in place for a later
`./determined -exec`. This document covers the `--plan` interview loop and the
step-granularity refinement behind it; execute mode is described in
[EXECUTION.md](EXECUTION.md).

## Seeding the goal

`--plan` accepts a goal sentence (`--plan "build a todo CLI"`), the path of a
file to plan from (`--plan TODO.md`), or `--plan "Read TODO.md"`. The supplied
text (or the contents of the supplied file) is written to `GOAL.md`. A goal
that is empty or only a bare `#` heading is rejected before any tool
invocation with exit **1**.

If `GOAL.md` already holds real content, planning asks
`GOAL.md already exists. Use it for this plan? [y/N]`: `y`/`yes` reuses it,
while `n`, `no`, or bare Enter replaces it with the new `--plan` input. An
existing `GOAL.md` that holds only whitespace or a heading is replaced with a
note.

## The interview loop

The planner invocation reads `GOAL.md` and, when present, `ANSWERS.md`. It
then either writes only `QUESTIONS.md` — high-impact clarifying questions — or
writes `PLAN.md`, `STEPS.md`, and `TESTS.md` and no questions file.

- **Question format** — `QUESTIONS.md` is a markdown numbered list, one question
  per top-level item. A question with a finite set of answers lists each one
  immediately below it as an indented bullet in `Label — description` form;
  those bullets become selection buttons, and free-text questions (no choices)
  keep the plain text response. Questions are asked only when `GOAL.md` is
  ambiguous about behaviour the plan must implement, and `Use sensible
doubts` is always offered as an answer.
- **Answers** — each response is appended to `ANSWERS.md` beneath a `## Round N`
  heading as `**Q: <question>**` plus the response. The first round opens with
  a preamble stating that answers clarify the questions asked and do not
  extend `GOAL.md`: behaviour an answer describes that `GOAL.md` does not is
  recorded under `## Out of scope` in `PLAN.md` and planned as no step, design
  decision, or test. `QUESTIONS.md` is then deleted so the next planner pass
  starts clean.
- **Where you answer** — interactive runs (`--interactive`) present each
  question as a browser modal on the status page; ordinary runs read stdin.

## What planning writes

| File | Role |
|---|---|
| `GOAL.md` | The authoritative statement of intent the plan is derived from. |
| `QUESTIONS.md` | The planner's clarifying questions; deleted after each round. |
| `ANSWERS.md` | Append-only Q&A history, one `## Round N` per interview round. |
| `PLAN.md` | The plan, including `## Size`, `## Review profile`, `## Assumptions`, `## Accepted trade-offs`, `## Out of scope`, and `## Simplifications`. |
| `STEPS.md` | An ordered `- [ ]` checkbox list, one focused step per item. |
| `TESTS.md` | Recommended journey/BDD tests, each with an alignment verdict. |
| `REFINEMENTS.md` | The assessor's findings for the current pass; transient. |
| `ANNOTATION.md` | One status-page annotation staged for the tool; transient. |
| `DEMO.html` | Optional self-contained demo of a trivial UI change. |
| `CRITERIA.md` | User-approved BDD journey tests from a `--criteria` session. |
| `MILESTONES.md` | With `-milestones`, replaces `STEPS.md` as the planning output. |

Every step in `STEPS.md` carries a `Purpose:` line stating its functional
intent — the outcome the step exists to achieve, not its technical mechanics —
and ends with `Done when:` and a concrete acceptance condition. A step passes
only when it identifies one bounded change, can begin without inventing
requirements, has completed or explicit prerequisites, settles or deliberately
delegates consequential design choices, and can be completed and reviewed
independently.

## Plan size and the quality gate

`PLAN.md` records an auditable classification under `## Size`:
`**Size:** <trivial|small|medium|large>` followed by a `**Why:**` line scoring
six dimensions (`files`, `behaviours`, `layers`, `surface`, `contract`,
`unknowns`). The largest bucket wins, never an average, and the class is bumped
one step for authentication, secrets, payment, or data deletion — never down.

| Size | Step cap | Recommended tests |
|---|---|---|
| `trivial` | 3 | exactly 1, may be Gherkin-only |
| `small` | 6 | exactly 1, may be Gherkin-only |
| `medium` | 12 | up to 3, including a journey test and a Gherkin scenario |
| `large` | unlimited | up to 3, including a journey test and a Gherkin scenario |

`PLAN.md` also records a `## Review profile` with `**Task type:**`,
`**Risk tags:**`, and `**Reviews required:**`. Determined unions those
declarations with conservative size defaults; execution runs the whole-plan
audit first and then each selected specialist review once (see
[EXECUTION.md](EXECUTION.md)).

Planning enforces the classification itself. Before each assessment the
orchestrator merges its own `BLOCKING:` findings into `REFINEMENTS.md` when the
plan has no recognizable `**Size:**` line, has an incomplete `## Review profile`
section, lists more steps than its size's cap, or recommends more than one test
for a trivial or small plan. The refine loop then has to resolve them like any
other finding.

Three quality modes control how much certainty planning requires:

| Mode | Flag | Planning posture |
|---|---|---|
| standard | *(default)* | Full quality gate and applicable task template. |
| mvp | `--mvp` | Lean gate for the smallest usable outcome; low-risk details are inferred and recorded as assumptions. |
| prototype | `--prototype` | Ask only blocking questions, prefer the shortest path to testing the idea, and accept a `Done when:` that names a simple manual observation. |

`--mvp` and `--prototype` require `--plan`, are mutually exclusive, and are
both incompatible with `--review-plan`.

## One simplicity pass

After the first complete draft, planning runs one whole-plan simplicity
invocation: it removes steps, design decisions, and test recommendations the
goal does not require, merges steps whose `Done when:` can be checked together,
and rewrites any `Done when:` that names the presence of an interface, Fake,
wrapper type, or file instead of a behaviour the goal requires. Every removal
is recorded as one line under `## Simplifications` in `PLAN.md`. The pass runs
once per session; a draft already present when planning starts, a trivial or
small plan, and a milestone plan skip it.

## Recommended tests and alignment verdicts

Planning backfills `TESTS.md` whenever a plan exists without it. Trivial and
small plans list exactly one test, which may be a single Gherkin `Scenario`
with no journey test and no mermaid diagram. Medium and large plans list up to
three tests, including at least one end-to-end journey test and at least one
Gherkin scenario. Each test is a `### Test N: <name>` heading followed by its
journey narrative or a fenced ```gherkin block, and every journey test also
carries a mermaid `sequenceDiagram` of its flow in a fenced ```mermaid block.
A missing diagram triggers one regeneration pass of the whole file; if the
diagrams are still missing, the plan stalls with exit **1**.

Every test section must also end with an alignment verdict judging it against
the functional goal of `GOAL.md` and `PLAN.md`, not its technical mechanics:
`**Alignment:** aligned`, `partial`, or `misaligned`, plus an
`**Alignment note:** <reason>` line for `partial` and `misaligned`.

- Tests with no verdict trigger one alignment invocation; verdicts still
  missing afterwards stall the plan.
- Tests judged `misaligned` trigger **one automatic realign invocation** that
  rewrites only those sections in place, keeping their heading numbers and the
  rest of the file verbatim.
- Any test still `misaligned` after that rewrite is shown with its alignment
  note and gated on an explicit choice: `accept` (keep them and finish
  planning), `rewrite` (run another realign pass), or `drop` (delete those
  sections). `rewrite` and `drop` re-parse the verdicts and re-ask while
  misaligned verdicts remain; a failed prompt read stalls the plan.

Planning therefore cannot finish with a standing misaligned verdict you did
not accept.

## Confirming assumptions

Every assumption and chosen default belongs under a `## Assumptions` heading in
`PLAN.md`, one list item each, rather than buried in prose. After drafting,
planning relays that section as a single question: bare Enter, `y`, `yes`, or
`ok` confirms it, while any other answer is treated as a correction, applied
to the plan through the annotation path, and the documents are republished. A
plan without the section skips the round, and interactive runs render the
assumptions as their own block on the status page.

Deliberately accepted risks live under `## Accepted trade-offs`, one list item
each stating the risk and why it is accepted. Specialist reviews may record an
advisory about one but do not reopen it as a step.

## Step-granularity refinement

Refinement is a read-only assessment followed by a rewrite, repeated until the
plan passes:

1. **Assess** — an independent invocation grades `PLAN.md` and `STEPS.md`
   against the quality gate and applicable task template, treating the
   implementer as a capable engineer with repository access but no unstated
   context or permission to make consequential design decisions. It flags
   steps that require guessing about scope, location, behavior, dependencies,
   interfaces, or validation; steps that are out of order; vague `Done when:`
   criteria; a `Purpose:` that restates the technical action; steps that could
   be merged, or that exist only for an interface, Fake, wrapper type, test
   for a single caller, speculative decision, or convention rather than the
   goal. Objective findings are written to `REFINEMENTS.md` as markdown list
   items beginning `BLOCKING:`; a sound plan is recorded as the single word
   `NONE`.
2. **Ask** — consequential findings that depend on user preference, product
   intent, or risk tolerance become concrete questions in `QUESTIONS.md`, and
   are relayed to you before the rewrite. Answers are recorded in `ANSWERS.md`
   and treated as authoritative for those questions only; they never widen
   `GOAL.md`.
3. **Refine** — the refiner resolves every listed finding by rewriting
   `PLAN.md` and/or `STEPS.md`: splitting oversized steps, merging or deleting
   steps the findings call mergeable, needless, or speculative, and never
   adding a step the findings do not require. It preserves every existing step
   as an incomplete `- [ ]` item with a `Purpose:` line and ends it with
   `Done when:` and a concrete acceptance condition.
4. **Reassess** — the assessment runs again, up to the pass allowance.

One initial assessment always runs, plus a size-dependent number of refine
rounds:

| Size | Refine rounds |
|---|---|
| `trivial` | 0 (a single assessment pass) |
| `small` | 1 |
| `medium` | 2 |
| `large` | `--max-step-passes` (default 2) |

So trivial plans are assessed once, small plans at most twice, medium plans at
most three times, and large plans `1 + --max-step-passes` times. The prototype
mode supplies a configured cap of 0, which leaves trivial and large plans
without a refine round. `--max-step-passes 0` likewise removes the refine round
for large plans, while small and medium plans keep their built-in allowance.

### When the pass cap is exhausted with findings remaining

The plan is never silently accepted with known defects. Each remaining finding
is printed to the terminal and published to the status page, then you choose:

| Answer | Effect |
|---|---|
| `accept` | Finish planning as-is; `REFINEMENTS.md` is removed. |
| `refine` | Grant exactly one more refine pass; a still-dirty assessment brings you back to this gate — there is no auto-accept path. |
| `edit` | Fix `PLAN.md` / `STEPS.md` yourself, press Enter, and the plan is reassessed with a fresh assessment pass. |

A failed prompt read is the Stop path, which stalls the plan (exit **1**).
Skipping the assessment from the status page accepts the plan as it stands
rather than failing on a report the assessor never wrote.

Each invocation — planner, assessor, refiner, test, alignment, realign, demo,
or annotate — is retried until `--max-consecutive-failures` (default 3)
consecutive failures occur, with any success resetting the count, and the
`--max-duration` / `-t` budget (default 1h) is checked between invocations.
Every invocation is teed to `logs/iter-NNNN-<timestamp>.log`.

## Interactive status page

With `--interactive`, the same loop is served on a live HTML page, bound to
loopback (`127.0.0.1`) unless `--status-host` names another interface. The
page shows `GOAL.md`, `PLAN.md`, `STEPS.md`, `TESTS.md`, the assumptions
`block`, and may include `DEMO.html`, alongside the workflow steps, activity
entries, and bounded log batches. Planning questions appear as browser modals
and are answered there; Skip aborts just the active invocation and Stop ends
the session.

After a ready plan the page stays available: annotate the Goal, Plan, Steps,
or Tests section and the annotation is staged in `ANNOTATION.md` and applied by
one invocation (a Goal annotation discards and rebuilds `PLAN.md`,
`STEPS.md`, `TESTS.md`, and the demo). **Implement** starts execution in the
same session, and a successful interactive execution adds the Explanation and
Quiz tabs. A run ended from the page's Stop control reports a stopped outcome.

## Optional UI demo

After planning succeeds, interactive sessions run a distinct post-plan check.
Any previous `DEMO.html` is removed first. The demo invocation only runs when
the plan's profile is trivial or small and its task type is UI, and it writes
`DEMO.html` only if and only if the UI change is trivial and can be shown as
one self-contained HTML document with no backend, build step, package
installation, external assets, or network access. The demo is presentation
only and is never read as execution input.

## Criteria mode (`--criteria`)

An optional attended session that captures user-approved BDD journey tests
*before* planning or execution, so the plan and the final audit have criteria
you wrote rather than criteria the planner invented:

1. **Describe a journey** — you describe a user journey on the terminal;
   pressing Enter finishes the session. The description is written to
   `CRITERIA_REQUEST.md`.
2. **Propose a test** — the tool drafts one Gherkin feature into
   `CRITERIA_DRAFT.md`. A missing or empty draft stalls the session.
3. **Give a verdict** — `accept` (`a`) appends the draft to `CRITERIA.md` as a
   `## Test N` section with a fenced ```gherkin block and asks for another
   journey; `modify` (`m`) appends a `## Revision` note to the request and
   redrafts; `skip` (`s`) forgets the draft and asks for another journey;
   `end` (`e`) keeps this test plus all prior acceptances and finishes;
   `cancel` (`c`) discards every test from this session.

Accepted tests are appended immediately so they survive an interrupt, and
`cancel` restores `CRITERIA.md` to its pre-session snapshot — deleting the file
when the session created it. The transient `CRITERIA_REQUEST.md` and
`CRITERIA_DRAFT.md` are removed when the session ends. Ending with no accepted
tests records nothing.

`--criteria` combines with `--plan` and `-exec`, and the criteria session runs
first; a cancelled session also continues into the rest of the run, while an
interrupt, budget exhaustion, tool failure, or stall aborts the whole run.
`--criteria` is incompatible with `--review-plan`.

When `CRITERIA.md` exists, the planning prompt must include steps that
implement each of its tests as an automated test, and the execute loop's final
audit will not create `STOP.md` while any of those tests is missing or failing.

## Reviewing an existing plan (`--review-plan`)

Review mode critiques an existing `PLAN.md` and `STEPS.md` (it exits **1**
immediately if either is missing) and never enters the execute loop. It is the
same assess/refine machinery pointed at an existing plan:

- The assessor critiques scope boundaries, assumptions, edge cases, risks,
  sequencing, dependencies, validation, and acceptance criteria, writing
  findings to `REFINEMENTS.md` and consequential questions to
  `REVIEW_QUESTIONS.md`.
- Questions are relayed to you and recorded in `REVIEW_ANSWERS.md`, and the
  refiner treats those answers as authoritative.
- `TESTS.md` is backfilled, aligned, and realigned like plan creation, and the
  size-dependent pass allowance above applies.
- There is no goal seeding and no simplicity pass.

A finished review returns the plan-reviewed outcome with exit **0**.
`--review-plan` is incompatible with `-exec`, `--criteria`, `--mvp`, `-mvp`,
and `--prototype`.

## Milestone planning (`--plan ... -milestones`)

Milestone planning writes `MILESTONES.md` instead of `STEPS.md`; an existing
`STEPS.md` is removed and the removal noted in `NOTES.md`. Tests backfill is
skipped, and the assessor additionally checks that every milestone has an
observable working state, that milestone 1 is a walking skeleton across the
architecture, and that every stubs/flags ledger entry names the milestone that
removes it. The refiner resolves findings in `MILESTONES.md` without writing
`STEPS.md`. `-milestones` requires `-plan` or `-exec`; the outer milestone loop
is described in [EXECUTION.md](EXECUTION.md).

## Chained execution approval

A finished plan never flows straight into execution. `--plan ... -exec` and
the interactive auto-exec path both ask
`Plan approved — begin execution? [y/N]` once the plan is ready. Only `y` or
`yes` starts the execute loop; bare Enter, any other text, or a failed read
declines, leaving the plan files intact and returning the plan-ready outcome.

## Exit codes

| Code | Planning meaning |
|------|------------------|
| `0` | A plan was produced (`PLAN.md` + `STEPS.md`, or `MILESTONES.md`), a plan was reviewed, or a criteria session recorded accepted tests or was cancelled. |
| `1` | Empty or incomplete goal, missing files for review, a tool that produced neither questions nor a plan, a plan or criteria round that stalled, repeated consecutive tool failures, budget exhaustion, or an interrupt. |
| `2` | Usage error: `--mvp`/`--prototype` without `--plan`, `--mvp` with `--prototype`, `--plan` with `--review-plan`, `-exec` with `--review-plan`, `--criteria` with `--review-plan`, `--interactive` without `--plan` or `-exec`, `--exec-model` without an execution phase, an unsupported `--tool`, or a `-chat` conflict. |
