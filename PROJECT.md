# PROJECT

## Overview

`determined` is a command-line tool distributed as a standalone Go binary.
It orchestrates local AI coding CLIs (`droid`, `pi`, or `claude`) to plan and
execute work in the repository where it is run. It is not a hosted service.

## Deployment

| Aspect | Value |
|--------|-------|
| Deployment platform | GitHub Releases (`leonj1/determined`) |
| Deployment type | CLI binary distribution only |
| Production URL | None — there is no hosted production environment |
| Release downloads | https://github.com/leonj1/determined/releases |
| Release pipeline | `.github/workflows/build.yml`, triggered by pushes to `master` |
| Published artifacts | `determined-linux-amd64`, `determined-linux-arm64`, `determined-darwin-arm64` |
| Versioning | `MAJOR.MINOR` from `VERSION` plus the GitHub Actions run number as the patch version |
| Update mechanism | `determined update` downloads the latest supported GitHub Release binary |

The release workflow runs on a self-hosted Linux x64 runner. Each run resolves a
unique semantic version, cross-compiles the supported targets via `make build`,
uploads them as a workflow artifact, and creates a tagged GitHub Release
(`vMAJOR.MINOR.PATCH`) with the binaries attached. Local `make build` produces a
binary only; `make test` runs the test suite in Docker. Neither deploys a
service.

### Runtime environments

- `determined` runs on the user's local machine; each user's installation is
their own runtime environment.
- It invokes the selected AI coding CLI on `PATH` (`droid` by default, or `pi`
  or `claude`) and uses `git` for per-step checkpoints when available.
- The live status page binds to loopback (`127.0.0.1`) by default and is a
  local observability/control surface, not a production web service.
- Operational data stays local to the machine: iteration logs in `logs/`, the
  session record in `~/.determined/session.json`, and temporary status-log
  history under the system temp directory.

## Environment and secrets

- **Runtime environment variables:** none are required by `determined` itself.
  Authentication and configuration for the AI coding CLIs are inherited from
  those tools' own local installations.
- **Repository secrets:** none. No GitHub repository or organization secrets
  are configured or required for builds or releases.
- **CI secrets location:** the release workflow uses the automatically
  provisioned ephemeral `GITHUB_TOKEN` (`${{ github.token }}`) exposed to the
  workflow as `GH_TOKEN`; it is scoped by the workflow's `contents: write`
  permission and is not stored in the repository.
- **Production environment secrets:** none, because there is no hosted
  production environment.

## Related documentation

- [README.md](README.md) — usage, modes, and flags
- [BUILD.md](BUILD.md) — build, test, and release details
- [EXECUTION.md](EXECUTION.md) — execution loop and exit codes
