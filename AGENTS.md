# AGENTS.md

ze-search is a **private, self-hosted search aggregator**: one Go binary that
serves a JSON API and an embedded React UI, and queries providers (SearXNG
today) on the server side. It is the owner's daily default search engine, so
**UX, privacy and speed are not negotiable**.

Read [docs/VISION.md](docs/VISION.md) for goals and non-goals and
[docs/DESIGN.md](docs/DESIGN.md) before touching UI. Read
[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for how requests flow, and
[docs/DECISIONS.md](docs/DECISIONS.md) before reversing anything that looks
deliberate.

Keep the system small. Don't preserve complexity just because it exists, and
don't add abstraction for providers that don't exist yet.

## Glossary

- **Provider type**: compiled-in code (e.g. `searxng`) registered in `init()`.
- **Provider instance**: a configured DB row of a type (URL, write-only secrets, enabled, position).
- **Vertical**: a kind of search (`web` today; images, videos… later).
- **Fan-out**: querying every instance of a vertical in parallel, then merging and deduplicating.
- **Bang**: `!trigger` that redirects to a site's search (Kagi list + user bangs). The **chip** is the UI showing an active leading bang.
- **Domain rule**: a per-user block (later: boost/pin) applied after the cache.

## Ways to hurt yourself (don't)

1. **Log search terms.** Never log URLs, `RawQuery`, `Query()` or `RequestURI`.
   `internal/archtest` enforces this.
2. **Make the browser contact third parties.** No CDNs, remote fonts or
   hotlinked images. Proxy through the server with `internal/fetch`.
3. **Fetch untrusted URLs without `internal/fetch`** (SSRF). Only `internal/fetch`
   and `internal/providers/*` may build HTTP clients. `internal/archtest`
   enforces this.
4. **Auto-retry or hammer upstreams.** The owner's SearXNG has its limiter off;
   our cache, singleflight and concurrency caps protect the home IP. Never cache
   failures as empty results.
5. **Hit the live instance (`search.exor.be`) while running, contributing or
   testing.** It runs behind the owner's home IP with its limiter off, so extra
   traffic risks getting the home IP banned from upstream search providers.
   Never point dev runs, manual checks, browser walkthroughs, screenshot passes,
   Settings → Providers (even **Test connection** calls `/config` and runs a
   live `/search`) or automated tests at `search.exor.be`. Because
   `ZE_SEARXNG_URL` only seeds an empty database and stored provider rows win
   afterwards, always start with a fresh throwaway `ZE_DATA_DIR` (never `./data`,
   a reused directory or a copied DB), explicitly clear `ZE_SEARXNG_URL=` in
   case the shell exports it, and check Settings → Providers before searching.
   To exercise search or provider settings locally, point `ZE_SEARXNG_URL` at a
   local HTTP stub on `127.0.0.1` serving `internal/providers/searxng/testdata/`
   (`/search` returns a `testdata/*.json` body, `/autocompleter` returns `[]`,
   and `/config` returns `{}` for **Test connection**). Only hit
   `search.exor.be` if it is the absolute only way to test something after local
   reproduction is exhausted (e.g. an upstream wire-format question fixtures
   cannot answer). When that happens, be very wary of usage: send the bare
   minimum of direct, one-off requests rather than driving the interactive UI
   (where typing/autocomplete and secondary lookups multiply calls), never run
   loops, retries, sweeps or multi-page fetches, save the response as a fixture,
   and record why it was needed and exactly what was sent in the PR's
   Verification section (or your final reply if there is no PR).
6. **Hand-edit `web/src/gen/*`.** Change `internal/api`, then run `vp run gen`.
   CI fails on drift.
7. **Edit an applied migration.** Add a new `internal/store/migrations/NNNNN_name.sql`.
8. **Return or store secrets in plaintext.** Secrets are write-only (`hasSecrets`/`hasApiKey`) and sealed with `internal/secrets` (`ZE_SECRET_KEY`). Never log AI prompts or answers.
9. **Add inline scripts or styles to `index.html`.** The CSP allows `'self'` plus
   the hash of the single `#ze-boot` script, computed at startup. Editing that
   script is fine; adding others is not.
10. **Point dev runs at data you care about (or an existing `./data` DB).**
    Always use a fresh throwaway `ZE_DATA_DIR`; an existing database can also
    carry a stored live provider URL (see rule 5).

## Commands

Windows note: in Git Bash, Go and `vp` may not be on `PATH`. Prefix commands with
`export PATH="$LOCALAPPDATA/vite-plus/bin:/c/Program Files/Go/bin:$PATH"`.

| Task | Command |
|------|---------|
| Install JS deps (also installs the git hook) | `vp install` |
| Run the API on :8080 (no search provider / local stub) | `ZE_AUTH=none ZE_SEARXNG_URL= ZE_DATA_DIR=$(mktemp -d) vp run dev:server` (replace `ZE_SEARXNG_URL=` with `ZE_SEARXNG_URL=http://127.0.0.1:<port>` for a local fixture stub; **never** `search.exor.be`) |
| Run the UI with HMR on :5173 (proxies to :8080) | `vp run dev:web` |
| Regenerate TS types from `internal/api` | `vp run gen` |
| **Before you finish** | `vp run check`: codegen drift, gofmt, vet, staticcheck, Go tests, web fmt/lint/typecheck |
| Fast loops | `go test ./internal/<pkg>/` · `vp run check:web` |
| Production binary | `vp run build` → `bin/ze-search` (UI embedded) |
| Refresh embedded bangs | `go run ./tools/bangs-update` |
| Refresh embedded reputation lists | `go run ./tools/reputation-update` |

`vp run check` passing locally should mean CI passes. CI additionally runs
`go test -race` and a Docker build and smoke test.

**T3 Code worktrees** run `go run ./tools/setup-worktree` (from `t3.json`) in
the background on creation: `vp install`, Go module download, and a warm build
of packages, tests and tools. While `.t3/setup-running` names a live PID, wait
for it instead of running `vp install` yourself. It ends with `.t3/setup-done`
or `.t3/setup-failed` (with the error tail). No marker at all means setup never
ran here: run it yourself.

## Where code lives

- `cmd/ze-search`: wiring, graceful shutdown, first-run provider seeding.
- `internal/api`: wire types, the source of truth for TS types.
- `internal/server`: routes, CSP/CSRF, the SPA shell.
- `internal/search`: fan-out, merge, cache, health.
- `internal/provider` + `internal/providers/<type>`: the provider contract and its implementations.
- `internal/store`: SQLite and migrations.
- `internal/bangs` (+ `data/`), `internal/favicon`, `internal/fetch`, `internal/config`.
- `internal/archtest`: repo invariants as tests.
- `web/src/routes`: pages. `web/src/components`: UI. `web/src/lib`: API client,
  queries, device prefs, formatting. `web/src/gen`: generated.
- `tools/`: one-off Go commands (bang list updater, gofmt check).

## Hit every surface (checklists)

The most common defect is a change that works on the path you tested and is
missing everywhere else.

- **New API field:** `internal/api` → `vp run gen` → handler/service → UI →
  server test → empty, loading and error states.
- **New setting:** migration (if new storage) → `store` → API (GET and PUT,
  validation) → settings UI with saving/saved/error → actually used where it
  matters → reverse path (turning it off works) → defaults for existing users.
- **New provider type:** implement `provider.Provider` (+ `Suggester`/`Tester`
  if relevant) → `provider.Register` with `api.ProviderType` → config fields in
  `web/src/components/providers-section.tsx` → fixture test in `testdata/` →
  timeouts, concurrency cap, rate-limit mapping (`RateLimitedError`,
  `ErrUnavailable`).
- **New route:** register in `server.Handler` → add a dev proxy in
  `web/vite.config.ts` if the browser calls it → mutations go through the
  same-origin check → no query strings in logs.
- **New result kind:** `api.ResultKind` + payload → provider mapping → renderer
  with a generic fallback → dedup still correct.
- **New outbound integration:** decide whether it's untrusted (`internal/fetch`)
  or configured (provider adapter) → document the privacy impact in settings copy.
- **UI change:** light, dark and black themes; ~390px mobile; keyboard and touch;
  reduced motion. Noticeable visual changes follow the review process in
  `docs/DESIGN.md`.

## Testing rules

- Test behaviour that can break, not what the type system already guarantees.
- **Extend an existing table test before adding a new test.** Keep tests in the
  package they test.
- A bug fix starts with a failing test.
- No real network in automated tests: use `httptest` and fixtures in
  `testdata/`. No `time.Sleep` for synchronisation: use channels, as in
  `search_test.go`. No retries for flaky tests: fix them.
- Manual checks, browser walkthroughs, provider settings tests and UI
  screenshots must also stay off `search.exor.be` (see rule 5).
- If you find yourself writing a rule in prose that a test or lint could check,
  add the check (see `internal/archtest`).

## Taste

- **Go:** stdlib first; small packages; wrap errors with `%w`; pass `context`
  everywhere; sentinel errors for conditions callers branch on.
- **TS:** no `any`. Server state lives in TanStack Query, URL state in the
  router (plain `?q=` params), device prefs in `lib/device.ts`. Only
  `lib/api.ts` calls `fetch`. Tailwind with tokens from `index.css`; no new
  colours outside the tokens.
- Comments explain constraints and *why*, not what the code says.
- UI copy is short and plain, and says where data goes when it leaves the
  server.

## Docs and changes

- Most code changes need no doc change; agents can read code. Update
  `docs/ARCHITECTURE.md` only when flows or invariants change. Add a dated
  entry to `docs/DECISIONS.md` for decisions someone might otherwise reverse.
  Update `docs/VISION.md` when the roadmap moves.
- Don't commit plans or scratch notes. `.design/` (screenshots) is git-ignored.
- Commit only when asked. Use conventional commits (`feat:`, `fix:`, `chore:`…).
  PRs use `.github/pull_request_template.md`.
