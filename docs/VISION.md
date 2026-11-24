# Vision

ze-search is a **private, self-hosted search front-end** that aggregates
providers behind one fast, beautiful, keyboard-friendly interface. It is the
owner's default search engine on every device (Helium on desktop, Waterfox on
Android; any mainstream browser should work).

## Objectives (in priority order)

1. **UX first.** Searching must feel instant and predictable. Address-bar
   searches, back/forward, focus and scroll restoration, bangs, keyboard and
   touch all have to just work. When something fails, say what and keep the
   rest usable.
2. **Privacy by default.**
   - No query logging, no history, no telemetry unless the owner opts in.
   - The browser only ever talks to ze-search: no third-party requests from the
     page. Favicons and images are proxied by the server.
   - Anything that sends data elsewhere (autocomplete, AI, bangs) is explicit
     and documented in the UI.
3. **Taste.** Restrained, typographic, fast. Identity comes from type, spacing,
   alignment and a single accent colour, not from decoration. See
   [DESIGN.md](DESIGN.md).
4. **Easy self-hosting.** One binary (or one container), one SQLite file,
   configured with a few env vars. It works on a home server next to SearXNG.
5. **Be kind to upstreams.** Cache, deduplicate, bound concurrency, never
   auto-retry upstream errors. The owner's home IP must not get rate-limited.

## Where we're going

| Stage | Scope |
|-------|-------|
| ✅ MVP | SearXNG web vertical; OpenSearch + suggestions; bangs (Kagi list + custom) with autocomplete and an active-bang chip; prefs; domain blocking; favicons; provider management; themes (light/dark/black). |
| ✅ AI v1 | Grounded answers from any OpenAI-compatible API: Kagi-style `?` trigger, Ask AI, `!ai`, streamed with citations, model discovery, API key encrypted with `ZE_SECRET_KEY`. |
| ✅ AI follow-ups | Up to five follow-up questions on an answer, grounded on the same results; the thread lives only in the browser's memory. |
| ✅ Go deeper | Opt-in: on request, the server reads the top 3 result pages through `internal/fetch` and answers from relevant passages. |
| ✅ Images | SearXNG images vertical: Web · Images tabs, justified grid with "Show more", URL-driven viewer (keyboard, swipe, Back closes), signed image proxy through `internal/fetch`. |
| ✅ Site rules | Pin, raise, lower or block sites; owner reputation tags with configurable effects; page-local ranking with Undo. |
| ✅ Maps | Text places, common opening hours and hand-off to a maps app; no drawn map or geolocation. |
| ✅ News | SearXNG news vertical with publisher, age and time filters. |
| ✅ Videos | SearXNG video rows, proxied thumbnails, explicit batches; no embeds. |
| ✅ Lenses | Saved, editable sets of sites; scoped Web and Images searches and AI grounding. |
| ✅ Private profiles | `ZE_AUTH=key` multi-user mode: one 32-byte account key per profile, encrypted settings, separate `/manage` installation management, fragment `/access` bootstrap, staged owner upgrade and container CLI. |
| Later | Rich provider integrations with their own result kinds and renderers: YouTube (video), Spotify (track/album, OAuth per user), Crunchyroll (series). |
| Later | Auth modes `password` and `proxy`; opt-in local history; declarative YAML provider config. |

## Non-goals

- Becoming a crawler or index. We aggregate providers.
- Tracking, ads, analytics, "personalization" built on behaviour.
- Runtime plugins or dynamic code loading. Providers are compiled in.
- Heavy client frameworks or visual flourish that slows down the results page.
- AI on every search. AI only runs when asked: a question ending in `?`, Ask AI, or `!ai`.

## Deployment assumptions (current)

- Runs on the owner's home server, reachable over **Tailscale** (`ZE_AUTH=none`).
- SearXNG is self-hosted at `https://search.exor.be` with its limiter and bot
  detection disabled. Our caching and concurrency limits are what keep its IP
  safe; running, contributing and testing must not target it (see `AGENTS.md`).
- `search.exor.be` currently points at SearXNG; ze-search's public URL is TBD.
