# Install and Operations Guide

This guide walks you through installing ze-search for the first time, choosing an authentication mode, configuring search providers and HTTPS, setting it as your browser's default search engine, and handling backups, recovery, and upgrades.

## 1. Requirements

- **Runtime:** Docker (`linux/amd64` images are published to `ghcr.io/idioticremi/ze-search`), or [Go](https://go.dev/dl/) 1.27+ and [Vite+](https://viteplus.dev) (`vp`) if you want to build and run the single binary directly.
- **At least one search provider:** A self-hosted [SearXNG](https://docs.searxng.org/) instance (with `json` enabled in `search.formats`), or an API key for Brave Search or Mojeek, or Marginalia (which also works with its rate-limited shared public key).
- **For `ZE_AUTH=key` mode:** A reverse proxy terminating HTTPS/TLS (such as Caddy, nginx, or Traefik) and a generated `ZE_SECRET_KEY` master secret.

---

## 2. Choose an authentication mode

Set `ZE_AUTH` to `none` or `key`, or leave it unset and choose in the [first-run setup wizard](#first-run-the-setup-wizard), which stores the choice in the database.

| Mode | Best for | What you get |
| --- | --- | --- |
| `ZE_AUTH=none` | A single user on a private network (LAN, VPN, or localhost) | No sign-in screen. One shared profile. Providers and AI settings appear directly inside `/settings`. `ZE_SECRET_KEY` is optional unless you store provider or AI API keys or use alerts (watched searches are only stored encrypted). |
| `ZE_AUTH=key` | Public HTTPS deployments or sharing one server with family/friends | Multi-user private profiles with one 43-character account key per person. Personal settings and credentials are encrypted at rest. Shared providers and AI config live behind a separate `/manage` login. Requires HTTPS and a high-entropy `ZE_SECRET_KEY`. |

> **Important:** Converting a data directory to `ZE_AUTH=key` is one-way. Once initialized or upgraded to `key` mode, ze-search refuses to open that directory in `ZE_AUTH=none` mode.

### Privacy promise and boundaries

In `ZE_AUTH=key` mode, ze-search protects against:

- **Another user** reading or modifying your profile, settings, bangs, lenses, site rules, tags, caches, or AI streams.
- **Database-only disclosure** (`ze-search.db` without `ZE_SECRET_KEY`): personal settings, home coordinates, domain rules, tags, dismissals, custom bangs, lenses, watched search queries with their seen links and found alerts, provider URLs/config/secrets, AI endpoint/model/key, the translation service address, and the image-signing key are encrypted before SQLite receives them. Credentials are stored only as domain-separated keyed HMAC verifiers.

Understand what remains outside server-side storage encryption:

- While running, the server decrypts your settings to process searches. Anyone controlling the running container/process or holding **both** the database and `ZE_SECRET_KEY` can access them.
- Configured search providers and AI providers see whatever queries, snippets, or pages are sent to them.
- Browser search-engine sync, browser extensions, a compromised device, and copies of a private setup link are outside the server's control.
- ze-search keeps its no-query-history policy: search terms are never logged, and the server never persists searches you run (opt-in Search history stays in the browser). The only server-stored queries are watches a user explicitly created from a results page (encrypted as above, deleted with the watch or the profile); they are never inferred from searches.

#### Pages your server downloads for Peek

**Peek** (Settings → Search → **Peek at results**) shows a Web or News result's text without opening the site. It is on by default in `ZE_AUTH=none` mode and off by default for new and existing profiles in `ZE_AUTH=key` mode. An owner converted from `none` to `key` mode keeps their setting, so Peek stays on for them unless they turned it off.

- One press downloads that result's page at most once (`https` on port 443, public addresses only, at most 2 redirects, 1.5 MiB and 4 seconds). Peeking again while the text is cached downloads nothing. Nothing is downloaded on hover, focus or `j`/`k`, and nothing is retried automatically. The site sees the server's IP address and the ze-search user agent, never the visitor's cookies or browser.
- The server only accepts addresses it signed for the same profile when it returned search results, so Peek can't be used as an open proxy. The signing key is regenerated on restart; result pages left open across a restart need a reload before peeking.
- The server reads at most two pages at once, and in `ZE_AUTH=key` mode one per profile.
- Peek doesn't work around paywalls or consent walls: it sends no cookies or special headers, and it doesn't show an article whose publisher marks it as restricted.
- Page text is cached in memory for up to 30 minutes, separately per profile. Addresses and page text are never written to SQLite or logs.

#### What Open-Meteo sees for the weather card

**Weather for your home area** (Settings → Search) is off by default in both modes. While it is off, the server never contacts Open-Meteo.

- When a profile that turned it on searches for the weather, the server requests a forecast from [Open-Meteo](https://open-meteo.com/) (`api.open-meteo.com`) for the home area, rounded to 0.1 degrees (about 11 km north to south). The search, the area's name, the profile and the country are not sent. Open-Meteo sees the server's IP address, and says that its web server logs can contain coordinates and are deleted after 90 days.
- Forecasts are cached in memory for 30 minutes, separately per profile. Forecasts and the rounded coordinates are never written to SQLite or logs. After a failure, the server waits 2 minutes before it asks again.
- Open-Meteo's free service is for [non-commercial use](https://open-meteo.com/en/terms) only, below 10,000 calls a day. An installation that is used commercially needs a paid Open-Meteo plan, which ze-search doesn't support yet: leave the setting off there.

#### What remains visible in SQLite metadata

Only operational metadata needed to run the database stays unencrypted:

- `store_meta` (auth mode, crypto version, master-key sentinel ciphertext, initial owner handle)
- Non-secret `profile_id` handles (`prf_…`), internal integer IDs, creation/update timestamps, and session/claim expiry timestamps
- Keyed HMAC verifiers for active keys, sessions, and pending claims (unusable without `ZE_SECRET_KEY`)
- Provider row metadata (`id`, `type`, `enabled`, `position`) — provider names, URLs, configs, and secrets are encrypted
- Alert scheduling metadata: how many watches and alerts a profile has, whether each watch is paused, its last/next check times, last status (ok, partial, failed, unavailable) and failure count, and when each alert was found and read — never the query, vertical, or links
- Aggregate daily provider usage counters (request/error counts and latency totals — never queries or URLs)
- Public ECB currency reference rate snapshot (`app_settings["rates"]`) and embedded public bangs/reputation lists
- Which search tabs are turned off for the installation (`app_settings["tabs"]`), and first-run setup progress until setup finishes

Visited favicon hosts are **never** written to SQLite in `ZE_AUTH=key` mode; favicons use a bounded in-memory transient cache and the legacy `favicons` table is excluded during upgrade.

---

## 3. Install with Docker Compose

Images are published to `ghcr.io/idioticremi/ze-search` (`linux/amd64`) after every green build on `main` (`latest`, `sha-xxxxxxx`) and for version tags (`v1.2.3` → `1.2.3`, `1.2`).

Key container details:

- Data lives in `/data` (`ze-search.db`). The container runs as distroless `nonroot` (UID `65532`, GID `65532`). Named volumes inherit ownership automatically; if you use a host bind mount, run `chown -R 65532:65532 <dir>` first.
- Built-in health check command: `/ze-search healthcheck`.
- Print the image version: `docker run --rm ghcr.io/idioticremi/ze-search:latest version`.

### Option A: Alongside SearXNG

SearXNG must have the `json` format enabled under `search.formats` in its `settings.yml`:

```yaml
search:
  formats:
    - html
    - json
```

For `ZE_AUTH=key` mode, first generate a high-entropy master secret and store it safely in a password manager (never inside the `/data` volume):

```sh
openssl rand -base64 32
```

Put it in a `.env` file beside your `compose.yaml` (`ZE_SECRET_KEY=<generated-value>`), then create `compose.yaml` (see also [`deploy/compose.yaml`](../deploy/compose.yaml)):

```yaml
services:
  ze-search:
    image: ghcr.io/idioticremi/ze-search:latest
    restart: unless-stopped
    environment:
      ZE_AUTH: key
      ZE_PUBLIC_URL: https://search.example.com
      ZE_SEARXNG_URL: http://searxng:8080
      ZE_SECRET_KEY: ${ZE_SECRET_KEY}
      # Set to your reverse proxy's CIDR(s) so auth rate limiting uses per-client IPs
      # (e.g. your Docker bridge subnet like 172.16.0.0/12 for a containerized proxy,
      # or 127.0.0.1/32,::1/128 when reverse-proxying over loopback):
      ZE_TRUSTED_PROXIES: 127.0.0.1/32,::1/128
      # Optional: suppress printing the 15-minute owner claim link to container stdout:
      # ZE_SUPPRESS_BOOTSTRAP_CLAIM: "1"
    volumes:
      - ze-data:/data
    ports:
      - "127.0.0.1:8080:8080"
    depends_on:
      - searxng

  searxng:
    image: searxng/searxng:latest
    restart: unless-stopped
    volumes:
      - ./searxng:/etc/searxng

volumes:
  ze-data:
```

> On a fresh data directory, `ZE_SEARXNG_URL` prefills the first provider in the setup wizard (with `ZE_SKIP_SETUP=1` it seeds it directly). Afterwards SQLite is the source of truth—edit or add providers in the web UI.

Start the stack:

```sh
docker compose up -d
```

### Option B: Without SearXNG (standalone)

You do not need SearXNG to run ze-search. If you plan to use Brave Search, Mojeek, Marginalia, or a SearXNG instance hosted elsewhere, omit the `searxng` service, `depends_on`, and `ZE_SEARXNG_URL`:

```yaml
services:
  ze-search:
    image: ghcr.io/idioticremi/ze-search:latest
    restart: unless-stopped
    environment:
      ZE_AUTH: key
      ZE_PUBLIC_URL: https://search.example.com
      ZE_SECRET_KEY: ${ZE_SECRET_KEY}
      ZE_TRUSTED_PROXIES: 127.0.0.1/32,::1/128
    volumes:
      - ze-data:/data
    ports:
      - "127.0.0.1:8080:8080"

volumes:
  ze-data:
```

After starting the container, open the one-time setup link from its logs (`docker compose logs ze-search`) and follow the [setup wizard](#first-run-the-setup-wizard).

> If you are running in `ZE_AUTH=none` mode on a trusted network, change `ZE_AUTH` to `none` and `ZE_PUBLIC_URL` to your server's URL (for example `http://localhost:8080`). Keep `ZE_SECRET_KEY` set if you want to store API keys for Brave, Mojeek, Marginalia, or an AI provider.

### First run: the setup wizard

A brand-new data directory starts in **setup mode**. The server prints a one-time link to stdout (never to the structured log):

```text
ze-search needs to be set up. Open this one-time link in your browser
  https://search.example.com/setup#t=<token>
```

- The link opens once and expires after an hour. Opening it gives that browser a setup session (24 hours, survives restarts). `ze-search setup link` (`docker compose exec -T ze-search /ze-search setup link`) prints a new link and ends any earlier link or session.
- Until setup finishes, every page redirects to `/setup` and the APIs answer `503`. `/healthz` keeps working.
- The wizard walks through: access mode (skipped when `ZE_AUTH` is set), your profile (key mode), providers (`ZE_SEARXNG_URL` is prefilled), search tabs, optional AI answers, and browser setup.
- **Access mode:** choosing **Private profiles** needs `ZE_SECRET_KEY` and an https `ZE_PUBLIC_URL` in the environment first; the wizard shows what to set and never generates the secret itself. Set them and restart: if only the secret was missing, continue in the same tab; a new `ZE_PUBLIC_URL` prints a new setup link to open instead. The chosen mode is stored in the database, so later starts don't need `ZE_AUTH`. When `ZE_AUTH` is set it always wins, and a stored `key` is never downgraded to `none`.
- **Profile (key mode):** the wizard issues your account key and signs you in, so fresh installs going through setup print **no** 15-minute owner claim link. CLI recovery (`accounts recover`) is unchanged. The management key is still picked up with `management take-key`.
- Finishing setup closes it for good: `/setup` redirects home and its API answers `404`. Change things afterwards in Settings (`none`) or `/manage` (`key`).
- Existing data directories never enter setup. Restoring a backup into a directory where setup has already started? Delete `ze-search.setup` as well, or the wizard opens on the restored data. For scripted installs or CI, `ZE_SKIP_SETUP=1` (with `ZE_AUTH` set) starts a fresh directory exactly as before, including the claim link below.

---

## 4. Run the binary directly

ze-search compiles to a single binary with the web frontend embedded.

Build it from source with Go 1.27+ and Vite+ (`vp`):

```sh
vp install
vp run build
```

This writes `./bin/ze-search`. Run it with your environment variables:

```sh
ZE_AUTH=none \
ZE_PUBLIC_URL=http://localhost:8080 \
ZE_SEARXNG_URL=http://localhost:8888 \
ZE_DATA_DIR=./data \
./bin/ze-search
```

For `ZE_AUTH=key` mode, pass `ZE_AUTH=key`, your canonical `https://` `ZE_PUBLIC_URL`, `ZE_SECRET_KEY`, and `ZE_TRUSTED_PROXIES` (matching your reverse proxy).

Useful subcommands (reading configuration from the same `ZE_*` environment variables):

```sh
./bin/ze-search version
./bin/ze-search healthcheck
./bin/ze-search accounts list
./bin/ze-search accounts invite
./bin/ze-search accounts recover <profile-id>
./bin/ze-search management take-key
./bin/ze-search management rotate-key
```

---

## 5. Reverse proxy and TLS

In `ZE_AUTH=key` mode, ze-search requires HTTPS (and even in `none` mode, TLS is recommended whenever traffic crosses a network you don't fully control).

1. **Set `ZE_PUBLIC_URL` to your exact bare origin:** Use `https://search.example.com` with no path, query string, fragment, credentials, or trailing slash. ASCII (punycode) hostnames are required so browser `Origin` checks match.
2. **Terminate TLS at your reverse proxy:** Point Caddy, nginx, Traefik, or your preferred proxy at `127.0.0.1:8080` (or `ze-search:8080` on a shared Docker network).
3. **Set `ZE_TRUSTED_PROXIES`:** List the proxy's IP/CIDR (for example `127.0.0.1/32,::1/128` for a host proxy or `172.16.0.0/12` for a containerized proxy) so authentication rate limiting reads the real client IP from `X-Forwarded-For` instead of putting every user in one shared bucket.
4. **Do not redirect `/access`:** Never configure HTTP redirects (`301`/`302`/`307`/`308`) on your canonical `https://<origin>/access` URL (such as adding/removing `www.` or a trailing slash). Browsers can carry `#fragment` credentials across redirects.
5. **Loopback development exception only:** For local testing on `localhost`, `127.0.0.1`, or `::1` without TLS in `key` mode, set `ZE_ALLOW_INSECURE_HTTP=1` together with an `http://127.0.0.1:<port>` or `http://localhost:<port>` `ZE_PUBLIC_URL`. In this mode `ZE_LISTEN` defaults to `127.0.0.1:8080` and refuses non-loopback bind addresses. Non-loopback HTTP origins are always rejected in `key` mode.

Minimal Caddy example:

```caddyfile
search.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

---

## Environment variables

This is the complete reference for all deployment environment variables (`internal/config/config.go`).

| Variable | Default | Description |
| --- | --- | --- |
| `ZE_AUTH` | *(chosen in setup)* | Authentication mode: `key` (multi-user private profiles, encrypted settings) or `none` (single owner on a trusted network). Wins over the mode stored by first-run setup. |
| `ZE_PUBLIC_URL` | `http://localhost:8080` (`none` mode only) | External canonical origin. Required in `key` mode and must be a bare `https://` origin (no path, query, fragment, or trailing slash). Used in OpenSearch and claim/invite/recovery links. |
| `ZE_LISTEN` | `:8080` (`127.0.0.1:8080` when `ZE_ALLOW_INSECURE_HTTP=1` in `key` mode) | TCP address the HTTP server binds to. |
| `ZE_DATA_DIR` | `./data` (`/data` in Docker) | Directory holding `ze-search.db`. Back up `ze-search.db` (and `ZE_SECRET_KEY` separately). |
| `ZE_SEARXNG_URL` | *(empty)* | Prefills the first SearXNG provider in first-run setup. With `ZE_SKIP_SETUP`, or on databases created before the wizard, it seeds that provider on an empty database instead. |
| `ZE_SKIP_SETUP` | `false` | Start a fresh data directory without the setup wizard (scripted installs, CI). Needs `ZE_AUTH`. |
| `ZE_SECRET_KEY` | *(empty)* | Master encryption secret (`openssl rand -base64 32`). Required (≥32 high-entropy characters) in `key` mode; seals keys and all encrypted profile/install data. Optional in `none` mode, but required there to store provider or AI API keys. |
| `ZE_LEGACY_SECRET_KEY` | *(empty)* | Optional pre-upgrade secret (≥16 characters) used once during a `none` → `key` cutover when transitioning from a shorter or older `ZE_SECRET_KEY`. Remove after verifying the upgrade. |
| `ZE_ALLOW_INSECURE_HTTP` | `false` | Loopback-only development exception allowing `http://localhost`, `http://127.0.0.1`, or `http://[::1]` in `key` mode (`1`/`true`/`yes`/`on`). |
| `ZE_SUPPRESS_BOOTSTRAP_CLAIM` | `false` | In `key` mode, skip printing the initial 15-minute owner claim link to stdout on first initialization (issue a recovery link via CLI instead). |
| `ZE_TRUSTED_PROXIES` | *(empty)* | Comma- or space-separated reverse-proxy CIDRs trusted for `X-Forwarded-For` per-client auth rate limiting. |

---

## 6. First start, owner claim, and profile management (`ZE_AUTH=key`)

If you chose `ZE_AUTH=none`, skip ahead to [Adding search providers](#7-adding-search-providers-and-optional-ai-answers). If you went through the setup wizard, it already issued your account key: skip to [Pick up the installation management key](#pick-up-the-installation-management-key).

In `ZE_AUTH=key` mode, `ZE_SECRET_KEY` is validated before ze-search binds its port, seeds providers, or modifies data—missing, weak, or mismatched keys fail closed immediately.

### Claim the owner profile

Inspect container stdout once after first initialization:

```sh
docker compose logs ze-search
```

On first initialization only (never on ordinary restarts, and not when a fresh install goes through [first-run setup](#first-run-the-setup-wizard)), ze-search prints:

- Your non-secret **Owner profile ID** (`prf_…`)
- A **single-use, 15-minute owner claim link**: `https://search.example.com/claim#t=<token>`

> **Security note:** Anyone who can read container logs before the link is redeemed or expires can claim your personal search profile during that 15-minute window. The claim grants **only** personal profile access—it conveys no installation management privileges and cannot retrieve the management key. To avoid printing any claim link to logs, set `ZE_SUPPRESS_BOOTSTRAP_CLAIM=1` and use `accounts recover <profile-id>` in your terminal instead.

1. Open the `/claim#t=…` link in your browser. Loading the page validates the link without consuming it.
2. Click **Claim profile** to redeem the link.
3. Copy and save your **43-character permanent account key** and **Profile ID** in your password manager right away.

If the 15-minute link expires or you missed it, issue a fresh one in your terminal:

```sh
docker compose exec -T ze-search /ze-search accounts list
docker compose exec -T ze-search /ze-search accounts recover <profile-id>
```

### Pick up the installation management key

The installation management key is **never** printed to startup logs. Pick it up once in your terminal:

```sh
docker compose exec -T ze-search /ze-search management take-key
```

Store this 43-character key separately from your daily search account key. It grants access **only** to `https://search.example.com/manage` (shared search providers and shared AI service configuration) and cannot search, list profiles, read personal settings, invite users, or recover profiles.

If pickup output is lost or interrupted, issue a replacement immediately (this atomically revokes the previous management key and all active `/manage` sessions while leaving user profiles untouched):

```sh
docker compose exec -T ze-search /ze-search management rotate-key
```

### Invite another person or sign in on another device

Create a 24-hour, one-use member invitation:

```sh
docker compose exec -T ze-search /ze-search accounts invite
```

Send the printed `https://search.example.com/invite#t=<token>` link to the new user. When they confirm **Create private profile**:

- They receive their own 43-character permanent account key and non-secret Profile ID.
- Their profile starts with **neutral defaults**: no inherited home area, bangs, lenses, rules, tags, or reputation lists, and optional outbound features (autocomplete suggestions, automatic AI answers, local places, ECB currency rates, weather, article paywall checks, Peek) start **off** until they turn them on after reading the privacy note in Settings.
- To sign in on a second device, paste the account key at `https://search.example.com/` or open the personal setup link `https://search.example.com/access#k=<account-key>`.

### Personal Settings (`/settings`) vs Installation Management (`/manage`)

- **Personal Settings (`/settings`):** Account (Profile ID, sign out, replace key, delete profile), Appearance (device-local), Search preferences, personal AI automatic-answer toggle (with read-only installation availability), Site rules & tags, Lenses, Custom bangs, and Browser setup. No provider URLs, AI endpoint/key settings, or provider tests appear here.
- **Installation Management (`/manage`):** Separate sign-in with the management key (`SameSite=Strict`, `Path=/manage`, fixed 15-minute session). Configure, reorder, and test search providers; configure the shared AI endpoint, API key, model, and "Go deeper" capability; set up the Japanese dictionary and the translation service.

### Separate recovery paths

| Lost credential | Recovery command | Effect |
| --- | --- | --- |
| A user's personal account key | `docker compose exec -T ze-search /ze-search accounts recover <profile-id>` | Immediately revokes the old key, all sessions, and pending claims for that profile; prints a 15-minute one-use `/recover#t=…` link. All encrypted settings stay intact. |
| Installation management key | `docker compose exec -T ze-search /ze-search management rotate-key` | Immediately revokes the old management key and all `/manage` sessions; prints the new key to your terminal. User profiles and provider config stay intact. |
| `ZE_SECRET_KEY` | Restore from your secret backup | Without `ZE_SECRET_KEY`, encrypted settings cannot be decrypted. `accounts recover` issues a new login key, **not** a new master key. |

Deleting even the last remaining user profile (**Settings → Account → Delete my profile**) does **not** remove installation management control.

---

## 7. Adding search providers (and optional AI answers)

Manage providers in **Settings → Providers** (`ZE_AUTH=none`) or **`/manage`** (`ZE_AUTH=key`).

Results from enabled providers are merged in the order shown and deduplicated by normalized URL. Each provider can run in one of two modes:

- **Always:** Queried on every search for its supported tabs.
- **Fallback:** Queried only when primary ("Always") providers fail or return no results. Paid providers (Brave Search and Mojeek) default to **Fallback** when you already have an enabled Web provider.

Each provider row also shows health status and aggregate usage counters (requests, errors, and average latency over the last 30 days—never queries or URLs).

### Supported providers

| Provider | Tabs | Cost & limits | Where to get a key | Notes |
| --- | --- | --- | --- | --- |
| **SearXNG** | Web, Images, Maps, News, Videos + autocomplete | Free (self-hosted) | Self-hosted ([docs.searxng.org](https://docs.searxng.org/)) | Enable `json` in `search.formats` in `settings.yml`. Default timeout 8 s, max concurrency 4. |
| **Nominatim** | Maps (including **Search this area**) | Free (self-hosted) | Self-hosted ([nominatim.org](https://nominatim.org/)) | Explicitly configure your own instance URL (no public geocoder is used by default). Default timeout 8 s, max concurrency 4. |
| **Brave Search** | Web, Images, News, Videos (choose per provider; each tab bills its own requests, and providers saved before tabs existed stay Web-only) | $5 per 1,000 requests, with $5/month free credit (~1,000 searches). Card required; free credit requires attribution. | [api-dashboard.search.brave.com](https://api-dashboard.search.brave.com/) | Requires `ZE_SECRET_KEY`. Brave keeps API query logs for 90 days (zero retention is Enterprise only). Results are not cached or used for AI answers to comply with Brave's terms. |
| **Mojeek** | Web | About £2 per 1,000 requests, pay as you go. Card required, no auto-charge. | [mojeek.com/services/search/web-search-api](https://www.mojeek.com/services/search/web-search-api/) | Requires `ZE_SECRET_KEY`. Independent UK index, no user tracking; API queries kept up to 90 days solely to fix faults (zero retention on custom plans). |
| **Marginalia** | Web | Free for non-commercial use. Shared public key is limited to 1 request per 5 seconds. | [about.marginalia-search.com/article/api](https://about.marginalia-search.com/article/api/) (email `contact@marginalia-search.com` for a key) | Leave the API key blank to use the shared public key (no `ZE_SECRET_KEY` needed). Small, non-commercial web index; free-key results are CC-BY-NC-SA 4.0. |

#### Topic summaries (photo and facts)

The summary card next to web results shows what your SearXNG engines return, without any extra search request. The `wikidata` engine supplies the key facts, while `wikipedia` alone may only add a photo. If the card has no photo or facts, check that both engines are enabled in your SearXNG `settings.yml`. Your server fetches the photo over HTTPS (usually from Wikimedia) and serves it from your own origin.

#### Bounded area search ("Search this area")

SearXNG's JSON `/search` API does not accept or forward bounding-box parameters on its `map` category, so SearXNG alone only supports unbounded Maps searches. To enable **Search this area** on the map, add a self-hosted **Nominatim** provider in **Settings → Providers** (or `/manage` in `ZE_AUTH=key` mode) pointing at your instance URL. ze-search never contacts a public geocoder silently, never geocodes from the browser, and never geocodes through the map tile proxy.

When **Search this area** is enabled and used, your server sends `GET /search` to your configured Nominatim instance with:

- `q` (search text; any "near me" phrase is stripped when a viewport replaces it, so your home area is not sent)
- `format=jsonv2`, `addressdetails=1`, `extratags=1`, `limit=20`
- `accept-language` (when a specific language is selected instead of `auto` or `all`)
- `viewbox=<west>,<south>,<east>,<north>` and `bounded=1` (strict bounding-box search; dateline-crossing boxes are rejected)

### Optional AI answers

In **Settings → AI answers** (`none` mode) or **`/manage`** (`key` mode):

1. Enter any OpenAI-compatible **Endpoint URL** (usually ending in `/v1`, such as OpenAI, OpenRouter, LiteLLM, or a local Ollama instance).
2. Add an **API key** if required (needs `ZE_SECRET_KEY`; keyless local endpoints like Ollama work without one).
3. Click **Find models** to verify the endpoint and pick a model, then turn on **Enable AI answers**.
4. Optionally turn on **Read pages for deeper answers** to add a **Go deeper** button that fetches up to the top 3 result pages from your server when requested.

### Optional translation

ze-search can show a translation above the results, or instead of them, using a service that you run next to it. Nothing is downloaded to the browser, and without a service ze-search uses no extra memory.

The recommended one is [MTranServer](https://github.com/xxnuo/MTranServer) (Apache-2.0) with Mozilla's Firefox translation models, which run on a CPU. With English and Japanese in both directions it used 714 MB (894 MB at its peak), and about 1.3 GB once French was in use as well. It releases that memory after a minute without use, so the first translation afterwards takes about a second longer.

1. Add the `mtranserver` service from [`deploy/compose.yaml`](../deploy/compose.yaml). It publishes no port: only containers on the same Compose network can reach it.
2. Start it, and enter `http://mtranserver:8989` in **Settings → Translation** (`none` mode) or **`/manage`** (`key` mode).
3. Click **Test**, which downloads the models for English and Japanese from Mozilla (325 MB on disk once prepared). If it takes too long, wait a minute and test again. Then turn on **Translate phrases** and save.
4. Translate once in each direction you want to use. Other languages go through English, so French to Japanese needs French to English and English to Japanese.
5. Set `MT_OFFLINE: "true"` and recreate the container. From then on it never uses the network, and languages you haven't used give an error.

Keep it on its default `fast` mode. Its other modes use Tencent's HY-MT models, which need far more memory and have a licence of their own: the one for HY-MT1.5 excludes the EU, the UK and South Korea.

Any other service with the DeepLX API works, at the address it documents (`/deeplx` is added when the address has no path). [LinguaSpark](https://github.com/LinguaSpark/server) (AGPL-3.0) runs the same models in 281 MB with English, French and Japanese, but has no versioned releases, needs its models added by hand, and garbled some short greetings and long texts when we compared them. Phrases are sent to whatever address you enter, so don't use a public one. Services that need a token aren't supported: keep them on a private network instead.

---

## 8. Browser setup

Open **Settings → Browser setup** in the app for copyable URLs pre-filled with your server's origin.

1. **Recommended (cookie-backed template, no credential in the URL):**
   - Search URL: `https://search.example.com/search?q=%s`
   - Suggestions URL (optional): `https://search.example.com/suggest?q=%s`
   - Works with both manual setup and automatic OpenSearch discovery (`/opensearch.xml`, which is always credential-free).
   - In `key` mode, address-bar suggestions work while signed in (when enabled in Search preferences) and silently return empty when signed out without contacting upstreams.

2. **Optional private keyed template (`ZE_AUTH=key` only, auto-sign-in from the address bar):**
   - Search URL: `https://search.example.com/access#k=<account-key>&q=%s`
   - Generated locally in **Settings → Browser setup** after you paste your saved account key (your session never reveals the permanent key).
   - The `#k=…` fragment stays client-side on `GET /access`, is stripped immediately with `history.replaceState`, exchanged via same-origin `POST /api/auth/access`, and redirected to `/search?q=…` so Unicode, literal `+`, `&`, and custom bangs work normally.
   - **Warning:** Treat a private template like a saved password. Anyone with a copy can sign in to your profile, and browsers may sync search engines across devices. Signing out ends that browser's session, but searching again with an installed private template signs you back in until you remove the search engine from your browser settings or replace your account key under **Settings → Account**.

### Adding ze-search in common browsers

- **Chromium-based browsers (Chrome, Brave, Edge, Helium — desktop):** Open `chrome://settings/searchEngines`, click **Add** next to *Site search*, paste the Search URL (cookie-backed or private keyed template), and choose **Make default**.
- **Firefox-based browsers (Firefox, Waterfox — desktop):** For the cookie-backed engine, visit your ze-search URL, right-click the address bar, choose **Add "ze-search"**, and select it under **Settings → Search → Default search engine**. For a private keyed template (fragments are never included in OpenSearch XML), add a custom search engine or keyword bookmark using the private URL above, then test once with a query containing `+` and `&`.
- **Firefox-based browsers (Firefox, Waterfox — Android):** Open **Settings → Search → Default search engine → Add search engine**, paste the Search URL (and optional Suggestions URL), and set it as default.

---

## 9. Backup and restore

Back up **both** the SQLite database and `ZE_SECRET_KEY` (stored separately—never inside the data volume).

### Consistent backup

Stop the container briefly so SQLite checkpoints cleanly, copy `ze-search.db` along with any `-wal` and `-shm` sidecar files (skipping cutover staging files), and start it again:

```sh
docker compose stop ze-search
VOLUME="$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Name}}{{end}}{{end}}' "$(docker compose ps -aq ze-search)")"
docker run --rm -v "${VOLUME}:/data:ro" -v "$PWD/backups:/backup" alpine \
  sh -c 'd="/backup/ze-$(date +%Y%m%d-%H%M%S)" && mkdir "$d" && cp -a /data/ze-search.db "$d/" && for s in -wal -shm; do if [ -f "/data/ze-search.db$s" ]; then cp -a "/data/ze-search.db$s" "$d/"; fi; done'
docker compose start ze-search
```

Using `mkdir` without `-p` guarantees each run writes to a fresh timestamped directory so a newer snapshot can never mix with an older snapshot's `-wal`.

### Tested restore

Verify a backup in a throwaway directory before relying on it (or before deleting pre-upgrade backups). Because the container runs as UID/GID `65532`, grant that UID ownership of the throwaway directory:

```sh
B="$PWD/backups/ze-YYYYMMDD-HHMMSS"   # snapshot directory to test
rm -rf /tmp/ze-restore-test && mkdir /tmp/ze-restore-test
cp -a "$B"/ze-search.db /tmp/ze-restore-test/
for s in -wal -shm; do if [ -f "$B/ze-search.db$s" ]; then cp -a "$B/ze-search.db$s" /tmp/ze-restore-test/; fi; done
chown -R 65532:65532 /tmp/ze-restore-test

# Option A — direct local loopback test without a TLS proxy (Linux):
docker run --rm --network host \
  -e ZE_AUTH=key \
  -e ZE_LISTEN=127.0.0.1:18080 \
  -e ZE_PUBLIC_URL=http://127.0.0.1:18080 \
  -e ZE_ALLOW_INSECURE_HTTP=1 \
  -e ZE_SECRET_KEY="$ZE_SECRET_KEY" \
  -v /tmp/ze-restore-test:/data \
  ghcr.io/idioticremi/ze-search:latest
```

Open `http://127.0.0.1:18080` and verify that you can sign in with your account key, see your preferences, lenses, rules, tags, and bangs, and sign in to `/manage` with your management key.

If you prefer testing behind an HTTPS reverse proxy instead, publish `-p 127.0.0.1:18080:8080` with `-e ZE_LISTEN=0.0.0.0:8080 -e ZE_PUBLIC_URL=https://<staging-host>`, omit `ZE_ALLOW_INSECURE_HTTP`, and forward your TLS proxy to `127.0.0.1:18080`.

---

## 10. Upgrades

### Routine updates

SQLite schema migrations run automatically on startup. Back up your data directory first, then pull and restart:

```sh
docker compose pull ze-search
docker compose up -d ze-search
```

For a direct binary install, stop ze-search, replace the binary with the newly built `./bin/ze-search`, and start it again.

### Upgrading from `ZE_AUTH=none` to `ZE_AUTH=key`

If you already run ze-search in `ZE_AUTH=none` mode and want to migrate your existing data directory to `ZE_AUTH=key`:

1. **Stop the container** so SQLite flushes its WAL cleanly and releases the data-directory lock:

   ```sh
   docker compose stop ze-search
   ```

2. **Back up the full data directory** (checking the Compose-prefixed volume name if needed with `docker volume ls`):

   ```sh
   VOLUME="$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Name}}{{end}}{{end}}' "$(docker compose ps -aq ze-search)")"
   docker run --rm -v "${VOLUME}:/data:ro" -v "$PWD/backups:/backup" alpine \
     sh -c 'd="/backup/pre-key-mode-$(date +%Y%m%d-%H%M%S)" && mkdir "$d" && cp -a /data/. "$d/"'
   ```

3. **Prepare `ZE_SECRET_KEY` (and `ZE_LEGACY_SECRET_KEY` if needed):**
   - If you had no `ZE_SECRET_KEY` before, generate one now (`openssl rand -base64 32`) and save it in your password manager.
   - If your existing `ZE_SECRET_KEY` is already ≥32 high-entropy characters, keep using it.
   - If your existing `ZE_SECRET_KEY` was shorter (16–31 characters, valid in `none` mode) or you want to rotate to a new master key during cutover: set the new strong key in `ZE_SECRET_KEY` and set the old key in `ZE_LEGACY_SECRET_KEY` for the first `ZE_AUTH=key` startup.

4. **Update `compose.yaml` and start:** Set `ZE_AUTH: key`, a canonical `https://` `ZE_PUBLIC_URL`, `ZE_SECRET_KEY`, `ZE_TRUSTED_PROXIES`, and (if applicable) `ZE_LEGACY_SECRET_KEY`, then run:

   ```sh
   docker compose up -d ze-search
   ```

5. **Claim your migrated owner profile and pick up the management key:** Follow [First start, owner claim, and profile management](#6-first-start-owner-claim-and-profile-management-ze_authkey). Your existing owner preferences, home area, site rules, tags, dismissals, lenses, and custom bangs are preserved.

6. **Verify, then clean up:** Confirm your settings and `/manage` work, test a backup/restore as shown above, and only then remove `ZE_LEGACY_SECRET_KEY` (if used) and the pre-upgrade `none`-mode backup.

> **Erasure & crash-resume note:** During cutover, ze-search holds an OS kernel advisory lock (`ze-search.data.lock`), stages a brand-new encrypted SQLite file, validates every decrypted record by value, fsyncs and atomically swaps it into place, and removes the legacy database, WAL, and temporary files (including sweeping any `ze-search-legacy-preflight-*` temp copies left by a crash during WAL/hot-journal preflight). If the process terminates mid-cutover, the kernel automatically releases the lock and the next startup safely resumes or re-stages without manual intervention. Old plaintext is removed from the active volume's application-managed files, while pre-upgrade backups, filesystem snapshots (ZFS/Btrfs/LVM), and underlying SSD wear-leveling blocks remain outside the application's control.
