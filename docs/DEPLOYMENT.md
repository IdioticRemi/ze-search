# Deployment and Upgrade Guide (`ZE_AUTH=key`)

This guide covers running ze-search in multi-user private-profile mode (`ZE_AUTH=key`), upgrading an existing single-owner (`ZE_AUTH=none`) Docker volume safely, and operating profiles, management access, backups and recovery.

## Privacy promise and boundaries

In `ZE_AUTH=key` mode, ze-search protects against:

- **Another user** reading or modifying your profile, settings, bangs, lenses, site rules, tags, caches or AI streams.
- **Database-only disclosure** (`ze-search.db` without `ZE_SECRET_KEY`): personal settings, home coordinates, domain rules, tags, dismissals, custom bangs, lenses, provider URLs/config/secrets, AI endpoint/model/key and the image-signing key are encrypted before SQLite receives them. Credentials are stored only as domain-separated keyed HMAC verifiers.

Understand what remains outside server-side storage encryption:

- While running, the server decrypts your settings to process searches. Anyone controlling the running container/process or holding **both** the database and `ZE_SECRET_KEY` can access them.
- Configured search providers (SearXNG) and AI providers see whatever queries, snippets or pages are sent to them.
- Browser search-engine sync, browser extensions, a compromised device and copies of a private setup link are outside the server's control.
- ze-search keeps its no-query-history policy: search terms are never persisted or logged.

### What remains visible in SQLite metadata

Only operational metadata needed to run the database stays unencrypted:

- `store_meta` (auth mode, crypto version, master-key sentinel ciphertext, initial owner handle)
- Non-secret `profile_id` handles (`prf_…`), internal integer IDs, creation/update timestamps and session/claim expiry timestamps
- Keyed HMAC verifiers for active keys, sessions and pending claims (unusable without `ZE_SECRET_KEY`)
- Provider row metadata (`id`, `type`, `enabled`, `position`) — provider names, URLs, configs and secrets are encrypted
- Public ECB currency reference rate snapshot (`app_settings["rates"]`) and embedded public bangs/reputation lists

Visited favicon hosts are **never** written to SQLite in `ZE_AUTH=key` mode; favicons use a bounded in-memory transient cache and the legacy `favicons` table is excluded during upgrade.

---

## Prerequisites

1. **Generate a high-entropy master secret (`ZE_SECRET_KEY`):**
   ```sh
   openssl rand -base64 32
   ```
   `ZE_AUTH=key` requires at least 32 high-entropy characters and fails closed on missing, weak or mismatched keys before binding the listener, seeding providers or modifying existing data.

2. **Back up BOTH the database and `ZE_SECRET_KEY`:**
   - Losing `ZE_SECRET_KEY` makes all encrypted settings permanently unrecoverable. Account recovery (`accounts recover`) issues a new login key for the same encrypted profile, **not** a new master key.
   - Store `ZE_SECRET_KEY` in a separate password manager or offline secret store, not inside the data volume.

3. **Canonical HTTPS public origin (`ZE_PUBLIC_URL`), TLS termination, and reverse-proxy rate limiting (`ZE_TRUSTED_PROXIES`):**
   - Set `ZE_PUBLIC_URL` to your exact bare HTTPS origin (for example `https://search.example.com`, with no path, query or trailing slash).
   - Terminate TLS at your reverse proxy (Caddy, nginx, Traefik, Tailscale Serve, etc.) and forward directly to `ze-search:8080`.
   - Set `ZE_TRUSTED_PROXIES` to the CIDR(s) of your reverse proxy (for example `127.0.0.1/32,::1/128` or your Docker proxy bridge subnet) so authentication rate limiting reads the real client IP from `X-Forwarded-For` instead of putting every user in the proxy's single bucket.
   - **Important:** Do **not** configure HTTP redirects (301/302/307/308) on the canonical `https://<origin>/access` URL (for example adding/removing a trailing slash or `www.`). Browsers can carry `#fragment` credentials across redirects.
   - **Loopback development exception only:** For local testing on `localhost`, `127.0.0.1` or `::1` without TLS, set `ZE_ALLOW_INSECURE_HTTP=1` together with an `http://127.0.0.1:<port>` or `http://localhost:<port>` `ZE_PUBLIC_URL`. Non-loopback HTTP origins are always rejected.

---

## Pre-upgrade backup (upgrading from `ZE_AUTH=none`)

Before enabling `ZE_AUTH=key` on an existing volume:

1. **Stop the running container** so SQLite flushes its WAL cleanly and releases the data-directory lock:
   ```sh
   docker compose stop ze-search
   ```
2. **Copy the full data directory** (`ze-search.db`, plus any `ze-search.db-wal` and `ze-search.db-shm` if present) using the actual Compose-created volume name (check it first with `docker compose config --volumes` / `docker volume ls`; Compose prefixes named volumes with `<project>_`, e.g. `deploy_ze-data`):
   ```sh
   VOLUME="$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Name}}{{end}}{{end}}' "$(docker compose ps -aq ze-search)")"
   docker run --rm -v "${VOLUME}:/data:ro" -v "$PWD/backups:/backup" alpine \
     sh -c 'd="/backup/pre-key-mode-$(date +%Y%m%d-%H%M%S)" && mkdir "$d" && cp -a /data/. "$d/"'
   ```
3. **Record your previous `ZE_SECRET_KEY`** if you had one set (for AI API keys).
   - If your existing `ZE_SECRET_KEY` is already >= 32 high-entropy characters, keep using it.
   - If your existing `ZE_SECRET_KEY` was shorter (16–31 characters, valid in `none` mode) or you want to transition to a new master key during upgrade: set the new strong key in `ZE_SECRET_KEY` and set the old key in `ZE_LEGACY_SECRET_KEY` for the first `ZE_AUTH=key` startup. After verifying the upgraded installation works, remove `ZE_LEGACY_SECRET_KEY` from your environment.

> **Erasure & crash-resume note:** During cutover, ze-search holds an OS kernel advisory lock (`ze-search.data.lock`), stages a brand-new encrypted SQLite file, validates every decrypted record by value, fsyncs and atomically swaps it into place, and removes the legacy database, WAL and temporary files (including sweeping any `ze-search-legacy-preflight-*` temp copies left by a crash during WAL/hot-journal preflight). If the process terminates mid-cutover, the kernel automatically releases the lock and the next startup safely resumes or re-stages without manual intervention. Old plaintext is removed from the active volume's application-managed files, while pre-upgrade backups, filesystem snapshots (ZFS/Btrfs/LVM) and underlying SSD wear-leveling blocks remain outside the application's control.

---

## Docker operator walkthrough

### 1. Configure `compose.yaml` and start in `ZE_AUTH=key`

```yaml
services:
  ze-search:
    image: ghcr.io/idioticremi/ze-search:latest
    restart: unless-stopped
    environment:
      ZE_AUTH: key
      ZE_PUBLIC_URL: https://search.example.com
      ZE_SECRET_KEY: ${ZE_SECRET_KEY}
      # Set to your reverse proxy's CIDR(s) so auth rate limiting uses per-client IPs
      # (e.g. your Docker bridge subnet like 172.16.0.0/12 for a containerized proxy,
      # or 127.0.0.1/32,::1/128 when reverse-proxying over loopback / host networking):
      # ZE_TRUSTED_PROXIES: 172.16.0.0/12
      # Optional: only needed during first cutover from a shorter/different legacy secret:
      # ZE_LEGACY_SECRET_KEY: ${ZE_LEGACY_SECRET_KEY}
      # Optional: suppress printing the 15-minute owner claim link to container stdout:
      # ZE_SUPPRESS_BOOTSTRAP_CLAIM: "1"
    volumes:
      - ze-data:/data
    ports:
      - "127.0.0.1:8080:8080"
```

Start the container:

```sh
docker compose up -d ze-search
```

Once a data directory is converted to `ZE_AUTH=key`, ze-search refuses to open it in `ZE_AUTH=none` mode.

### 2. Claim the ordinary owner profile via container logs

Inspect stdout once after the initial conversion/startup:

```sh
docker compose logs ze-search
```

On first initialization only (never on ordinary restarts), ze-search prints:

- Your non-secret **Owner profile ID** (`prf_…`)
- A **single-use, 15-minute owner claim link**: `https://search.example.com/claim#t=<token>`

> **Security note:** Anyone who can read container logs before the link is redeemed or expires can claim your personal search profile during that 15-minute window. The claim grants **only** personal profile access — it conveys no installation management privileges and cannot retrieve the management key. To avoid printing any claim link to logs, set `ZE_SUPPRESS_BOOTSTRAP_CLAIM=1` and use `accounts recover <profile-id>` in your terminal instead.

1. Open the `/claim#t=…` link in your browser. Loading the page validates the link without consuming it.
2. Click **Claim profile** to atomically redeem the link.
3. Copy and save your **43-character permanent account key** and **Profile ID** in your password manager immediately. Your existing owner prefs, home area, site rules, tags, dismissals, lenses and custom bangs are preserved.

If the 15-minute link expires or log delivery is interrupted, recover the profile in your terminal:

```sh
docker compose exec -T ze-search /ze-search accounts list
docker compose exec -T ze-search /ze-search accounts recover <profile-id>
```

### 3. Pick up the installation management key in your terminal

The installation management key is **never** printed to startup logs. Pick it up once directly in your container terminal:

```sh
docker compose exec -T ze-search /ze-search management take-key
```

Store this 43-character key separately from your daily search account key. It grants access **only** to `https://search.example.com/manage` (shared search providers and shared AI service configuration) and cannot search, list profiles, read personal settings, invite users or recover profiles.

If pickup output is lost or interrupted, immediately issue a replacement (which atomically revokes the previous management key and all active `/manage` sessions while leaving all user profiles untouched):

```sh
docker compose exec -T ze-search /ze-search management rotate-key
```

### 4. Invite a second person and set up another device

Create a 24-hour, one-use member invitation:

```sh
docker compose exec -T ze-search /ze-search accounts invite
```

Send the printed `https://search.example.com/invite#t=<token>` link to the new member. When they confirm **Create private profile**:

- They receive their own 43-character permanent account key and non-secret Profile ID.
- Their profile starts with **neutral defaults**: no inherited home area, bangs, lenses, rules, tags or reputation lists, and optional outbound features (autocomplete suggestions, automatic AI answers, local places, ECB currency rates, article paywall checks) start **off** until they turn them on after reading the data-destination copy in Settings.
- To sign in on a second device, they either paste their account key at `https://search.example.com/` or open their personal setup link `https://search.example.com/access#k=<account-key>`.

### 5. Personal Settings vs `/manage`

- **Personal Settings (`/settings`):** Account (Profile ID, sign out, replace key, delete profile), Appearance (device-local), Search preferences, personal AI automatic-answer toggle (with read-only installation availability), Site rules & tags, Lenses, Custom bangs, and Browser setup. No provider URLs, AI endpoint/key settings or provider tests appear here.
- **Installation Management (`/manage`):** Separate sign-in with the management key (`SameSite=Strict`, `Path=/manage`, fixed 15-minute session). Configure, reorder and test search providers; configure the shared AI endpoint, API key, model and "Go deeper" capability.

### 6. Separate recovery paths

| Lost credential | Recovery command | Effect |
|---|---|---|
| A user's personal account key | `docker compose exec -T ze-search /ze-search accounts recover <profile-id>` | Immediately revokes the old key, all sessions and pending claims for that profile; prints a 15-minute one-use `/recover#t=…` link. All encrypted settings stay intact. |
| Installation management key | `docker compose exec -T ze-search /ze-search management rotate-key` | Immediately revokes the old management key and all `/manage` sessions; prints the new key to your terminal. User profiles and provider config stay intact. |
| `ZE_SECRET_KEY` | Restore from your secret backup | Without `ZE_SECRET_KEY`, encrypted settings cannot be decrypted. |

Deleting even the last remaining user profile (`Settings → Account → Delete my profile`) does **not** remove installation management control.

---

## Browser search-engine setup (Helium/Chromium and Waterfox/Firefox)

Open **Settings → Browser setup** for copyable URLs.

1. **Recommended (ordinary cookie-backed template, no credential in URL):**
   - Search URL: `https://search.example.com/search?q=%s`
   - Suggestions URL (optional): `https://search.example.com/suggest?q=%s`
   - Works with both manual setup and anonymous OpenSearch discovery (`/opensearch.xml`, which is always credential-free).
   - Address-bar suggestions work while signed in (when enabled in prefs) and silently return empty when signed out without contacting upstreams.
2. **Optional private keyed template (auto sign-in from the address bar):**
   - Search URL: `https://search.example.com/access#k=<account-key>&q=%s`
   - Generated locally in **Settings → Browser setup** after you paste your saved key (your session never reveals the permanent key).
   - The `#k=…` fragment stays client-side on `GET /access`, is stripped immediately with `history.replaceState`, exchanged via same-origin `POST /api/auth/access`, and redirected to `/search?q=…` so Unicode, literal `+`, `&` and your custom bangs work normally.
   - **Browser installation paths:**
     - **Helium / Chromium / Chrome / Edge / Brave (desktop):** Add a custom search engine under `chrome://settings/searchEngines` (**Site search → Add**) with either the cookie-backed template (`https://search.example.com/search?q=%s`) or the private fragment template (`https://search.example.com/access#k=<account-key>&q=%s`). Automatic OpenSearch discovery always uses the credential-free `/search?q=%s` template.
     - **Waterfox / Firefox (desktop & Android):** Built-in OpenSearch discovery (`/opensearch.xml`) installs the credential-free cookie-backed template. For a private fragment template (`https://search.example.com/access#k=<account-key>&q=%s`), use custom search engine settings (Android **Settings → Search → Add search engine**, or desktop custom search engine / keyword bookmark where supported by your browser version; test once with a query containing `+` and `&` after installing).
   - **Warning:** Anyone with a copy of the private template can sign in to your profile, and browsers may sync search engines across devices. Signing out ends this browser's session, but searching again with a still-installed private template signs you back in until you delete the search engine in browser settings or replace your account key under **Settings → Account**.

---

## Backup and tested restore procedure

1. **Back up the database consistently (including `-wal` and `-shm` if present, without copying cutover artifacts):**
   ```sh
   docker compose stop ze-search
   VOLUME="$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Name}}{{end}}{{end}}' "$(docker compose ps -aq ze-search)")"
   docker run --rm -v "${VOLUME}:/data:ro" -v "$PWD/backups:/backup" alpine \
     sh -c 'd="/backup/ze-$(date +%Y%m%d-%H%M%S)" && mkdir "$d" && cp -a /data/ze-search.db "$d/" && for s in -wal -shm; do if [ -f "/data/ze-search.db$s" ]; then cp -a "/data/ze-search.db$s" "$d/"; fi; done'
   docker compose start ze-search
   ```
   (Keep `ZE_SECRET_KEY` backed up separately. Explicitly copying `ze-search.db`, `-wal`, and `-shm` preserves uncheckpointed frames without accidentally copying `.staging`/`.ready` files. Each run writes a new timestamped directory, and `mkdir` without `-p` refuses to reuse one, so a later snapshot can never mix with an earlier snapshot's `-wal`.)
2. **Test the restore on a throwaway directory before deleting pre-upgrade backups:**
   The container runs as distroless `nonroot` (`UID 65532`, `GID 65532`), so grant that UID write access to the throwaway restore directory:
   ```sh
   B="$PWD/backups/ze-YYYYMMDD-HHMMSS"   # the snapshot directory to test
   rm -rf /tmp/ze-restore-test && mkdir /tmp/ze-restore-test   # start empty: no sidecars from an earlier test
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
   Open `http://127.0.0.1:18080` and verify you can sign in with your account key, see your preferences, lenses, rules, tags and bangs, and sign in to `/manage` with your management key. (If you prefer to verify behind your HTTPS reverse proxy instead, publish `-p 127.0.0.1:18080:8080` with `-e ZE_LISTEN=0.0.0.0:8080 -e ZE_PUBLIC_URL=https://<staging-host>`, omit `ZE_ALLOW_INSECURE_HTTP`, and browse via your TLS proxy forwarding to `127.0.0.1:18080`.) Only after verifying the restored copy should you remove the pre-upgrade `none`-mode backup (and `ZE_LEGACY_SECRET_KEY` if used).
