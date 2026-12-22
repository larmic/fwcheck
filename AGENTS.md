# Agent guidelines

Rules for AI coding agents (Claude Code, Copilot, Codex, …) working in this repository.
Humans are welcome to follow them too.

## Project

fwcheck, a CLI that checks a UniFi firewall against a desired state. Go; the only dependency is
`go.yaml.in/yaml/v3` for reading the desired state.
`fwcheck export`, `draft`, `validate`, `plan`, `netns` and `run` are implemented; the planned commands are listed in `README.md`.

- `main.go`: command dispatch (`export`, `draft`, `validate`, `plan`, `netns`, `run`, `version`, `help`), help texts in `commands.go`
- `config.go`: configuration from `FWCHECK_*` environment variables, those not set read from the configuration
  file (`internal/configfile`, default `/etc/fwcheck/fwcheck.env`, written by `fwcheck config` in `configcmd.go`)
- `internal/unifi`: read-only client for the UniFi Network Integration API
- `internal/export`: writes the dated JSON snapshot; `internal/snapshot`: its file format, reads it back
- `internal/spec`: the desired state, the core without I/O
- `internal/draft`: derives the desired state from a snapshot; test data must be made up, never taken
  from a real network (see `internal/draft/testdata`)
- `internal/spec/validate.go`: the checks of `fwcheck validate`
- `internal/plan`: turns a desired state into the concrete tests (`fwcheck plan`)
- `internal/netns`: works out the network namespaces of a desired state from the snapshot and the checker's
  interface and writes `install-netns.sh` (`fwcheck netns`); fwcheck never runs it, the person reviews and runs it.
  Network names must only reach comments and quoted here-documents of the script (see `script_test.go`);
  `install-netns.sh` is tested for real by `make integration`
- `internal/mqtt`: publishes to an MQTT broker (connect, publish QoS 1, disconnect; no library);
  `internal/report`: the result of a run as Home Assistant discovery and state messages
- `internal/run`: executes them (`fwcheck run`); network access behind the `System` interface,
  `linux.go` enters network namespaces, tested for real by `make integration` (privileged Docker)
- Anything sent to Docker must not contain `.env`, `export/` or `fwcheck.yaml`: build contexts are
  made from `git ls-files`, see the `integration` target
- `internal/specfile`: writes and reads the desired state as YAML
- `packaging/`: the .deb and .rpm (nfpm, built by `make go-build-packages`, smoke-tested in CI) with the systemd
  units `fwcheck.service` and `fwcheck.timer`; the package installs the timer but never enables it. The guide
  shows the same units for an install by hand (`site/src/data/setup.ts`, kept equal by `setup.test.ts`)
- `site/`: the guide at https://fwcheck.larmic.de (Astro, English, design of larmic.de), deployed by
  `.github/workflows/pages.yml`; `site/go.mod` only fences it off from `./...` (npm packages ship `.go` files)
- `site/src/example/`: the made-up example network of the guide. `snapshot/` is hand-made input in the format of
  `fwcheck export`; `fwcheck.draft.yaml` (written by `fwcheck draft`), `fwcheck.yaml` (the draft plus one why) and
  the `*.txt` outputs are golden files written by `go test -run TestSiteExample -update-site-example`
  (`site_example_test.go`); never edit them by hand, never put real network data there
- A desired state (`fwcheck.yaml`) and snapshots (`export/`) describe a real network and never go into
  this repository; both are git-ignored

## Before every commit

Run `make check`. It runs exactly what CI runs:

1. `go mod tidy -diff`: go.mod must be tidy
2. `golangci-lint run`: lint and formatting (gofumpt, goimports)
3. `go test -race -shuffle=on` with a total coverage of at least `MIN_COVERAGE` (80 %)

Do not commit if `make check` fails. Fix the cause instead of the symptom.

## Before every change to the guide (`site/`)

Run `make site-gates` (what the `gates` job of `pages.yml` runs). The same rules apply: do not loosen a gate
(coverage thresholds in `site/vitest.config.ts`, the JS budget, ESLint, html-validate, axe), fix the cause.
When a command or `FWCHECK_*` variable changes, update `site/src/data/reference.ts`; when output formats change,
regenerate the golden files of the example and check the guide still tells the truth.

## Rules

- **Never weaken quality gates to get green.** Do not delete, skip or loosen tests, do not lower `MIN_COVERAGE`,
  do not disable linters, add `//nolint` or change `.golangci.yml`, `.github/`, `Makefile`, `renovate.json` or
  `AGENTS.md` unless the task explicitly asks for it. These paths are protected by CODEOWNERS.
- **Every behaviour change needs a test.** New commands, new error cases and bug fixes come with a table-driven
  test that fails without the change. Calls to the UniFi API are tested against an `httptest` server.
- **Keep the docs in sync.** Every command documents in `README.md` what it needs (configuration, permissions,
  prerequisites) and what it produces.
- **Standard library first.** Do not add a dependency for something `net/http`, `log/slog`, `encoding/json` or
  `testing` can do. If a dependency is really needed, say why in the commit message.
- **Errors are handled, not ignored.** No `_ =` on errors that matter; wrap with `fmt.Errorf("...: %w", err)`.
  Use `context.Context` for everything that does I/O.
- **Configuration via environment variables** in `config.go`, validated at startup, documented in `README.md`.
  The configuration file holds the same names; a new variable that belongs there goes into `variables` in `configcmd.go`.
- **Small, focused commits** with a message that explains the why.

## Useful commands

```sh
make            # list all targets
make check      # everything CI checks (run before committing)
make export     # run fwcheck export locally
make draft      # run fwcheck draft on the newest snapshot
make validate-draft # draft from the newest snapshot and validate that draft
make plan-draft   # draft from the newest snapshot and plan that draft
make netns        # write install-netns.sh for ./fwcheck.yaml (on the checker)
make netns-draft  # draft from the newest snapshot and write install-netns.sh for that draft
make site-gates # every gate of the guide (site/)
make run-draft    # draft from the newest snapshot and run that draft (Linux, sudo)
make vuln       # govulncheck
make release      # suggest the next version, tag and push it (asks first; people only, never agents)
make pre-release  # the same for a release candidate vX.Y.Z-rc.N
```
