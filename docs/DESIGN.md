# Design philosophy

ze-search is used dozens of times a day. Design for the **thousandth** search,
not the first impression.

## Principles

1. **Hierarchy over decoration.** Clarity comes from type scale, alignment and
   spacing. No glows, gradients, glassmorphism or staggered entrance animations.
   Present results immediately. At most, use a brief simultaneous opacity
   change, and never replay it on background refresh.
2. **One accent, used sparingly.** Vermilion (`--ze-accent`) is for the brand
   mark, the keyboard-selection rail and a few active states. Links stay a quiet
   blue with a distinct violet visited state, because results are links and
   need to scan as links.
3. **Don't repeat information.** One metadata line per result (favicon · host ·
   path). Hide controls that have nothing to offer: no single-tab tab bars, no
   "1 source" labels.
4. **Every state is designed.** Loading (skeletons), empty, partial failure
   ("some sources didn't respond"), total failure (retry), offline. Partial
   results are never thrown away.
5. **Touch and keyboard are equals.** 44px minimum targets on mobile. Nothing
   important hides behind hover. Keyboard: `/` focus, `j`/`k` move, Enter opens,
   Tab completes bangs, Esc closes, Backspace removes the bang chip. Shortcuts
   never fire while typing in a field.
6. **Explain once, then stay quiet.** For example, the bang dropdown footer
   explains bangs. No tooltips everywhere, no onboarding tours.
7. **The UI tells the truth.** Show what's actually happening: an active-bang
   chip, a clearly active time filter, provider health with when it was
   measured, saving/saved/error states on settings.
8. **Privacy is visible.** Settings copy says where data goes (autocomplete
   backend, AI endpoint). Bang dropdown icons come from the server cache only,
   so typing never contacts destination sites.

## Tokens (see `web/src/index.css`)

- **Colour:** oklch tokens. Cool-neutral greys; `--ze-accent` vermilion;
  `--ze-link` blue; `--ze-visited` violet. Themes: light, dark, **black** (OLED:
  true-black canvas, hairline-separated surfaces), and system.
- **Type:** Geist Sans for UI; Geist Mono only for bang triggers, `kbd`, engine
  names and short technical labels. Never use Mono for breadcrumbs or body text.
  Both fonts are self-hosted, never from a CDN.
  - Result titles: 18/25 mobile, 20/27 desktop.
  - Snippets: 16/25 everywhere.
  - Metadata: 13/18.
- **Shape:** 8px controls, 12–16px for the search field and cards. Fully rounded
  only for switches and avatars.
- **Layout:** the results column (44rem) shares the search field's left edge.
  The infobox sits in a side column only at `xl`, otherwise above the results.
  The image grid is the exception: from `md` it spans the whole header, logo
  to settings icon, while its tabs and text states stay on the field's edge.
  16px mobile gutters.
- **Density:** comfortable/compact via `--ze-result-gap`, stored per device.

## Process for visual changes

A visual change is only an upgrade if it makes **scanning, comprehension or
interaction** better, not just "more modern". Before shipping noticeable UI
changes:

1. Capture matched **before/after** screenshots with `vp run shots before` on
   the base branch and `vp run shots after` on yours (written to
   `.design/shots/`, driven from the offline fixture stub — never the live
   instance, see `AGENTS.md` rule 5). Add manual captures for keyboard focus or
   states outside the matrix.
2. Get an independent review, ideally from a different model or agent, given
   the screenshots and code rather than your own conclusion.
3. Check contrast (text and the white-on-vermilion mark) and reduced motion.
