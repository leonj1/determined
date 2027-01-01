# Jose's Personal Conventions

Full OKF bundle: https://github.com/leonj1/open-doc-format/tree/master/personal-knowledge

Clone for local access:
  gh repo clone leonj1/open-doc-format ~/src/open-doc-format

Fetch any doc on demand:
  gh api repos/leonj1/open-doc-format/contents/personal-knowledge/<path> --jq ".content" | base64 -d

---

## Code Structure (read first)
~/src/open-doc-format/personal-knowledge/conventions/code-structure.md
Key: I/O interfaces + Fake impls, constructor DI, typed arguments, typed value objects over primitives, return values not mutations, no static, Result types over exceptions, <700-line classes, <30-line functions, ≤2 indentations

## I/O Interface Pattern

Every external dependency (filesystem, network, processes, clock, stdin/stdout, database) sits behind a small interface defined by the code that consumes it. Production implementations live in `src/clients/`; hand-written Fakes live under `tests/`.

- Accept interfaces, return concrete types.
- Keep interfaces narrow — only the operations the consumer actually calls.
- Hand-write Fakes; do not add mocking frameworks.
- Never call real I/O directly from services or models.

## Dependency Injection

Dependencies are passed through constructors as typed arguments. Wire real implementations once at the entry point (`cmd/`), and Fakes in tests.

- No package-level singletons or global service locators.
- No `init()` wiring or hidden dependency lookup.
- Constructors validate required dependencies instead of accepting nil.

## Literal Requirements

No magic numbers, strings, paths, ports, URLs, timeouts, or credentials in code. Name every literal as a typed constant or configuration value.

- Credentials and secrets come from environment/configuration, never from source.
- Defaults are explicit, documented, and validated at startup.
- Tests assert exact literal output when behavior depends on a formatted value.

## Size/Complexity Limits

- Classes/files stay under 700 lines.
- Functions stay under 30 lines.
- Nesting stays at two indentations or fewer; extract a named function instead of nesting deeper.
- Return values rather than mutating shared state.

## Route Discipline

HTTP/API routing belongs in `src/routes/`, with one file per resource. Route handlers only parse and validate transport data, call a service, and map domain results to HTTP responses.

- No business logic in handlers.
- No direct database, filesystem, or process I/O in handlers.
- All routes are registered centrally so the surface is auditable.

## Type Discipline

Use typed value objects over primitives for every domain concept: IDs, paths, durations, status values, configuration, and outcomes. Constructors validate invariants, and methods accept the value object instead of a bare primitive.

- No stringly-typed domain APIs.
- No unvalidated type aliases that bypass constructor checks.
- Make invalid states unrepresentable where practical.

## No Static Classes

No static classes, global mutable state, or package-level variables used as shared state. Functions operate on values passed to them.

- Package-level declarations are limited to immutable constants and pure constructors.
- State is owned by an instance and injected explicitly.

## Result Types over Exceptions

Result types over exceptions: return explicit `Result`/`Outcome`/`error` values instead of throwing or panicking. Do not use exceptions for control flow.

- Handle every returned error or result; no silent failures.
- Add actionable context when propagating a failure.
- Panics are reserved for programmer invariants that cannot be recovered.

## Quality Tests

Tests assert observable behavior through public interfaces using hand-written Fakes.

- Reproduce a reported failure first, then assert the corrected behavior.
- Cover the happy path, failure paths, and boundary cases.
- Tests are deterministic: no real network, real clock, real CLI, or sleeps.
- Run the full suite with `make test`.

## Project Layout

~/src/open-doc-format/personal-knowledge/conventions/project-structure.md

- `src/services/` — business logic and orchestration.
- `src/clients/` — real I/O implementations.
- `src/models/` — typed value objects and domain types.
- `src/routes/` — transport entry points.
- `tests/` — at top level. All Fakes live under tests/; never ship Fake implementations in production packages.

## Configuration Rules

Configuration is read once at startup, validated into a typed configuration object, and passed through dependency injection.

- Environment variables carry environment-specific values and secrets.
- Services and clients never read environment variables or config files directly.
- Invalid or missing required configuration fails fast with a clear message.
- Defaults are explicit and documented; `.env` files are not committed.

## Docker/Makefile Dev Loop

Every build and test command goes through the `Makefile` and runs in Docker; no host toolchain is assumed.

- `make build` — build the binary in `Dockerfile.build`.
- `make test` — run the full Go and browser test suite in `Dockerfile.test`.
- `make hooks` — install the pre-commit hook that runs `make test`.
- `make clean` — remove build artifacts.
- CI invokes the same targets used locally.

## Naming

~/src/open-doc-format/personal-knowledge/conventions/naming.md
Key: nouns for classes, verbs for functions, depth = name length

## Git Commits

~/src/open-doc-format/personal-knowledge/conventions/git-commits.md
Key: FEAT/BUG/CHORE prefixes, feature branches, main/master default

## Deployment

~/src/open-doc-format/personal-knowledge/deployment/
Key: Vercel for static, Railway for backends, Dockerfiles, docker-compose, Makefile

## Elegant Objects

Follow Elegant Objects principles (Yegor Bugayenko, https://www.elegantobjects.org/): objects are small, cohesive, and immutable where possible; no getters/setters that expose internals; no static methods; no nulls; no type checks or casts used to branch on behavior.

## PROJECT.md Directive

Every repository keeps a `PROJECT.md` at its root describing purpose, architecture, commands, and current status. Read it before starting work and update it whenever behavior, layout, or workflow changes.

## Docs Directive

Documentation is part of every change. Read the relevant docs before editing code, and update them in the same change whenever behavior, configuration, APIs, or workflows change. Keep examples runnable and filenames accurate.

---

Before writing code:
1. Read ~/src/open-doc-format/personal-knowledge/conventions/code-structure.md
2. Read ~/src/open-doc-format/personal-knowledge/conventions/project-structure.md
3. Read PROJECT.md and the relevant docs
4. Apply all rules listed above

