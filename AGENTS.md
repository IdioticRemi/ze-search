# AGENTS.md

ze-search is a **private, self-hosted search aggregator**: one Go binary that
serves a JSON API and an embedded React UI, and queries providers (SearXNG
today) on the server side. It is the owner's daily default search engine, so
**UX, privacy and speed are not negotiable**.

Read [docs/VISION.md](docs/VISION.md) for goals and non-goals,
[docs/DESIGN.md](docs/DESIGN.md) before touching UI,
[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for how requests flow, and
[docs/DECISIONS.md](docs/DECISIONS.md) before reversing anything that looks
deliberate.

Keep the system small. Don't preserve complexity just because it exists, and
don't add abstraction for providers that don't exist yet. *Ways to hurt
yourself* below are hard rules; everything else is a strong default that
explicit developer preferences can override.

## Ways to hurt yourself (don't)

1. **Log search terms.** Never log URLs, `RawQuery`, `Query()` or `RequestURI`.
   `internal/archtest` enforces this.
2. **Make the browser contact third parties.** No CDNs, remote fonts or
   hotlinked images. Proxy through the server with `internal/fetch`.
   `internal/archtest` checks `web/index.html` and the stylesheets.
3. **Fetch untrusted URLs without `internal/fetch`** (SSRF). Only `internal/fetch`
   and `internal/providers/*` may build HTTP clients. `internal/archtest`
   enforces this.
4. **Auto-retry or hammer upstreams.** The owner's SearXNG has its limiter off;
   our cache, singleflight and concurrency caps protect the home IP. Never cache
   failures as empty results.
5. **Hit the live instance (`search.exor.be`) or point dev runs at existing data.**
   `search.exor.be` runs behind the owner's home IP with its limiter off, so
   extra traffic risks getting it banned from upstream search providers.
   - Develop, test, browse and screenshot against `vp run dev`: a fresh data
     dir and a SearXNG stub serving `internal/providers/searxng/testdata/`.
   - Never add `search.exor.be` in Settings → Providers. Even **Test
     connection** hits `/config` and runs a live `/search`.
   - If you start the server any other way, use a fresh `ZE_DATA_DIR` (never
     `./data`, a reused dir or a copied DB: stored provider rows override
     `ZE_SEARXNG_URL`). Set `ZE_SEARXNG_URL` empty or to a loopback stub,
     because a fresh dir seeds its provider from it.
   - Only hit `search.exor.be` if local reproduction is completely exhausted
     (e.g. an upstream wire-format question fixtures cannot answer). Send the
     bare minimum of direct, one-off requests (never drive the interactive UI,
     never loop, retry, sweep or paginate), save the response as a fixture, and
     record why it was unavoidable and exactly what was sent in the PR's
     Verification section (or your final reply if there is no PR).
6. **Hand-edit `web/src/gen/*`.** Change `internal/api`, then run `vp run gen`.
   CI fails on drift.
7. **Edit an applied migration.** Add a new `internal/store/migrations/NNNNN_name.sql`.
8. **Return or store secrets in plaintext.** Secrets are write-only
   (`hasSecrets`/`hasApiKey`) and sealed with `internal/secrets` (`ZE_SECRET_KEY`).
   Never log AI prompts or answers.
9. **Add inline scripts or styles to `index.html`.** The CSP allows `'self'` plus
   the hash of the single `#ze-boot` script, computed at startup. Editing that
   script is fine; adding others is not (`internal/archtest`).
10. **Kill processes by pattern.** Never `pkill -f`, `pgrep | kill`,
    `Stop-Process -Name`, `taskkill /IM`, or kill a PID found by matching a
    name, path or worktree string. This machine runs T3 Code and other dev
    servers at once. Kill only a PID you captured at spawn or verified to own
    your port/worktree.

## Commands

| Task | Command |
|------|---------|
| Install JS deps (also installs the git hook) | `vp install` |
| Run the app (fixture stub, throwaway data dir, API + UI with HMR on free loopback ports; it prints the URLs) | `vp run dev` · `-setup` walks the first-run wizard · `-auth key` for key mode · `-api-only` skips the UI |
| Regenerate TS types from `internal/api` | `vp run gen` |
| **Before you finish** | `vp run check`: codegen drift, gofmt, vet, staticcheck, Go tests, web fmt/lint/typecheck/tests, then the e2e journeys |
| Run the e2e journeys (builds the binary, one throwaway stack per test, Chromium) | `vp run e2e` · `vp run e2e -g "<title>"` for one (no `--`) · `E2E_SKIP_BUILD=1` reuses `bin/` |
| Screenshot matrix for UI review (5 views × 3 themes × desktop/mobile into `.design/shots/<label>/`) | `vp run shots before` on the base branch, `vp run shots after` on yours |
| Fast loops | `go test ./internal/<pkg>/` · `vp run check:web` · `vp run check:fast` (everything but e2e) |

`vp run check` passing locally should mean CI passes. CI additionally runs
`go test -race` and a Docker build and smoke test.

- **Worktree setup:** T3 Code worktrees run `go run ./tools/setup-worktree` (from
  `t3.json`) in the background on creation (`vp install`, Go module download,
  warm build). While `.t3/setup-running` names a live PID, wait for it instead
  of running `vp install` yourself. It ends with `.t3/setup-done` or
  `.t3/setup-failed` (with the output tail). If setup failed, the PID is dead,
  or there is no marker at all, read the output and run setup yourself.
- **Process lifecycle:** Start dev servers and builds from your own shell so
  they exit with your session — never detach with `nohup`, `setsid`, `tmux`, or
  `Start-Process` unless asked. `vp run dev` prints its PID; killing that PID
  (on Unix with plain `kill`, not `-9`) stops the whole stack. `vp` itself
  doesn't always forward termination to children, so stop other background
  tasks with your harness's own stop.

## Where things live

- `internal/api` is the source of truth for wire types; `web/src/gen` is
  generated from it.
- The SPA is embedded from `internal/webui/dist` (`vp run build:web`). In
  development Vite serves the UI and proxies API routes (`web/vite.config.ts`).
- `internal/archtest` holds repo invariants as tests. Add one there when a
  rule here can be checked mechanically.

## Hit every surface (checklists)

The most common defect is a change that works on the path you tested and is
missing everywhere else. Before calling work done, walk this list and note
which entries applied:

- **New API field:** `internal/api` → `vp run gen` → handler/service → UI →
  server test → empty, loading and error states.
- **New setting:** migration (if new storage) → `store` → API (GET and PUT,
  validation) → settings UI with saving/saved/error → actually used where it
  matters → defaults for existing users.
- **New provider type:** implement `provider.Provider` (+ `Suggester`/`Tester`
  if relevant) → `provider.Register` with `api.ProviderType` → config fields in
  `web/src/components/providers-section.tsx` → fixture test in `testdata/` →
  timeouts, concurrency cap, rate-limit mapping (`RateLimitedError`,
  `ErrUnavailable`).
- **New route:** register in `server.Handler` → add it to the route access
  matrix test in `internal/server` → add a dev proxy in `web/vite.config.ts` if
  the browser calls it → mutations go through the same-origin check → no query
  strings in logs.
- **New result kind:** `api.ResultKind` + payload → provider mapping → renderer
  with a generic fallback → dedup still correct.
- **New outbound integration:** decide whether it's untrusted (`internal/fetch`)
  or configured (provider adapter) → document the privacy impact in settings copy.
- **Auth modes:** check both `ZE_AUTH=none` and `ZE_AUTH=key` (profile routes vs
  `/manage`) when touching routes, settings or storage.
- **Reverse states:** every way in needs a way out and a way to see it (e.g.
  enable/disable, block/unblock, pin/unpin). A one-way door is a bug.
- **User-visible change:** add or extend a journey in `web/e2e/`.
- **UI change:** light, dark and black themes; ~390px mobile; keyboard and touch;
  reduced motion. Noticeable visual changes follow the review process in
  `docs/DESIGN.md`.

## Testing and verifying

- Before coding a new state machine, lock or concurrency change, schema or
  migration, or a route/auth-mode change (not small edits in those packages),
  write a half-page sketch covering states, races and both `ZE_AUTH` modes. If
  a reviewer on a different model is available, get one read-only review of the
  sketch first, and include the sketch in any subsequent review brief.
- **Prove user-visible behaviour with a journey** in `web/e2e/*.e2e.ts`: real
  Chromium, real binary, `given`/`when`/`then` steps, role locators. Stub queries
  containing `zz-empty`, `zz-down` or `zz-hang` reach the empty, failure and
  loading states; the AI endpoint is `{stack.stub}/v1` (see `tools/dev/stub*.go`).
  Failures print the step, a screenshot, `error-context.md` and `server.log`
  paths under `test-results/`: read those before rerunning.
- Vitest is for pure logic and for races a browser can't reproduce on demand
  (lost responses, cross-tab epochs, save ordering). Don't add jsdom tests that
  mock the router or `lib/api` to walk a flow; write a journey instead.
- Test behaviour that can break, not what the type system already guarantees.
- **Extend an existing table test before adding a new test.** Keep tests in the
  package they test.
- A bug fix starts with a failing test.
- Claims of "faster" or "smaller" need a before/after number (Go benchmark,
  timing against the fixture stub, or bundle size) in the verification notes.
- No real network in automated tests: use `httptest` and fixtures in
  `testdata/`. No `time.Sleep` for synchronisation: use channels, as in
  `search_test.go`. No retries for flaky tests: fix them.
- Give user-visible frontend changes one integrated pass in a real browser
  against `vp run dev` (never `search.exor.be` — see rule 5). Inspect
  the rendered result and walk the flow as a user — checking layout, visual
  hierarchy and ergonomics — and fix anything rough before handing back.
- If you find yourself writing a rule in prose that a test or lint could check,
  add the check (see `internal/archtest`).

## Pull requests

- Never commit or open a PR unless explicitly asked.
- Conventional commit titles in plain language: `fix(search): ...`, `feat(ui): ...`.
- Follow `.github/pull_request_template.md`: state the problem in a sentence or
  two, explain what changed and why, list verification, and end with the model
  and harness that did the work.
- UI changes need before/after screenshots; motion or timing changes need a
  short video. Upload PR evidence to GitHub — never commit PR-only screenshots
  or assets.
- One request is one PR. Split only when asked.

## Documentation

Most code changes need no doc change; agents can read the code.

- Before adding a paragraph, ask what a maintainer would get wrong without it.
  If reading the relevant code answers the question, leave it out.
- Do not document every feature, enumerate fields, constants, timeouts or
  migration numbers, narrate control flow, maintain file catalogs, or append PR
  summaries. Anything that can drift will drift.
- Update `docs/ARCHITECTURE.md` only when flows or invariants change. Add a
  dated entry to `docs/DECISIONS.md` for decisions someone might otherwise
  reverse. Update `docs/VISION.md` when the roadmap moves.
- When a documented decision or constraint changes, rewrite or remove the
  affected text instead of appending another account of the new behavior.
- Don't commit implementation plans, research notes or agent scratch files
  (`.design/` is git-ignored).

## Taste

- **Go:** stdlib first; small packages; wrap errors with `%w`; pass `context`
  everywhere; sentinel errors for conditions callers branch on.
- **TS:** no `any`. Server state lives in TanStack Query, URL state in the
  router (plain `?q=` params), device prefs in `lib/device.ts`. Only
  `lib/api.ts` calls `fetch` (lint rule). Tailwind with tokens from
  `index.css`; no new colours outside the tokens.
- Default to no comment. Write one only for a constraint, external quirk or
  invariant the code can't show (1–4 lines max).
- React effects are only for synchronizing with external systems. Derive in
  render and act in handlers.
- No continuously repainting animations; they peg the GPU on high-refresh
  displays.
- UI copy is short and plain, and says where data goes when it leaves the
  server.
- If a rule here fights the task in front of you, say so loudly and get a human
  sign-off before breaking it.
