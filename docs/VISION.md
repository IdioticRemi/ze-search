# Vision

ze-search is a **private, self-hosted search front end** behind one fast,
keyboard-friendly interface. Each installation chooses its own backends per
tab—paid API credits, free APIs, or a self-hosted SearXNG—and mixes them with
fallback routing. It is designed to be a daily default search engine in any
mainstream desktop or mobile browser.

## Objectives (in priority order)

1. **UX first.** Searching must feel instant and predictable. Address-bar
   searches, back/forward, focus and scroll restoration, bangs, keyboard and
   touch all have to just work. When something fails, say what and keep the
   rest usable.
2. **Privacy by default.**
   - No query logging, no history, no telemetry unless the user opts in.
   - The browser only ever talks to ze-search: no third-party requests from the
     page. Favicons and images are proxied by the server.
   - Anything that sends data elsewhere (autocomplete, AI, bangs, provider APIs)
     is explicit and documented in the UI.
3. **Taste.** Restrained, typographic, fast. Identity comes from type, spacing,
   alignment and a single accent colour, not from decoration. See
   [DESIGN.md](DESIGN.md).
4. **Easy self-hosting.** One binary (or one container), one SQLite file,
   configured with a few env vars. Works standalone with hosted APIs or
   alongside a self-hosted SearXNG.
5. **Be kind to upstreams.** Cache (where provider terms allow), deduplicate,
   bound concurrency, never auto-retry upstream errors, and put paid or
   rate-limited providers behind fallback mode so your server's IP and API
   quotas stay safe.

## Where we're going

| Stage | Scope |
|-------|-------|
| ✅ MVP | SearXNG web vertical; OpenSearch + suggestions; bangs (Kagi list + custom) with autocomplete and an active-bang chip; prefs; domain blocking; favicons; provider management; themes (light/dark/black). |
| ✅ Instant answers | Browser-computed calculator, unit, time-zone and date answers, plus on-demand ECB currency conversion. |
| ✅ AI v1 | Grounded answers from any OpenAI-compatible API: Kagi-style `?` trigger, Ask AI, `!ai`, streamed with citations, model discovery, API key encrypted with `ZE_SECRET_KEY`. |
| ✅ AI follow-ups | Up to five follow-up questions on an answer, grounded on the same results; the thread lives only in the browser's memory. |
| ✅ Go deeper | Opt-in: on request, the server reads the top 3 result pages through `internal/fetch` and answers from relevant passages. |
| ✅ Images | SearXNG images vertical: Web · Images tabs, justified grid with "Show more", URL-driven viewer (keyboard, swipe, Back closes), signed image proxy through `internal/fetch`. |
| ✅ Site rules | Pin, raise, lower or block sites; user reputation tags, opt-in bundled lists and per-article paywall checks; page-local ranking with Undo. |
| ✅ Maps | Text places, home area, opening-hours filter and hand-off (or local QR) to a maps app; no drawn map or geolocation. |
| ✅ News | SearXNG news vertical with publisher, age, time filters and other-coverage lookup. |
| ✅ Videos | SearXNG video rows, proxied thumbnails, explicit batches; no embeds. |
| ✅ Lenses | Saved, editable sets of sites; scoped Web and Images searches and AI grounding. |
| ✅ Private profiles | `ZE_AUTH=key` multi-user mode: one 32-byte account key per profile, encrypted settings, separate `/manage` installation management, fragment `/access` bootstrap, staged upgrade and container CLI. |
| ✅ Multi-provider | Brave Search, Mojeek and Marginalia web providers alongside SearXNG; `always` and `fallback` routing, cooldowns, source attribution and daily usage counters. |
| Next | **Vertical providers:** provider coverage for every tab, starting with Brave News, Videos and Images (#70), then candidates such as YouTube Data API and SepiaSearch for Videos, and Geoapify for Maps. |
| Next | **Onboarding:** first-run setup in the browser (#71). |
| Next | **Docs:** user-oriented README and install guide (#69). |
| Later | Rich provider integrations with their own result kinds and renderers: Spotify (track/album, OAuth per user), Crunchyroll (series) and similar. |
| Later | Auth modes `password` and `proxy`; opt-in local history; declarative YAML provider config. |

## Non-goals

- Becoming a crawler or index. We aggregate providers.
- Tracking, ads, analytics, "personalization" built on behaviour.
- Runtime plugins or dynamic code loading. Providers are compiled in.
- Heavy client frameworks or visual flourish that slows down the results page.
- AI on every search. AI only runs when asked: a question ending in `?`, Ask AI, or `!ai`.
