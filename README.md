<img src="assets/icon.svg" width="64" height="64" alt="">

# ze-search

ze-search is a private, self-hosted search front end built to be your daily default search engine. It ships as a single Go binary with the React web UI embedded, querying the search providers you choose from your own server. You can run it for yourself on a private network, or share one installation with family and friends using isolated, encrypted profiles—without query logs, third-party browser requests, or visual clutter.

![ze-search home page in light theme](docs/screenshots/home.png)

![ze-search web search results with infobox and filter bar](docs/screenshots/results.png)

![ze-search grounded AI answer with inline citations in dark theme](docs/screenshots/ai-dark.png)

## Features

- **Five search tabs:** Search Web, Images, Maps, News, and Videos. Maps pairs an interactive OpenStreetMap view with a numbered list of places. Filter by opening hours or get directions in your preferred maps app. Hide any tab except Web per device.
- **Multiple search providers:** Query [SearXNG](https://docs.searxng.org/) (all five tabs plus autocomplete), [Brave Search](https://api-dashboard.search.brave.com/) (Web, Images, News and Videos, chosen per provider), [Mojeek](https://www.mojeek.com/services/search/web-search-api/), and [Marginalia](https://about.marginalia-search.com/article/api/) (Web). Reorder providers, set paid or backup engines to **Fallback** (queried only when primary providers fail or return no results), and check health and aggregate usage stats (today, 7-day, and 30-day counts—never queries or URLs).
- **Bangs with an interactive chip:** Includes the Kagi community bang list (`!w`, `!yt`, `!gh`, `!r`, and thousands more) plus your own custom bangs. Typing `!yt ` turns the trigger into a chip with the site's name and icon; submitting redirects immediately.
- **Lenses:** Save named sets of up to 10 domains (subdomains included) and narrow Web, Images, or News searches to just those sites. Includes one-click Forums and Docs starters.
- **Site rules, tags, and reputation lists:** Pin, raise, lower, or block domains from any result's `⋯` menu, or omit a site for the current search only. Tag sites (`Paywall`, `Consent wall`, `Unreliable`, `Trusted`) and choose whether each tag labels, lowers, hides, or raises matching results. Optionally turn on bundled offline reputation lists (Wikipedia perennial sources, Bypass Paywalls Clean) or opt-in per-article paywall checks.
- **Alerts for watched searches:** Choose **Watch** on Web or News results to have ze-search re-run that exact search once a day and put links it hasn't seen before in an in-app Alerts inbox (no email or push). The first check only records a baseline. Watches use only free, primary providers whose terms allow keeping results, never fallback or paid ones, and can be paused, checked on demand, or deleted.
- **Grounded AI answers:** Connect any OpenAI-compatible API (OpenAI, OpenRouter, Ollama, LiteLLM, etc.). Get streamed, cited answers automatically for queries ending in `?` (optional), or on demand via **Ask AI** and `!ai`, with follow-up questions and optional **Go deeper** page reading (reads up to the top 3 result pages on request).
- **Peek:** Read a Web or News result's text in a side panel (a sheet on phones) without opening the site. Press `p` or the book button; ze-search shows headings, lists, code and links as plain text, with no scripts, images or cookies.
- **Private multi-user profiles (`ZE_AUTH=key`):** Give each user an independent 43-character account key with encrypted personal settings, home area, site rules, tags, lenses, and custom bangs—kept strictly separate from installation management (`/manage`). Or run in `ZE_AUTH=none` mode for a single owner on a trusted network.
- **Instant answers, themes, and keyboard navigation:** Built-in client-side calculator, unit converter, and date/time tools (plus optional ECB currency conversion) answer as you type, and `define word` looks it up in a built-in English dictionary. Choose light, dark, black (OLED), or system themes, comfortable or compact density, press `/` to focus search, and use `j`/`k` to step through results (`p` to peek at one).
- **Japanese dictionary (optional):** Turn it on to see kanji, kana, romaji, meanings and usage above the results for searches such as `猫`, `arigatou` or `good morning in japanese`. It answers from a dictionary on your server. Hiragana can show above or below the kanji, there and in translations, and pressing a word in a translation opens its meanings and other readings.
- **Translation (optional):** `translate good morning to japanese` or `où est la gare en japonais` shows the translation instead of results (Japanese needs no spaces, and requests such as `猫を英語に翻訳` work too), from a [small service you run yourself](docs/DEPLOYMENT.md#optional-translation). The phrase goes to no search provider, suggestion source or outside translator. With an AI endpoint configured, **Polite**, **Casual** and **Explain** ask it for another version or a short explanation, only when you press them.
- **Browser default search:** Built-in OpenSearch discovery (`/opensearch.xml`) plus copyable Search (`/search?q=%s`) and Suggestions (`/suggest?q=%s`) URLs—and optional fragment-based auto-sign-in templates in `key` mode—for Chromium-based (Chrome, Brave, Edge, Helium) and Firefox-based (Firefox, Waterfox) browsers.
- **Fast and gentle on upstreams:** Caches eligible search results for 10 minutes, deduplicates identical in-flight requests, caps concurrency per provider, respects rate-limit cooldowns, and never retries upstream errors.

## Quick start

The fastest way to try ze-search is with Docker Compose alongside SearXNG.

1. Make sure your SearXNG `settings.yml` enables JSON output:

   ```yaml
   search:
     formats:
       - html
       - json
   ```

2. Save a `compose.yaml` (see [`deploy/compose.yaml`](deploy/compose.yaml) for the commented template) and run:

   ```yaml
   services:
     ze-search:
       image: ghcr.io/idioticremi/ze-search:latest
       restart: unless-stopped
       environment:
         ZE_AUTH: none
         ZE_PUBLIC_URL: http://localhost:8080
         ZE_SEARXNG_URL: http://searxng:8080
       volumes:
         - ze-data:/data
       ports:
         - "8080:8080"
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

   ```sh
   docker compose up -d
   ```

3. Open the one-time setup link from `docker compose logs ze-search`. The wizard walks through providers (SearXNG is prefilled), search tabs, optional AI answers and browser setup. Lost the link? Run `docker compose exec -T ze-search /ze-search setup link`.

For multi-user private profiles (`ZE_AUTH=key`), running without SearXNG, running the Go binary directly, reverse proxy/TLS setup, adding providers, backups, and upgrades, see the **[Install and Operations Guide](docs/DEPLOYMENT.md)**.

## Configuration

Deployment settings come from `ZE_*` environment variables (`ZE_AUTH`, `ZE_PUBLIC_URL`, `ZE_SECRET_KEY`, `ZE_SEARXNG_URL`, and friends). Everything else—providers, AI settings, site rules, lenses, bangs, and search preferences—is configured in the web UI and stored in SQLite (`ZE_DATA_DIR/ze-search.db`).

See the full **[Environment variables reference](docs/DEPLOYMENT.md#environment-variables)** in the install guide.

## Privacy

ze-search never logs search terms, query strings, URLs, AI prompts, or AI answers, and includes no analytics or telemetry. Your browser talks only to your ze-search server—never to CDNs, font hosts, image hosts, or result sites.

When data does leave your server, here is exactly where it goes:

- **Search providers:** Your server sends your query (along with safe-search level, language, time range, and any active lens domains) to your enabled providers. SearXNG queries stay between your server and your SearXNG instance. Brave Search, Mojeek, and Marginalia receive queries directly from your server (Brave results are never cached or passed to AI answers, per Brave's terms).
- **AI answers (opt-in):** Off by default. Only when you request an answer (or enable automatic answers on `?` queries) does your server send your question and the top results' titles, URLs, and snippets to your configured OpenAI-compatible endpoint. Providers that forbid AI grounding (such as Brave) are excluded. If **Go deeper** is enabled and you click it, your server downloads up to the top 3 result pages and sends relevant passages to your AI endpoint; those sites see your server's IP, not your browser's. On a translation, pressing **Polite**, **Casual** or **Explain** sends only the phrase, its translation and the two languages. The answer stays in the memory of your browser tab. With a local model such as Ollama, none of this leaves your own infrastructure.
- **Peek (on in `ZE_AUTH=none`, off in `ZE_AUTH=key` until a profile turns it on):** Only when you press Peek on a result, your server downloads that one page over HTTPS and shows its text. The site sees your server's IP address, but no cookies, scripts or browser details. Only addresses from your own results can be read. The text is kept in memory for up to 30 minutes, separately per profile, and never written to SQLite or logs. Links in the text are ordinary links: opening one contacts that site from your browser.
- **Favicons and image proxy:** Site icons, image thumbnails, full images, and the photo on a topic summary (one image, usually from Wikimedia, fetched when the card is shown) are fetched by your server over HTTPS (with SSRF protections blocking private networks) and served from your own origin. Result and image hosts never see your browser. In `ZE_AUTH=key` mode, favicons are kept only in memory and never written to SQLite.
- **Map tiles:** Viewing or moving the map requests visible tiles through your server. [OpenStreetMap](https://operations.osmfoundation.org/policies/tiles/) sees the server IP and tile coordinates, which reveal the area and zoom level. Requests omit your search text and browser identity. The place list works even when tiles are unavailable.
- **Alerts (opt-in per search):** A watch exists only because you created it from a results page after seeing its exact query, schedule, providers, and costs. Once a day your server sends that query (with your language and safe-search settings) to the eligible providers only (primary, free, and allowed to keep results: never Brave, Mojeek, or fallback providers). The watched query, the links it has already seen, and the new links it found are stored encrypted (profile key in `ZE_AUTH=key`, `ZE_SECRET_KEY` in `ZE_AUTH=none`; without a key alerts are off) until you delete the watch. This is not a search history: the server still never stores the searches you run.
- **Definitions:** `define word` is answered from a dictionary inside the server binary; the lookup itself contacts nobody. The search box may still send the text for suggestions, and running it as a search sends it to your providers like any other search.
- **Japanese dictionary (off by default):** Turning it on in installation management downloads the dictionary and a second one for readings above kanji from GitHub, which sees your server's address. It checks for a newer dictionary about once a month, as its licence asks; the one for readings is a fixed version. Lookups and readings are answered from these files, contact nobody and are never logged. Text is only analysed for readings while a device shows them. A clear request that it can answer, like `cat in japanese`, isn't sent to your providers unless you press **Search the web**; a word on its own is still searched like any other text. The files and the on/off setting are not encrypted, and hold nothing about what you look up.
- **Translation (off by default):** Your server sends the phrase and the two languages to the one address set in installation management, and never falls back on another. Clear requests (`translate … to japanese`, Japanese text `in english`, or a phrase or sentence such as `where is the station in japanese`) reach no search provider or suggestion source unless you press **Search the web**, and no AI unless you do that or press **Polite**, **Casual** or **Explain**. When the request isn't clear, such as `subtitles in french`, it is searched as usual and translated only when you press **Translate**. Suggestions stop once the text starts with a verb like `translate`; for `… in japanese` the ending comes too late to keep what you typed before it from your suggestion provider. ze-search doesn't store or log the text, which stays in the address and history of your browser like any search, and in Recent searches on that device if you turned those on.
- **Bangs:** Bang triggers are matched locally on your server and redirected straight to the destination site. Your browser navigates directly to that site with your search terms.
- **Optional features (off by default in `ZE_AUTH=key` mode):**
  - *Search suggestions* send unfinished queries to SearXNG autocomplete while you type, except text recognised as a password, key or token.
  - *Local place searches* send queries that look local to OpenStreetMap services via SearXNG.
  - *Currency conversion* downloads the European Central Bank's daily reference rates XML from your server (no search terms or amounts are sent).
  - *Per-article paywall checks* fetch up to 3 eligible result links per page from your server to inspect publisher markup; those sites see your server's IP even if you don't click the result.
  - *Bundled reputation lists* are embedded in the binary and run completely offline.

In `ZE_AUTH=key` mode, personal settings, site rules, tags, lenses, custom bangs, watched searches and their alerts, provider configs, and API keys are encrypted at rest with `ZE_SECRET_KEY`. See [Privacy promise and boundaries](docs/DEPLOYMENT.md#privacy-promise-and-boundaries) for the full threat model.

## Development

You need [Go](https://go.dev/dl/) (1.27+) and [Vite+](https://viteplus.dev) (`vp`, which manages Node and pnpm).

```sh
vp install      # install JS dependencies and git hooks
vp run dev      # throwaway local stack: SearXNG fixture stub, fresh data dir, API and UI with HMR
                # (`vp run dev -setup` walks the setup wizard, `-auth key` runs key mode, `-api-only` skips the UI)

vp run gen      # regenerate web/src/gen/api.ts from internal/api
vp run check    # codegen drift, gofmt, vet, staticcheck, Go tests, web fmt/lint/typecheck/tests
vp run build    # codegen → web build → bin/ze-search (frontend embedded)
```

Read **[AGENTS.md](AGENTS.md)** before contributing—develop against `vp run dev`, never the maintainer's live instance.

### Project docs

- [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) — install, configuration, multi-user operations, backup/restore, and upgrades
- [AGENTS.md](AGENTS.md) — host safety rules and verification commands

## Credits and licences

Bundled third-party datasets embedded in the binary:

- **English dictionary:** Derived from [Open English WordNet](https://github.com/globalwordnet/english-wordnet) (2026 edition) by the Open English WordNet team, licensed under CC BY 4.0, itself derived from [Princeton WordNet](https://wordnet.princeton.edu/) under the WordNet License ([`internal/dictionary/data/LICENSE.oewn`](internal/dictionary/data/LICENSE.oewn)).
- **Bang shortcuts:** [Kagi bangs](https://github.com/kagisearch/bangs), MIT licensed ([`internal/bangs/data/LICENSE.kagi-bangs`](internal/bangs/data/LICENSE.kagi-bangs)).
- **Wikipedia perennial sources list (optional, off by default):** Derived from [Wikipedia: Reliable sources/Perennial sources](https://en.wikipedia.org/wiki/Wikipedia:Reliable_sources/Perennial_sources) by Wikipedia contributors, licensed under CC BY-SA 4.0 ([`internal/reputation/data/LICENSE.wikipedia-rsp`](internal/reputation/data/LICENSE.wikipedia-rsp)).
- **Paywall site list (optional, off by default):** Site list of [Bypass Paywalls Clean](https://gitflic.ru/project/magnolia1234/bypass-paywalls-chrome-clean) by magnolia1234, MIT licensed ([`internal/reputation/data/LICENSE.bpc-paywalls`](internal/reputation/data/LICENSE.bpc-paywalls)).

Optional third-party data, downloaded only when turned on:

- **Japanese dictionary:** Words and meanings from [JMdict](https://www.edrdg.org/wiki/index.php/JMdict-EDICT_Dictionary_Project), the property of the [Electronic Dictionary Research and Development Group](https://www.edrdg.org/), used in conformance with the Group's [licence](https://www.edrdg.org/edrdg/licence.html) (CC BY-SA 4.0), in the form published by [jmdict-simplified](https://github.com/scriptin/jmdict-simplified). A small extract is included for tests ([`internal/japanese/testdata/LICENSE.jmdict`](internal/japanese/testdata/LICENSE.jmdict)).
- **Japanese readings:** The IPA dictionary (mecab-ipadic, © Nara Institute of Science and Technology, partly from ICOT Free Software) in the form published by [kagome-dict](https://github.com/ikawaha/kagome-dict) (MIT), read with [kagome](https://github.com/ikawaha/kagome) (MIT). It comes without any warranty; the full notice, which also covers the small extract included for tests, is in [`internal/japanese/testdata/LICENSE.ipadic`](internal/japanese/testdata/LICENSE.ipadic).
