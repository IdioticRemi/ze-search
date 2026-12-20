# AGENTS.md

ze-search is a private, self-hosted search aggregator (one Go binary + embedded React SPA).

## Hard safety & host rules

- **Never hit `search.exor.be` or reuse `./data`.** Use `vp run dev` (throwaway data dir + loopback stub). Any manual run needs a fresh `ZE_DATA_DIR` and empty/loopback `ZE_SEARXNG_URL`.
- **Never kill processes by pattern** (`pkill -f`, `Stop-Process -Name`, `taskkill /IM`). Only kill a PID you spawned or verified to own your port/worktree. Never detach dev servers (`nohup`, `setsid`, `tmux`, `Start-Process`).
- **Worktree setup:** while `.t3/setup-running` names a live PID, wait for `.t3/setup-done` (or read `.t3/setup-failed`) instead of running `vp install`. No marker at all means setup never ran: run `go run ./tools/setup-worktree`. After a rebase or pull brings in new dependencies, run `vp install`.
- **Git/PRs:** never commit or open a PR unless asked. Use conventional commit titles and [.github/pull_request_template.md](.github/pull_request_template.md).

## Commands

- `vp run dev` (`-setup`, `-auth key`, `-api-only`) — safe local stack on free loopback ports.
- `vp run gen` — regenerate `web/src/gen/api.ts` from `internal/api`.
- `vp run check:fast` — codegen drift, gofmt, vet, staticcheck, Go tests (`internal/archtest` included), web fmt/oxlint/typecheck/Vitest.
- `vp run check` — **run before finishing** (`check:fast` + Playwright Chromium e2e journeys). Single journey: `vp run e2e -g "<title>"` (no `--`).
- Update [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) only when changing `ZE_*` env vars, Docker, or CLI flags.
