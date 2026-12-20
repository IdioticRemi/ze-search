# AGENTS.md

ze-search is a private, self-hosted search aggregator (one Go binary + embedded React SPA).

## Hard safety & host rules

- **Never hit `search.exor.be` or reuse `./data`.** Use `vp run dev` (throwaway data dir + loopback stub). Any manual run needs a fresh `ZE_DATA_DIR` and empty/loopback `ZE_SEARXNG_URL`.
- **Never kill processes by pattern** (`pkill -f`, `Stop-Process -Name`, `taskkill /IM`). Only kill a PID you spawned or verified to own your port/worktree. Never detach dev servers (`nohup`, `setsid`, `tmux`, `Start-Process`).
- **Worktree setup:** wait while `.t3/setup-running` names a live PID (and briefly if no marker appears yet, since `go run` creates it only after compiling). If still no marker appears after that grace period, run `go run ./tools/setup-worktree`. On a stale PID or `.t3/setup-failed`, diagnose the error, fix the cause, and rerun `go run ./tools/setup-worktree`. After a rebase or pull brings in new dependencies, run `vp install`.
- **Migrations & caching:** before numbering a SQL migration, run `vp run check:migrations` (and recheck updated `main` before merge; renumber only unapplied migrations). Never cache transient failures as empty results — cover failure followed by successful retry in tests.
- **Git/PRs:** never commit or open a PR unless asked. Use conventional commit titles and [.github/pull_request_template.md](.github/pull_request_template.md).

## Commands

- `vp run dev` (`-setup`, `-auth key`, `-api-only`) — safe local stack on free loopback ports.
- `vp run gen` — regenerate `web/src/gen/api.ts` from `internal/api`.
- `vp run check:fast` — codegen drift, migration collisions vs `origin/main`, gofmt, vet, staticcheck, Go tests (`internal/archtest` included), web fmt/oxlint/typecheck/Vitest.
- `vp run check` (`check:quiet` logs full output to `.design/check.log` and prints pass/fail tail) — **run before finishing** (`check:fast` + Playwright Chromium e2e journeys; use `given`/`when`/`then` from `web/e2e/fixtures.ts`). **Never run built-in `vp check --fix` from the repo root** (it reformats unrelated files); format only touched files and inspect `git diff`. Single journey: `vp run e2e -g "<title>"` (no `--`).
- `vp run shots <label>` (`--list`, `--views=core|all|<list>`, `--themes=`, `--widths=`, `--bin=`), `vp run shots:diff <before> <after>`, `vp run shots:publish <topic> --files <list>` (`--push` to publish).
- Update [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) only when changing `ZE_*` env vars, Docker, or CLI flags.
