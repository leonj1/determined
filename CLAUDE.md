# Jose's Personal Conventions

This is the full conventions reference for AI coding agents working in this
repository. Every repo carries both `CLAUDE.md` (full detail) and `AGENTS.md`
(short summary) at its root; keep them in sync.

Full OKF bundle: https://github.com/leonj1/open-doc-format/tree/master/personal-knowledge

Clone for local access:
  gh repo clone leonj1/open-doc-format ~/src/open-doc-format

Fetch any doc on demand:
  gh api repos/leonj1/open-doc-format/contents/personal-knowledge/<path> --jq ".content" | base64 -d

---

## Code Structure (read first)
~/src/open-doc-format/personal-knowledge/conventions/code-structure.md

### I/O interfaces + Fakes
Every boundary that touches the outside world — processes, filesystem, clock,
network, prompting, persistence — sits behind a small interface owned by the
consumer (usually `src/services`). Production implementations live in
`src/clients`; tests use hand-written Fakes, never mocking frameworks.

### Constructor DI
Dependencies arrive through constructors. `New...` functions accept their
collaborators as arguments. Never reach for package globals, singletons, or
service locators.

### Typed arguments and typed objects over primitives
Pass typed values (`models.DocumentURL`, `models.DestinationPath`,
`models.PlanConfig`) instead of bare strings, ints, or maps. Wrap a primitive in
a named type as soon as it has meaning.

### Return values, not mutations
Functions return the new state or outcome. Do not mutate arguments or shared
state behind callers' backs.

### No Static Classes
No static classes, package-level mutable state, or free-floating helper bags.
If behavior needs dependencies or a lifecycle, make it an object constructed
with its dependencies. Pure functions are fine; hidden global state is not.

### Result Types, not exceptions
Model expected outcomes as explicit result/typed values (e.g. `models.Outcome`,
`models.PlanOperation`, verdict types). Reserve Go `error` for unexpected
failures at I/O boundaries and surface it to the caller. Do not panic for
control flow.

### Size and shape
- Classes/files under 700 lines.
- Functions under 30 lines.
- At most 2 levels of indentation; extract helpers until the code reads flat.

## Route Discipline
HTTP handlers are thin adapters: parse and validate the request, call one
service, and map the result to a response. No business logic, no direct
filesystem or process access, and no shared mutable state in a route.
State-changing routes authenticate first (method → authorization → availability
→ payload) and are registered in one place. Every route has a test at the HTTP
boundary.

## Quality Tests
- Every bug fix ships with a regression test that fails before the fix and
  passes after it.
- Test behavior through the I/O interfaces with hand-written Fakes; no mocking
  frameworks.
- Cover the user-visible journey (BDD/Gherkin where it clarifies intent) plus
  focused unit tests for internal rules.
- Tests assert the correct behavior, not merely that code runs. No
  assertion-free tests and no sleeps used to synchronize.
- Run the repository's test command (`make test`) before claiming success.

## Configuration
- Parse configuration once at the entry point (`cmd/determined`) into a typed
  object (`models.Config`, `models.PlanConfig`).
- Pass the typed configuration down through constructors; do not read
  environment variables, flags, or files from deep inside services or clients.
- Keep defaults in one place and validate at the boundary, returning a usage
  error instead of falling through with a zero value.
- No hidden configuration: every knob is an explicit field with a documented
  default.

## Elegant Objects
- Objects are small, cohesive, and immutable where practical.
- Inject collaborators; never construct them inside the object that uses them.
- One responsibility per object and one reason to change.
- Prefer telling objects what to do over pulling data out with getters and doing
  the work elsewhere.
- No null/zero-value surprises: construct objects in a valid state.
- Composition over inheritance; no static helpers and no singletons.

## Project Structure
~/src/open-doc-format/personal-knowledge/conventions/project-structure.md
Key: src/services, src/clients, src/models, src/routes, tests/ at top level

This repository follows that layout:
- `cmd/determined/` — entry point: flags, tool selection, signals, wiring.
- `src/models/` — typed value objects (`Config`, `PlanConfig`, `Outcome`, `Tool`).
- `src/services/` — orchestration and the I/O interfaces it depends on.
- `src/clients/` — real I/O implementations (exec, filesystem, prompters,
  clock, log files, status server, document source/store).
- `tests/` — top-level Go integration tests and Node.js page tests.

## Naming
~/src/open-doc-format/personal-knowledge/conventions/naming.md
Key: nouns for classes, verbs for functions, depth = name length

- Types/objects are nouns (`PlanOrchestrator`, `DocumentStore`).
- Functions/methods are verbs (`Fetch`, `Replace`, `Run`, `Assess`).
- Local variables get longer names as scope/nesting deepens; short names only
  for tiny scopes.

## Git Commits
~/src/open-doc-format/personal-knowledge/conventions/git-commits.md
Key: FEAT/BUG/CHORE prefixes, feature branches, main/master default

- Commit messages start with `FEAT:`, `BUG:`, or `CHORE:` followed by a concise
  imperative summary.
- Work on a feature branch; the default branch is `master` (or `main`).
- Keep commits focused and reviewable.

## Deployment
~/src/open-doc-format/personal-knowledge/deployment/
Key: Vercel for static, Railway for backends, Dockerfiles, docker-compose, Makefile

- Build and test through Docker (`Dockerfile.build`, `Dockerfile.test`,
  `Makefile`) so results are reproducible and need no local toolchain.
- Release builds are versioned from `VERSION` and published as GitHub Release
  assets by the `build` workflow; `determined update` consumes them.

---

Before writing code:
1. Read ~/src/open-doc-format/personal-knowledge/conventions/code-structure.md
2. Read ~/src/open-doc-format/personal-knowledge/conventions/project-structure.md
3. Apply all rules listed above
