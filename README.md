<img src="assets/icon.svg" width="64" height="64" alt="">

# ze-search

A private, self-hosted search aggregator with a fast, keyboard-friendly UI.
It queries a [SearXNG](https://docs.searxng.org/) instance today and is built
for more providers (YouTube, Spotify, Crunchyroll…) and OpenAI-compatible
AI summaries later.

It ships as a **single Go binary** with the web UI embedded.

- No query logging and no telemetry. Request logs never contain search terms.
- No third-party requests from your browser: site icons are fetched and cached by the server.
- Bangs (`!w`, `!yt`, `!gh`…) redirect instantly. OpenSearch and suggestions work in browser address bars.
- Domain blocking, light/dark/black (OLED)/system themes, compact density, `/` and `j`/`k` keyboard navigation.

## Run

```sh
ZE_AUTH=none \
ZE_SEARXNG_URL=http://localhost:8888 \
ZE_PUBLIC_URL=http://localhost:8080 \
./bin/ze-search
```

This stores providers in `./data` (`ZE_DATA_DIR`) on first start; afterwards the database is the source of truth. For local development or testing, use the throwaway-database command under [Develop](#develop) instead.

| Variable                      | Default                 | Meaning                                                                                                          |
| ----------------------------- | ----------------------- | ---------------------------------------------------------------------------------------------------------------- |
| `ZE_AUTH`                     | _(required)_            | `key` (multi-user private profiles, encrypted settings) or `none` (single-owner trusted network).                |
| `ZE_PUBLIC_URL`               | `http://localhost:8080` | External canonical origin (`https://…` required in `key` mode). Used in OpenSearch and claim/invite links.       |
| `ZE_LISTEN`                   | `:8080`                 | Listen address.                                                                                                  |
| `ZE_DATA_DIR`                 | `./data`                | SQLite database location. Back up `ze-search.db` (and `ZE_SECRET_KEY` separately in `key` mode).                 |
| `ZE_SEARXNG_URL`              |                         | Seeds the first SearXNG provider on an empty database.                                                           |
| `ZE_SECRET_KEY`               |                         | Master secret (`openssl rand -base64 32`). Required (≥32 high-entropy chars) in `key` mode; seals keys & prefs.  |
| `ZE_LEGACY_SECRET_KEY`        |                         | Optional pre-upgrade secret used once during `none` → `key` cutover when transitioning from a shorter/old key.   |
| `ZE_ALLOW_INSECURE_HTTP`      | `false`                 | Loopback-only development exception allowing `http://localhost` or `http://127.0.0.1` in `key` mode.             |
| `ZE_SUPPRESS_BOOTSTRAP_CLAIM` | `false`                 | In `key` mode, skip printing the initial 15-minute owner claim link to stdout (use CLI recovery instead).        |
| `ZE_TRUSTED_PROXIES`          |                         | Comma-separated reverse-proxy CIDRs trusted for `X-Forwarded-For` per-client auth rate limiting (and future `proxy` auth mode). |

Optional reputation lists (off by default):

- Derived from [Wikipedia: Reliable sources/Perennial sources](https://en.wikipedia.org/wiki/Wikipedia:Reliable_sources/Perennial_sources) by Wikipedia contributors, CC BY-SA 4.0. The derived data file is under the same licence (`internal/reputation/data/LICENSE.wikipedia-rsp`).
- Site list of [Bypass Paywalls Clean](https://gitflic.ru/project/magnolia1234/bypass-paywalls-chrome-clean) by magnolia1234, MIT licensed (`internal/reputation/data/LICENSE.bpc-paywalls`).

SearXNG must have the `json` format enabled (`search.formats` in `settings.yml`).
ze-search caches results for 10 minutes, deduplicates identical in-flight
requests, limits concurrency to 4, and never retries upstream errors.

### Docker

Images are published to `ghcr.io/idioticremi/ze-search` (linux/amd64) by CI after every green build on `main` (`latest`, `sha-xxxxxxx`) and for version tags (`v1.2.3` → `1.2.3`, `1.2`). See [`deploy/compose.yaml`](deploy/compose.yaml) for a compose example next to SearXNG.

- Data lives in `/data` (`ze-search.db`). The container runs as uid 65532, so chown bind mounts to `65532:65532`.
- Container health check: `/ze-search healthcheck`. Version: `/ze-search version`.
- Multi-user profile & management CLI (`ZE_AUTH=key`): `/ze-search accounts <list|invite|recover <profile-id>>` and `/ze-search management <take-key|rotate-key>`. See [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) for the full Docker upgrade, management pickup, recovery and backup/restore walkthrough.
- GHCR creates packages as **private**. After the first publish, set it to Public once (GitHub → Packages → ze-search → Package settings → Change visibility). Otherwise anonymous pulls fail.

### Use it as your default search engine

Open **Settings → Browser setup** in the app. It shows the search URL
(`/search?q=%s`), the suggestions URL (`/suggest?q=%s`), and steps for
Chromium-based browsers (Helium) and Firefox-based ones (Waterfox).

## Develop

You need [Go](https://go.dev/dl/) and [Vite+](https://viteplus.dev) (`vp`, which manages Node and pnpm).

```sh
vp install                                                              # JS dependencies
ZE_AUTH=none ZE_SEARXNG_URL= ZE_DATA_DIR=$(mktemp -d) vp run dev:server # API on :8080 (no search provider; set ZE_SEARXNG_URL=http://127.0.0.1:<port> for a local stub)
vp run dev:web                                                          # UI with HMR on :5173 (proxies to :8080)

vp run gen      # regenerate web/src/gen/api.ts from internal/api (Go → TS types)
vp run check    # codegen drift, gofmt, vet, staticcheck, Go tests, web fmt/lint/typecheck
vp run build    # types → web → bin/ze-search (frontend embedded)
```

Never point local development, manual checks or tests at the live `search.exor.be` instance (it runs behind the owner's home IP); always use a fresh `ZE_DATA_DIR` and a local stub or fixtures (see [AGENTS.md](AGENTS.md)).

### Docs

- [AGENTS.md](AGENTS.md): conventions, invariants and checklists for contributors (human or AI)
- [docs/VISION.md](docs/VISION.md): goals, roadmap, non-goals
- [docs/DESIGN.md](docs/DESIGN.md): design philosophy and tokens
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md): how it fits together
- [docs/DECISIONS.md](docs/DECISIONS.md): decision log
- [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md): `ZE_AUTH=key` deployment, Docker upgrade, recovery and backup/restore guide

Bang data: [Kagi bangs](https://github.com/kagisearch/bangs), MIT licensed (`internal/bangs/data/LICENSE.kagi-bangs`).
