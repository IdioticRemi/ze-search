# Decision log

Short records of decisions and why they were made. Add new entries at the
bottom. If you reverse a decision, add a new entry rather than editing the old
one.

## 2026-11-14: Single Go binary with an embedded SPA

Go (net/http, modernc SQLite, `embed`) over Bun-compile or Rust. It's stable
for long-running self-hosted use, has low memory use and cross-compiles easily.
The frontend is built with Vite+ and embedded. Agreed with an independent
reviewer (GPT-6.1 Sol).

## 2026-11-14: React + TanStack Router/Query + Tailwind v4

Ecosystem and maintainability matter more than raw render speed here: the
bottleneck is provider latency. URL-driven state (`q`, `page`, `time`).

## 2026-11-14: No streaming SSR; the boot script prefetches search

An inline, hash-allowed script starts `/api/search` in parallel with the bundle
load. We'll revisit streaming only if measurements on a real phone justify it.

## 2026-11-14: Storage split

- **SQLite:** mutable state (provider instances, prefs, domain rules, bangs,
  favicon cache).
- **Env vars:** deployment config.
- **In memory:** result cache.
- **localStorage:** device-local presentation (theme, density).
- YAML config is deferred until reconciliation semantics are defined.

## 2026-11-14: Providers are compiled in; type vs. instance

No runtime plugins. Account connections (OAuth tokens per user) will be
modelled separately from provider config when Spotify and friends land.

## 2026-11-14: Auth modes `none` | `password` | `proxy`; only `none` implemented

Initially targets trusted-network deployments without a login layer. `ZE_AUTH`
must be set explicitly, or chosen once in first-run setup (see 2026-11-28);
the other modes fail fast until they're implemented.

## 2026-11-14: Bangs come from Kagi's list (MIT), not Helium's service (AGPL)

Helium's bang list is generated from Kagi's bangs plus their own extras, served
by `imputnet/helium-services` (AGPL-3.0). We embed Kagi's MIT list directly,
with attribution, to avoid AGPL obligations.

## 2026-11-14: Visual direction ("hierarchy over decoration")

From two review rounds with GPT-6.1 Sol, using before/after screenshots.

- **Kept:**
  - Geist type and a heavy-"ze" wordmark.
  - oklch tokens with a vermilion accent.
  - Quiet blue titles and a violet visited state.
  - One metadata line per result; a 44rem results column aligned with the
    search box.
  - Keyboard-only accent rail.
  - Sources disclosure only when 2 or more engines agree.
- **Rejected:** glow, staggered motion, single-option tab bars, hover-only
  information.

## 2026-11-14: Active-bang chip

Following Helium, a confirmed leading bang becomes a chip (icon + name) at the
start of the search field. The input then holds only the query, and suggestions
continue for it. Backspace at the start, or tapping the chip, turns it back into
text.

## 2026-11-14: OLED black theme

A fourth theme, `black`, layered as `.dark.black`: a true-black background and
hairline-separated surfaces. Device-local like the other themes.

## 2026-11-14: Agent-friendly repo: rules become tooling

Based on research into how T3 Code (`pingdotgg/t3code`) keeps agent work
reliable:

- One shared `AGENTS.md`; `CLAUDE.md` just imports it.
- One local gate, `vp run check`, which is the same thing CI runs.
- A pre-commit hook (`vp staged`) that only formats, lints and typechecks.
  Tests stay in the gate so commits stay fast.
- Invariants are encoded as tests in `internal/archtest`, or as built-in lint
  rules when a parser is needed (only `lib/api.ts` calls `fetch`), instead of
  prose.
- Docs only record decisions and traps, never file catalogs.
- The safe way to run the app is the easy one (updated 2026-11-30). `vp run
  dev` (`tools/dev`) always uses a fixture stub and a throwaway data dir. It
  picks free loopback ports so parallel worktrees never proxy to each other's
  API, and it owns its process tree so killing its PID (not SIGKILL on Unix)
  leaves nothing behind.
  It generates a throwaway `ZE_SECRET_KEY` and allows loopback HTTP, so key
  mode works locally and no real deployment's key reaches a dev process.
  There is deliberately no plain `dev:server` script: one would default to
  `./data` and whatever `ZE_SEARXNG_URL` the shell has.
- Worktree setup runs in the background (T3 runs `runOnWorktreeCreate`
  scripts async by default) and reports through `.t3/setup-*` markers, so the
  agent can start reading while dependencies install and caches warm.

**Rejected for now:** a custom lint plugin, a context-budget CI check and eval
suites. Those only pay off at a larger scale.

## 2026-11-15: AI answers: Kagi-style `?` trigger (reverses the earlier "no `?` trigger")

This reverses the earlier decision against a `?` trigger.

**How answers are triggered:**
- A query ending in `?` gets an AI answer automatically, as on Kagi. The
  `aiOnQuestion` pref (on by default) turns this off.
- Other queries can use **Ask AI** on the results page, or the `!ai` bang,
  which the server redirects to `/search?q=…&ai=1`.
- There is still no automatic AI for ordinary queries.

**How answers are built:**
- They are grounded only on the top 8 results of the same cached search the
  page shows, so asking AI costs no extra upstream search.
- They stream over SSE (`GET /api/ai/answer`).
- Citations are validated client-side.
- Complete answers are cached in memory for 30 minutes.
- At most 2 AI requests run concurrently.

**Layout:** the panel reserves a fixed height from the first render and keeps
it while streaming. Long answers collapse behind "Show more", so the results
below don't jump.

## 2026-11-15: Secrets encrypted with ZE_SECRET_KEY

API keys are sealed with AES-256-GCM, using a key derived from `ZE_SECRET_KEY`
(SHA-256, domain-separated). The ciphertext is bound to its field name
(authenticated data).

- Without the env var, keys can't be stored, but keyless endpoints such as a
  local Ollama still work.
- If the key changes, the UI says the stored key can't be decrypted and asks
  for it again.
- Both AI API keys and `none`-mode provider secrets use this mechanism; empty
  provider secrets remain `{}` so keyless providers work without
  `ZE_SECRET_KEY`, and legacy plaintext rows are sealed on startup or save.

## 2026-11-15: Images vertical

Plan debated with GPT-6.1 Sol before implementation.

- **Signed proxy, not an open one.** `/img` only fetches URLs the server
  itself emitted (HMAC over mode + exact URL, key persisted in
  `app_settings` so links survive restarts; no expiry since the images are
  public). Cross-site requests are refused before any outbound work.
- **"Show more", not infinite scroll.** Every page is a SearXNG request and
  ~100+ thumbnail fetches; loading more is an explicit choice.
- **One justified flex container** (CSS flex-grow by aspect ratio, ratio
  clamped to 0.5–2.5, sizes reserved from `resolution`), not one block per
  page, so pages join without seams and appending only completes the last row.
- **No favicons on tiles** (they'd add a destination-site fetch per tile); host
  and title are shown as text.
- **Viewer is a modal driven by the URL** (`img`, `ip`), so Back closes it on
  Android and deep links work; only the open image's original is fetched.
- **AVIF isn't proxied yet**: it can't be validated as cheaply as the others.


## 2026-11-16: Instant answers are computed in the browser

Calculator, unit, time-zone and date answers (`web/src/lib/instant`) are pure,
synchronous TypeScript run on the device, not on the server.

- **Why:** `/api/search` only returns when providers answer, so a server-side
  answer can't be instant. A pure function can run on every keystroke in the
  search box and be in the results page's first paint. Nothing extra leaves the
  browser.
- **No dependencies, no `eval`:** a small Pratt parser, hand-written unit tables,
  and `Intl` for time zones (the browser ships the zone database).
- **False positives are worse than misses.** The calculator refuses anything
  that isn't entirely an expression with a real operation, and shapes that are
  usually dates, idioms, versions or phone numbers (`9/11`, `24/7`, `2024-2025`).
- **One answer at a time.** When a local answer exists, SearXNG's own answers
  are hidden so its calculator and unit plugins don't repeat it.
- **In the main bundle**, about 9 kB gzipped. A lazy chunk would miss the first
  paint on a cold cache, which is the point of the feature.

## 2026-11-16: Site rules rank within each page

Rules apply after the shared search cache, on copies. The longest matching domain
wins. Pinned results form the first tier; ordinary and raised results share a
tier with keys i and i - 4.5; lowered results form the final tier. Stable sorting
preserves relative order. Blocks remove results. Images only apply blocks; maps
ignore site rules. The step otherwise works for any vertical. We never fetch
extra pages to promote a site across page boundaries. AI uses this same order.

## 2026-11-17: Reputation is the user's tags; no automatic detection

Reliability is a judgement, so each user is the authority. Paywall, Cookie wall,
Unreliable and Trusted are user notes. We do not
fetch result pages to detect these properties. Third-party lists require a
separate opt-in decision and are not part of this feature.

Tags accumulate across parent domains and subdomains. Explicit site rules win;
otherwise hide outranks lower, raise and label. Effects apply after the shared
cache on copies, within each page. Images apply hiding only; maps ignore tags.
AI skips Unreliable sources even when their configured effect is label only,
and the browser uses the same filtered evidence for its answer cache.

## 2026-11-17: Currency conversion uses ECB reference rates on demand

The server downloads the fixed public ECB daily XML file through `internal/fetch`.
No queries, amounts or currency pairs are sent. These are reference rates, not
trading rates; answers always show the ECB date and mark dates over four days
old as outdated. Unsupported currencies have no fallback source.

Refresh is lazy and singleflight: fresh for six hours, one attempt with a
five-second timeout, then a thirty-minute back-off on failure. The last good
snapshot is persisted and remains usable during an outage or restart. There
is no background polling. Currency conversion defaults on; turning it off
prevents browser rates requests and server ECB fetches.

## 2026-11-16: Places are text, maps are handed off

Maps answers come from the configured SearXNG's OpenStreetMap services. We
show names, addresses and hours, then hand off through plain links to the
device maps app or the preferred maps site. No tiles, photos, routing or
browser geolocation. The target is device-local. A strict hours parser falls
back to the unmodified string; status is withheld when the device offset is
more than 1.5 hours from longitude / 15, since upstream has no time zone.
For distant places, a weekday-labelled schedule is selected using solar time,
rather than calling the device weekday “Today” in an unknown place time zone.

## 2026-11-16: Conservative place cards for local web queries

A pure client classifier recognises short proximity, address and venue-plus-place
queries and vetoes quoted, scoped, question and technical queries. Only these
queries, with the user’s places preference on, incur a cached Maps lookup.
Cards use the side column at xl and a fixed 224px slot below xl from the first
render. Empty/error lookups remove the slot; this one shift is accepted when
web results won the race. After 2.5 seconds following web results, layout gives
up but the request finishes into the shared Maps-tab cache. AI replaces the card.

## 2026-11-17: Home area instead of geolocation

One named home area is a server preference, shared by devices. Browser
geolocation would prompt per device and expose metre-level precision, while
SearXNG's map engines accept text. Only the home name is appended to Maps
near-me queries; coordinates stay local until an explicit maps hand-off.
A capped 15-request local-query experiment selected “in”: 60 results within 10 km,
versus 57 for “near” and 18 for a plain suffix. Extra explicit location targets
win over home. Web queries never change. A response hint handles missing home.

Distances, nearby sorting, the 50 km cutoff and same-country address shortening
run on copies after the cache. Home changes therefore need no server purge.
Photon's city matches lack structured country codes, so the picker keeps the
final country label from a descriptive title as an exact-name fallback; it
never guesses an ISO code or performs another lookup. Unknown countries stay
visible. The home lookup runs only on Find, with manual retries.

## 2026-11-17: Lenses use rewrite plus post-filter

A saved lens appends site operators so engines search the selected sites, then
filters result hosts on copies after the shared cache so the scope is guaranteed.
Site rules and tags still apply. Existing site operators skip the rewrite;
unscoped answers, infoboxes and local cards are omitted during lens searches.
The display query stays separate from provider text. Unknown lenses fail closed.

The nine-request SearXNG experiment tied bare OR and pipe at 30 surviving
results each, versus 27 with parentheses. Bare OR is the simpler tied winner.
The other six requests returned zero while engines reported CAPTCHA/rate limits;
these numbers do not establish a general engine-quality difference. No retries.
Rewrites over 900 bytes fall back to post-filtering rather than truncating sites.
Lenses stay in creation order; Maps drops the scope, and new searches from home
start unscoped.

Lens IDs use SQLite AUTOINCREMENT: a deleted lens URL must stay invalid, even
after another lens is created. Plain INTEGER PRIMARY KEY can reuse deleted IDs
and silently change that URL's scope. Engine corrections and related searches
have the injected site suffix removed on copies; ambiguous site syntax is omitted.

## 2026-11-17: AI follow-up conversations live in browser memory only

A follow-up thread is history, and the vision says no history unless the
user opts in. So the server keeps no session, table or cache for it: the
browser sends the whole thread with each question (`POST /api/ai/followup`,
a POST because a conversation does not belong in a URL, and so it passes the
same-origin check). The thread sits in the in-memory query cache next to the
first answer, so Back restores it and a reload or new search drops it.

The browser never sends sources. The server rebuilds them from the same cached
search, so citation numbers match the first answer and a request cannot inject
evidence. Earlier answers are text the browser sends back; for a trusted
single-user or authenticated-profile session that is acceptable, and the server
still validates and clips them. At most five follow-ups, sharing the AI
concurrency cap; follow-up answers are not cached, because the key would be the
whole thread.

The field's row is reserved from the first render, like the panel body, so it
appearing when the answer finishes does not move the results.

## 2026-11-17: "Go deeper" reads pages only when asked; no robots.txt; simple extraction

Reading result pages is slower and makes the server contact result sites, so
it is opt-in in Settings (off by default) and, even when on, runs only when
the user presses **Go deeper** on a finished answer. Automatic answers stay
snippet-based and fast.

- **Fetching:** only through `internal/fetch` (https, public addresses, size,
  time and redirect caps), at most the top 3 https sources, one GET each,
  never retried. A failed page is skipped and its snippet still used; failures
  are remembered for 10 minutes. The user agent is the server's usual honest one.
- **No robots.txt:** this is one user-initiated fetch of a page the user is
  about to open, not a crawl, so we don't consult robots.txt.
- **Extraction is deliberately simple:** `golang.org/x/net/html` tokeniser, no
  readability library and no JavaScript. Drop non-content and hidden elements,
  prefer the largest `article`/`main`, collect block-level passages, and pick
  passages by question-term overlap (no embeddings), at most 1,500 characters
  per page and 4,500 in total. Client-rendered pages yield little and are
  reported as unread.
- If no page can be read, the snippet answer stays, with a line that says so.

## 2026-11-17: Bundled reputation lists: Wikipedia RSP and Bypass Paywalls Clean

Chosen after the research on #18. Both are embedded, regenerated
by hand with `tools/reputation-update`, never fetched at runtime and off by
default.

- **Wikipedia perennial sources** (CC BY-SA 4.0). Only *deprecated* or
  *blacklisted* becomes Unreliable, and *generally reliable* becomes Trusted.
  *Generally unreliable* is left untagged on purpose: it means "don't cite on
  Wikipedia" and covers YouTube, Reddit, IMDb and Wikipedia itself, which a
  "hide unreliable" effect would otherwise hide. *No consensus*, path-scoped
  entries (`dw.com/en`) and domains whose rows disagree (Fox News, The
  Guardian) are dropped. The derived file is CC BY-SA, separate from our code.
- **Bypass Paywalls Clean** `sites.js` (MIT) as Paywall. It lists sites the
  extension supports, so it includes registration walls and drops sites whose
  bypass broke. It is parsed with regexes, never executed. The upstream has
  moved host twice after DMCA takedowns; the tool fails loudly if it moves or
  its licence changes.
- **Not bundled:** domain-quality ratings (Lin et al.), the Lasser list, Iffy,
  MBFC and NewsGuard, for missing or proprietary licences. Cookie wall stays
  user-only: no maintained list has a usable licence.

The user always wins: their tags are kept, an opposite user tag suppresses
a list's tag, and a dismissal suppresses the tag from every list for the
domain and its subdomains. Dismissals live in their own table,
`domain_tag_dismissals`: a binary from before lists reads every `domain_tags`
row as a user tag, so a rollback would otherwise turn "not trusted" into
"trusted".

## 2026-11-18: Result metadata reserves touch targets

Result menus and source disclosures use 44px targets on phones and coarse
pointers. The controls borrow space from the row padding and stay clear of
the title link, so compact rows keep their density and taps on the title open
the result.

## 2026-11-19: Opt-in per-article paywall checks via Schema.org JSON-LD

This narrows the 2026-11-17 rule against fetching result pages for detection.
Domain-level `Paywall` tags and bundled lists describe whole sites, whereas a
newspaper often publishes subscriber investigations alongside free stories on
the same domain.

- **Opt-in with vertical scope:** `articlePaywallCheck` defaults to `off` for
  new and upgraded profiles, with `news` and `web_and_news` options so News
  checks do not force automatic outbound fetches on everyday Web searches.
- **Per-article only, never feeds site rules:** Findings belong solely to the
  checked URL and show a muted **Restricted access** label with a keyboard- and
  touch-accessible explanation. They never write domain tags, mutate lists,
  change ranking or hidden counts, or alter AI evidence. Existing `Paywall`
  tags and `Paywall` dismissals skip checking and suppress the label.
- **Server-issued opaque handles:** `/api/search` attaches short-lived random
  handles (max 1,024 live, 5-minute TTL, bound to user, vertical, URL and
  display rank) to at most the first three eligible HTTPS results on a copied
  response, never in the shared search cache. `POST /api/paywall-checks`
  accepts only handles, rechecks live scope, tags, dismissals and blocks, and
  returns positives without ever accepting caller-supplied URLs.
- **Hardened, bounded fetches:** Uses `internal/fetch` (public HTTPS port 443,
  `Referer` stripped on redirects, at most one same-host/`www.` HTTPS redirect
  with destination policy rechecked before following, 3-second timeout, 1 MiB
  decoded HTML prefix read, `text/html` only, no cookies or search terms).
- **Strict JSON-LD only:** Parses inline `script[type="application/ld+json"]`
  blocks for `Article`, `NewsArticle` and `BlogPosting` matched to the checked
  or final URL and checks `isAccessibleForFree` (`false` / `"false"`) directly
  or on a direct `hasPart` `WebPageElement`. Truncated prefixes require a
  closed `</script>` and an explicit URL match (no identifier-less fallback).
  No keyword matching, banner heuristics or JavaScript execution.
- **Kind to publishers and the server IP:** Process-wide non-blocking concurrency
  caps (4 global, 1 per normalized host), in-flight URL coalescing on a
  server-owned timeout, deterministic highest-ranked admission per host, and
  in-memory LRU caching (1,024 URL digests: 1 hour for completed/deterministic
  outcomes, 1 minute for transient 5xx/timeout/network errors, 10-minute host
  cooldown on `403`/`429` honoring `Retry-After` up to 1 hour). Raw HTML is
  discarded immediately; nothing is written to SQLite except the preference.

## 2026-11-23: Multi-user private profiles (`ZE_AUTH=key`) with one account key and separate installation management

To share one ze-search installation across people and devices without email,
usernames, passwords, OAuth or query history, we add explicit `ZE_AUTH=key`
mode while preserving `ZE_AUTH=none` for unconverted single-user volumes.

- **One permanent account key per profile + independent management handle:**
  Each profile has one active 32-byte random base64url key (43 chars) stored
  only as a domain-separated keyed HMAC verifier, plus an independent random
  non-secret `profile_id` (`prf_…`) used to bind encrypted data and identify
  the profile to the container CLI. Login-key rotation and recovery never
  require rewriting encrypted settings.
- **Strict profile vs. installation management separation:** Installation
  configuration (shared providers and shared AI service) is controlled by an
  independent 32-byte management key, picked up once via terminal CLI
  (`management take-key`, replaceable via `management rotate-key`). Browser
  management lives under `/manage` and `/manage/api/*` with a fixed 15-minute
  `SameSite=Strict`, `Path=/manage` cookie; legacy `/api/providers*` and
  `/api/ai/config` endpoints are disabled in key mode, and personal profiles
  receive only `{enabled, readPages}` from `/api/ai/status`. Deleting even the
  last profile leaves installation control intact.
- **HKDF-SHA-256 key hierarchy and per-profile AES-256-GCM:** Separate
  versioned subkeys are derived from `ZE_SECRET_KEY` (minimum 32 high-entropy
  chars) for each credential/claim verifier class, management delivery sealing,
  master-key sentinel verification, installation config sealing, and per-profile
  AES-256-GCM encryption bound via AAD to `(version, profile_id, record_kind,
  record_id)`. No plaintext lookup columns exist for personal tables; small
  per-profile collections are decrypted in memory to match entries atomically.
- **Staged database replacement cutover:** First-time conversion from a legacy
  volume runs read-only preflight (supporting `ZE_LEGACY_SECRET_KEY` for shorter
  pre-upgrade secrets), builds and validates a brand-new encrypted SQLite file
  preserving CRUD IDs and `lenses` AUTOINCREMENT sequences, excludes the legacy
  `favicons` table (replaced by a bounded in-memory transient LRU in key mode),
  and atomically swaps and deletes legacy DB/WAL/journal files so old plaintext
  does not linger in free pages. Converted volumes refuse `ZE_AUTH=none`.
- **Fragment bootstrap without credentials in queries/logs:** Cookie-backed
  `/search?q=%s` is the first-choice browser template; the optional private
  keyed template uses `/access#k=<key>&q=%s` (served with HTTP 200 and
  `no-store`, no redirects). The browser strips `#k=…` immediately with
  `replaceState`, exchanges it via same-origin POST, prompts before switching
  an already signed-in profile, and redirects to `/search?q=…` so bangs resolve.
  Stale tabs are guarded both client-side (cross-tab pings, bfcache checks,
  stream aborts) and server-side (`X-Ze-Profile` precondition returning 409).
- **Logout revokes server-side and never deletes the cookie:** All tabs share
  one `__Host-ze_profile` cookie, so a delayed logout's `Set-Cookie` deletion
  could erase the cookie another tab just set for a different profile. The
  revoked cookie stays until it expires and only earns 401s; don't restore the
  `Max-Age=-1` clear. The same applies to management logout.
- **Cross-site `/search` navigations go home in key mode:** a link to
  `/search?q=…` from another site (`Sec-Fetch-Site: cross-site`) is redirected
  to `/` before any session, bang or boot-prefetch work, so other sites can't
  run searches or custom-bang redirects with the Lax profile cookie. Shared
  search links lose their query; we accept that over a confirmation screen.

## 2026-11-27: Search-scoped `omit` filter for "Find other coverage" without #47's menu action

Issue #48 ("Find other coverage of a story from a Web or News result") depended
on #47's search-scoped `omit` URL filter and removable exclusion control, while
#47 itself was closed as not planned. We adopt the `omit` URL contract (up to
eight comma-separated canonical hostnames, filtered post-cache on Web/News
copies with `urlnorm.HostMatches` and mirrored in AI sources and paywall
eligibility) solely to power #48 and shareable filtered URLs, without adding
#47's per-search "Hide this site for this search" menu item or Undo banner.

- **Idempotent canonical hostnames:** `omit` preserves any remaining labels in
  already-normalized result hosts (matching `HostPolicy` / `canonicalHost`),
  so neither the SPA nor the server double-strips `www.`.
- **Literal headline guard without a second parameter:** `GET /search` skips
  `!ai` and bang redirects when a Web/News URL carries a valid `omit` filter,
  so headlines containing `!bang` reach News as text on direct open and reload.
  Removing the exclusion turns the URL back into an ordinary News search rather
  than introducing a separate literal-mode query parameter.

## 2026-11-27: Brave Search API results are neither cached nor sent to AI answers

Verified against Brave's Search API Terms of Use (updated 1 Sep 2026,
`api-dashboard.search.brave.com/terms-of-service`):

- **Caching (`Use Restrictions (i)`):** prohibits storing, caching, or creating
  a database of Search Results other than transient storage required for
  operation. A 10-minute server-side result cache goes beyond transient request
  handling.
- **AI grounding (`Use Restrictions (xiii)`):** prohibits using Search Results
  to create, evaluate, train, re-train, fine-tune, benchmark or otherwise
  improve artificial intelligence models or services offered by customer or
  third parties. Because ze-search lets operators point AI answers at any
  OpenAI-compatible third-party endpoint, passing Brave snippets to it is
  ambiguous under standard terms.

Taking the conservative option, `provider.Policy` (`Cacheable()` / `AllowAI()`)
lets an adapter opt out of both. `brave.Client` returns `false` for both:
any combined search response containing Brave results bypasses the 10-minute
search cache (in-flight singleflight deduplication remains transient), while
any AI-safe subset from other cacheable providers on that search is cached for
AI answers so follow-up AI requests do not re-query them. AI grounding skips
Brave without making a second Brave request or promoting fallback providers.
When Brave is not queried (for example, configured as an unused fallback),
other providers keep full caching and AI grounding unchanged.

The terms treat news, videos and images the same as web (re-checked 28 Nov
2026 for #70), so the same policy covers every Brave tab. Thumbnails served by
Brave's own image host (`imgs.search.brave.com`) also skip the image proxy's
in-memory thumbnail cache and are sent `no-store`. Each tab bills its own
requests, so a Brave instance serves only the tabs saved in its config. A saved
instance with no tab choice serves web only, so upgrading never starts charging
for new tabs.

## 2026-11-28: Multi-provider source disclosure and quiet attribution footer

Extends the 2026-11-14 "2+ engines only" source disclosure rule for
multi-provider results: single-provider, single-engine results stay unchanged
(no "1 source" button, no per-result badges), single-provider multi-engine
results keep `via google · duckduckgo`, and multi-provider results group
engines under provider display names (`via SearXNG (google, bing) · Mojeek`).
When visible results on any tab include Brave Search or Marginalia, a single
quiet footer line renders beneath the results next to `DegradedNote`.

## 2026-11-28: Buffered daily provider usage counters

`provider_usage_daily` stores aggregate numeric counters per `(instance_id, day)`
in UTC (`requests`, `errors`, `rate_limited`, `auth_errors`, `fallback_used`,
`latency_sum_ms`, `latency_count`) and never stores queries, URLs, or results.

- **No foreign key:** `ZE_AUTH=none` stores instances in `provider_instances`
  while `ZE_AUTH=key` uses `enc_provider_instances`. Cleanup runs explicitly in
  `DeleteProviderInstance`, and `FlushProviderUsage` checks instance existence
  so late in-flight searches cannot create orphan rows or leak counts across
  reused `none`-mode IDs.
- **Plaintext in key mode:** counters are installation-wide operational totals
  with no profile attribution, exposed only to `/manage/api/providers` in key
  mode (and `/api/providers` in none mode), and preserved across `none`→`key`
  cutover.
- **Buffered writes & 90-day retention:** search requests only increment an
  in-memory map; a background goroutine flushes every 30 s, prunes rows older
  than 90 days on startup and daily rollover, and graceful shutdown flushes
  once after HTTP handlers drain.

## 2026-11-28: Bring-your-own providers per tab; no scrapers

Each installation chooses its own providers per tab—free APIs, paid API credits,
or a self-hosted SearXNG—rather than relying on a single fixed upstream.

- **No scrapers:** ze-search writes no scrapers of its own. Providers are
  official APIs or a SearXNG instance, and SearXNG stays a first-class provider
  rather than something to replace.
- **Fallback for paid or rate-limited providers:** put paid or tightly
  rate-limited providers behind `fallback` mode so primary providers handle
  ordinary traffic and quotas last.
- **Small, deliberate set:** add providers people actually need, keep the
  compiled-in set small, and give every adapter `testdata/` fixtures and
  settings copy explaining what leaves the server.

## 2026-11-28: First-run setup wizard, stored auth mode, no claim link on wizard installs

A fresh install is configured in the browser instead of through env vars.

- **Fresh means no database.** Setup starts only when the data directory has
  no `ze-search.db` (and no key-mode cutover artifacts). The setup file is
  written before the database exists and is the only thing that keeps setup
  open, so a database alone can never reopen it; a `setup_completed` marker in
  `store_meta` makes a stray file harmless. Don't "detect" freshness from empty
  tables: an operator who deleted every provider must not get a takeover page.
- **Link, then session.** The printed link token is single-use and lives an
  hour; opening it trades it for a 24-hour `Path=/setup` session cookie, so a
  restart to add `ZE_SECRET_KEY` doesn't break the tab, while a leaked log line
  is useless once opened. Only hashes are stored. `ze-search setup link`
  replaces both.
- **The server never generates `ZE_SECRET_KEY`.** Storing the master secret in
  the database it protects would defeat database-only disclosure. Key mode
  waits until the operator sets it and restarts.
- **Stored auth mode.** Setup records `auth_mode` in `store_meta`; an unset
  `ZE_AUTH` uses it. `ZE_AUTH` always wins, and the existing rule still refuses
  `none` on a key-mode store. Older `none` databases without a stored mode keep
  the "ZE_AUTH must be set" error rather than being guessed.
- **Owner key comes from the wizard.** Fresh installs that go through setup
  print no 15-minute claim link (the setup link already gates the install, so
  a second credential in the logs adds risk without value); the wizard
  issues the owner key through the existing recovery-claim path. CLI recovery
  is unchanged. `ZE_SKIP_SETUP=1` keeps the old start for CI and scripts.
- **`ZE_SEARXNG_URL` only prefills the wizard.** Once setup has finished it
  never seeds a provider, so skipping or deleting the prefilled SearXNG
  survives restarts.
- **Installation tabs are a disabled list** in plaintext `app_settings["tabs"]`
  (not personal, so not sealed). Web can't be turned off. Per-device hiding
  still applies on top.

## 2026-12-03: User journeys in a real browser prove behaviour; jsdom is for logic and races

Agents proved UI work with jsdom route tests that mocked the router, child
components and most of `lib/api`, so routing, the CSP boot script, cookies,
SSE and focus could break with the suite green, and each new test meant
reading thousands of lines of mock setup.

- **Journeys** (`web/e2e/*.e2e.ts`, Playwright, Chromium only) drive the real
  binary with its embedded UI, one throwaway stack per test from
  `tools/dev -bin … -json`. Written as `given`/`when`/`then` steps with role
  locators; no Cucumber layer. They run in `vp run check` and CI.
- **Vitest stays** for pure logic and for races a browser can't reproduce on
  demand (lost responses, cross-tab epochs, overlapping saves). Don't move
  those to journeys, and don't add mock-driven flow tests in jsdom.
- **Go HTTP tests stay** for the route access matrix, auth isolation, CSRF,
  redaction and provider wire formats; a browser adds nothing there.
- **Offline by construction.** The stub answers SearXNG, AI (`/v1`) and every
  `internal/fetch` request plus the hosted providers' APIs (`ZE_FETCH_STUB`,
  loopback IP only), and the browser guard fails a test on any non-loopback
  request. Dev stacks use the same stub, so browsing `vp run dev` no longer
  fetches real favicons or calls a paid API.
- No retries, no pixel-diff gate (fonts differ between Windows and Linux),
  no Firefox/WebKit. Screenshots are review evidence (`vp run shots`), not
  assertions.
