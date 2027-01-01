# Plan: Grok Build CLI support

Add the Grok Build CLI (`grok`) as a fourth selectable agent alongside `droid`, `claude`, and `pi`.

## How existing agents are wired

`determined` never talks to a coding CLI except by spawning one process per invocation.

1. **Selection.** `--tool` (default `droid`) and optional `--plan-tool` (milestone gates) are parsed in `cmd/determined/main.go` and resolved by `models.SelectTool`. `--model` / `--exec-model` apply to CLIs that accept a model id (`droid`, `claude`); `pi` rejects them.
2. **Invocation.** Each `models.Tool` implements `Invocation(prompt) Invocation{Binary, Args}`. The orchestrator, plan loop, criteria loop, explanation, quiz, verification, specialist reviews, and tie-breaker all call `tool.Invocation(...)`. `clients.ExecCommandRunner` runs `exec.CommandContext` and streams stdout+stderr.
3. **Prompt slot.** Every current tool places the prompt at `Args[1]` (`droid exec <prompt> …`, `pi -p <prompt>`, `claude -p <prompt> …`). `constrainedInvocation` appends drop-test instructions to `Args[1]`; a new tool must keep that slot.
4. **Output parsing.** The loop does not trust the tool's claim of completion. It re-reads `STEPS.md`. Tool stdout is logged and, for Claude `stream-json`, summarized by `TraceToolOutput` for the status page. Unknown lines pass through (truncated).
5. **Roles.** One selected `Tool` fills every role: planner, assessor, refiner, worker, verifier, tie-breaker, specialist reviewer, explainer. `--plan-tool` can pick a different CLI only for milestone planning gates. Adding grok to `SelectTool` makes it available for every role.
6. **Unattended autonomy.** `droid --auto high` and `claude --permission-mode acceptEdits` exist so a permission prompt cannot stall iteration 1.
7. **Config / docs.** No config file for tools. User-facing lists live in README, BUILD.md, EXECUTION.md, USAGE.md, and flag help strings.

## Design choice: headless `-p`, not ACP

Use headless mode: `grok -p "<prompt>" …`.

ACP (`grok agent stdio`) is a JSON-RPC session protocol. Fitting it would require a new runner, initialize/authenticate/session lifecycle, and permission callbacks — a different architecture from `Invocation` + `ExecCommandRunner`. Headless `-p` matches `claude -p` and `pi -p`, keeps the orchestrator tool-agnostic, and needs no session resume (`-s`/`-r`/`-c`) because each determined iteration is an independent prompt.

## Command shape

```
grok -p "<prompt>" --always-approve --no-auto-update --no-alt-screen --output-format plain [--model <model>]
```

| Flag | Why |
|------|-----|
| `-p` first, prompt at `Args[1]` | Satisfies `constrainedInvocation`. |
| `--always-approve` | Unattended loop; equivalent purpose to droid `--auto high`. |
| `--no-auto-update` | Docs require this in scripts/CI so update checks cannot stall a run. Placed after `-p` so the prompt stays at `Args[1]`. |
| `--no-alt-screen` | Keep output inline for logs and the status page. |
| `--output-format plain` | Contiguous assistant text so verdict and finding parsers see markers such as `VERDICT: SATISFIED`. `streaming-json` splits that text across NDJSON chunks and is not traced by the status page. |
| `--model` | Grok accepts `-m` / `--model`; `--model` matches droid and claude. |
| `--cwd` omitted | The runner already inherits determined's working directory. |

Auth stays outside determined: `grok login` or `XAI_API_KEY`.

## Files to change

- `src/models/tool.go` — `ToolNameGrok`, `GrokTool`, `SelectTool` accepts grok and a model override.
- `src/models/tool_test.go` — command rendering, model override, identity.
- `cmd/determined/main.go` — help strings; `--plan-tool` accepts grok.
- `cmd/determined/main_test.go` — grok `--exec-model` is accepted (unlike pi).
- `src/services/plan_orchestrator.go` — comment that grok also puts the prompt at `Args[1]`.
- README.md, BUILD.md, EXECUTION.md, USAGE.md — list grok.

## Tests

Follow `src/models/tool_test.go`: selected grok runs the expected command, `--model` is appended, identity carries name and model, unknown tools still fail. CLI test that `--tool grok --exec-model …` is not a usage error. Run `go test ./...` and the Node status-page tests.

## Out of scope

ACP client, session resume across iterations, grok-specific output tracing, changing the default tool from droid.
