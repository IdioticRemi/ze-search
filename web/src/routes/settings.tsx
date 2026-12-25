import { isAndroid, useMapsTarget, setMapsTarget } from "../lib/device";
import { HomeAreaSetting } from "../components/home-area";
import { useAvailableVerticals } from "../lib/available-verticals";
import { VERTICALS } from "../lib/verticals";
import {
  setReadings,
  setSavedInResults,
  setTabHidden,
  useHiddenTabs,
  useReadings,
  useSavedInResults,
  type Readings,
} from "../lib/device";
import { invalidateResults } from "../lib/ai";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import {
  ArrowLeftRight,
  History,
  List,
  Palette,
  UserRound,
  Search,
  Server,
  PanelsTopLeft,
  Sparkles,
  ListFilter,
  ScanSearch,
  Signpost,
  Zap,
  Globe,
  Check,
  Circle,
  Copy,
  Languages,
  LayoutGrid,
  Monitor,
  Moon,
  Sun,
  Trash2,
  TriangleAlert,
} from "lucide-react";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { Segmented, SelectRow, Switch } from "../components/controls";
import { AccountSection, RotatedKeyLostNotice } from "../components/account-section";
import { AISection } from "../components/ai-section";
import { RotatedKeyScreen, SessionErrorScreen, SignInGate } from "../components/auth-views";
import { BackLink } from "../components/chrome";
import { BangsSection } from "../components/bangs-section";
import { HistorySection } from "../components/history-section";
import { LensesSection } from "../components/lenses-section";
import { ProvidersSection } from "../components/providers-section";
import { SaveStatus, Section } from "../components/settings-section";
import { FrontendsSection } from "../components/frontends-section";
import { ShortcutsSection } from "../components/shortcuts-section";
import { JapaneseSection } from "../components/japanese-section";
import { TabsSection } from "../components/tabs-section";
import { TranslateSection } from "../components/translate-section";
import type { DomainAction } from "../gen/api";
import { ApiError, createDomainRule, deleteDomainRule, listDomainRules } from "../lib/api";
import {
  authSessionQuery,
  setPendingRotatedKey,
  useAuthSession,
  usePendingRotatedKey,
  useProfileMutation,
} from "../lib/auth";
import {
  ACCENTS,
  setAccent,
  setDensity,
  setTheme,
  useAccent,
  useDensity,
  useTheme,
  type Density,
  type Theme,
} from "../lib/device";
import { Select } from "../components/select";
import { isSearchLanguage, LANGUAGES } from "../lib/languages";
import { TRANSLATION_LANGUAGES } from "../lib/translate";
import { RULE_ACTIONS } from "../lib/site-rules";
import { domainInput } from "../lib/site-tags";
import { SiteTagsSettings } from "../components/site-tags-settings";
import { DEFAULT_PREFS, prefsQuery, useUpdatePrefs, type PrefsPatch } from "../lib/queries";

const NONE_SECTIONS = [
  { id: "appearance", icon: Palette, label: "Appearance" },
  { id: "search", icon: Search, label: "Search" },
  { id: "shortcuts", icon: LayoutGrid, label: "Home shortcuts" },
  { id: "history", icon: History, label: "Search history" },
  { id: "providers", icon: Server, label: "Providers" },
  { id: "tabs", icon: PanelsTopLeft, label: "Search tabs" },
  { id: "japanese", icon: Languages, label: "Japanese" },
  { id: "translate", icon: ArrowLeftRight, label: "Translation" },
  { id: "ai", icon: Sparkles, label: "AI answers" },
  { id: "domains", icon: ListFilter, label: "Site rules" },
  { id: "frontends", icon: Signpost, label: "Front ends" },
  { id: "lenses", icon: ScanSearch, label: "Lenses" },
  { id: "bangs", icon: Zap, label: "Bangs" },
  { id: "browser", icon: Globe, label: "Browser setup" },
];

const KEY_SECTIONS = [
  { id: "account", icon: UserRound, label: "Account" },
  { id: "appearance", icon: Palette, label: "Appearance" },
  { id: "search", icon: Search, label: "Search" },
  { id: "shortcuts", icon: LayoutGrid, label: "Home shortcuts" },
  { id: "history", icon: History, label: "Search history" },
  { id: "ai", icon: Sparkles, label: "AI answers" },
  { id: "domains", icon: ListFilter, label: "Site rules" },
  { id: "frontends", icon: Signpost, label: "Front ends" },
  { id: "lenses", icon: ScanSearch, label: "Lenses" },
  { id: "bangs", icon: Zap, label: "Bangs" },
  { id: "browser", icon: Globe, label: "Browser setup" },
];

function SettingsRotatedKey({
  issued,
}: {
  issued: NonNullable<ReturnType<typeof usePendingRotatedKey>>;
}) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  return (
    <RotatedKeyScreen
      issued={issued}
      onContinueSignIn={() => {
        setPendingRotatedKey(null);
        qc.setQueryData(authSessionQuery.queryKey, { authMode: "key", authenticated: false });
        void navigate({ to: "/", replace: true });
      }}
    />
  );
}

export function SettingsPage() {
  const {
    session,
    keyMode,
    modeKnown,
    authenticated,
    waitingForSession,
    error: authError,
    isFetching: authFetching,
    refetch: refetchAuth,
  } = useAuthSession();
  const rotatedKey = usePendingRotatedKey();
  if (rotatedKey) {
    return <SettingsRotatedKey issued={rotatedKey} />;
  }
  if (waitingForSession) {
    return <div className="min-h-dvh" />;
  }
  if (!modeKnown) {
    return (
      <>
        <RotatedKeyLostNotice />
        <SessionErrorScreen
          error={authError}
          retrying={authFetching}
          onRetry={() => void refetchAuth()}
        />
      </>
    );
  }
  if (keyMode && !authenticated) {
    return (
      <>
        <RotatedKeyLostNotice />
        <SignInGate returnTo="/settings" />
      </>
    );
  }
  // Key by profileId so switching profiles remounts the page and discards any local drafts.
  return (
    <>
      {keyMode && <RotatedKeyLostNotice />}
      <AuthenticatedSettingsPage key={session?.profileId ?? "none"} keyMode={keyMode} />
    </>
  );
}

function AuthenticatedSettingsPage({ keyMode }: { keyMode: boolean }) {
  const sections = keyMode ? KEY_SECTIONS : NONE_SECTIONS;
  const [active, setActive] = useState(sections[0].id);
  function jumpTo(id: string) {
    const section = document.getElementById(id);
    if (!section) return;
    clickedSection.current = id;
    section.scrollIntoView();
    section.focus({ preventScroll: true });
    setActive(id);
  }
  const navRef = useRef<HTMLUListElement>(null);
  const clickedSection = useRef<string | null>(null);
  useEffect(() => {
    const strip = navRef.current;
    const tab = strip?.querySelector<HTMLAnchorElement>(`a[href="#${active}"]`);
    if (!strip || !tab || !strip.clientWidth) return;
    const bounds = strip.getBoundingClientRect();
    const target = tab.getBoundingClientRect();
    const delta =
      target.left < bounds.left
        ? target.left - bounds.left
        : target.right > bounds.right
          ? target.right - bounds.right
          : 0;
    // Move only the strip: scrollIntoView can also move the page vertically.
    if (delta)
      strip.scrollTo({
        left: strip.scrollLeft + delta,
        behavior: window.matchMedia("(prefers-reduced-motion: reduce)").matches
          ? "instant"
          : "smooth",
      });
  }, [active]);
  // Links such as /settings#shortcuts scroll there; keyboard focus must follow.
  useEffect(() => {
    const id = window.location.hash.slice(1);
    const section = sections.some((s) => s.id === id) && document.getElementById(id);
    if (!section) return;
    // On a cold load the browser looked for the hash before the page existed.
    if (window.scrollY === 0) section.scrollIntoView();
    section.focus({ preventScroll: true });
  }, [sections]);
  useEffect(() => {
    document.title = "Settings – ze-search";
    let frame = 0;
    let wasAtBottom = false;
    const update = () => {
      frame = 0;
      const atBottom =
        window.scrollY + window.innerHeight >= document.documentElement.scrollHeight - 1;
      if (wasAtBottom && !atBottom) clickedSection.current = null;
      wasAtBottom = atBottom;
      let current = sections[0].id;
      for (const { id } of sections) {
        const section = document.getElementById(id);
        if (!section) continue;
        const margin = Number.parseFloat(getComputedStyle(section).scrollMarginTop) || 0;
        // A few px of slack: fractional device pixel ratios land a scrolled-to
        // section slightly below its margin. Sections are 40px apart.
        if (section.getBoundingClientRect().top <= margin + 4) {
          current = id;
          if (clickedSection.current === id && !atBottom) clickedSection.current = null;
        }
      }
      // A short final section cannot always reach its scroll margin. Keep an
      // explicit destination until the reader starts scrolling themselves.
      if (atBottom) current = clickedSection.current ?? sections[sections.length - 1].id;
      setActive(current);
    };
    const schedule = () => {
      if (!frame) frame = requestAnimationFrame(update);
    };
    const resumeTracking = () => {
      clickedSection.current = null;
      schedule();
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (["ArrowDown", "ArrowUp", "PageDown", "PageUp", "Home", "End", " "].includes(event.key))
        resumeTracking();
    };
    window.addEventListener("scroll", schedule, { passive: true });
    window.addEventListener("resize", schedule);
    window.visualViewport?.addEventListener("resize", schedule);
    window.addEventListener("wheel", resumeTracking, { passive: true });
    window.addEventListener("touchmove", resumeTracking, { passive: true });
    window.addEventListener("keydown", onKeyDown);
    schedule();
    return () => {
      cancelAnimationFrame(frame);
      window.removeEventListener("scroll", schedule);
      window.removeEventListener("resize", schedule);
      window.visualViewport?.removeEventListener("resize", schedule);
      window.removeEventListener("wheel", resumeTracking);
      window.removeEventListener("touchmove", resumeTracking);
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [sections]);

  return (
    <div className="mx-auto max-w-[56rem] [--settings-left:max(1rem,env(safe-area-inset-left))] [--settings-right:max(1rem,env(safe-area-inset-right))] pl-[var(--settings-left)] pr-[var(--settings-right)] pt-4 pb-24 sm:[--settings-left:max(1.5rem,env(safe-area-inset-left))] sm:[--settings-right:max(1.5rem,env(safe-area-inset-right))]">
      <header className="mb-3 flex items-center gap-3 md:mb-8">
        <BackLink label="Back" />
        <h1 className="text-xl font-semibold tracking-tight">Settings</h1>
      </header>

      {/* minmax(0,1fr) on mobile too: an implicit auto track grows to the widest
          control and pushes the whole page past the viewport. */}
      <div className="grid grid-cols-[minmax(0,1fr)] gap-6 md:gap-10 md:grid-cols-[11rem_minmax(0,1fr)]">
        {/* Stays reachable on phones too: the picker also reaches sections outside the strip. */}
        <nav
          aria-label="Settings sections"
          className="sticky top-0 z-10 flex items-center md:block -ml-[var(--settings-left)] -mr-[var(--settings-right)] min-w-0 border-b border-line bg-bg pl-[var(--settings-left)] pr-[var(--settings-right)] md:static md:mx-0 md:border-0 md:px-0"
        >
          <label className="relative mr-1 grid size-11 shrink-0 place-items-center rounded-lg text-fg-soft hover:bg-raised focus-within:ring-2 focus-within:ring-link md:hidden">
            <List aria-hidden className="size-5" />
            <select
              aria-label="Jump to settings section"
              className="absolute inset-0 size-full cursor-pointer opacity-0"
              value={active}
              onChange={(event) => jumpTo(event.target.value)}
            >
              {sections.map(({ id, label }) => (
                <option key={id} value={id}>
                  {label}
                </option>
              ))}
            </select>
          </label>
          <ul
            ref={navRef}
            className="flex min-w-0 overflow-x-auto overscroll-x-contain [scrollbar-width:none] md:sticky md:top-6 md:block md:max-h-[calc(100dvh-3rem)] md:space-y-1 md:overflow-y-auto"
          >
            {sections.map((s) => (
              <li key={s.id} className="shrink-0">
                <a
                  href={`#${s.id}`}
                  aria-current={active === s.id ? "location" : undefined}
                  // Scroll without pushing a history entry per section, so Back
                  // still leaves settings in one step.
                  onClick={(e) => {
                    e.preventDefault();
                    jumpTo(s.id);
                  }}
                  className={`flex min-h-11 items-center gap-2.5 rounded-lg px-3 py-1.5 text-sm focus-visible:-outline-offset-2 md:min-h-9 pointer-coarse:min-h-11 ${active === s.id ? "bg-control/12 font-medium text-control" : "text-fg-soft hover:bg-raised hover:text-fg"}`}
                >
                  <s.icon aria-hidden className="hidden size-4 shrink-0 md:block" />
                  {s.label}
                </a>
              </li>
            ))}
          </ul>
        </nav>
        <main className="space-y-10">
          {keyMode && <AccountSection />}
          <AppearanceSection />
          <SearchSection />
          <ShortcutsSection />
          <HistorySection keyMode={keyMode} />
          {!keyMode && <ProvidersSection />}
          {!keyMode && <TabsSection />}
          {!keyMode && <JapaneseSection />}
          {!keyMode && <TranslateSection />}
          <AISection />
          <DomainsSection />
          <FrontendsSection />
          <LensesSection />
          <BangsSection />
          <BrowserSection keyMode={keyMode} />
        </main>
      </div>
    </div>
  );
}

function AccentPicker() {
  const accent = useAccent();
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-2 py-3">
      <span id="accent-label" className="text-[0.95rem]">
        Accent color
      </span>
      <div
        role="radiogroup"
        aria-labelledby="accent-label"
        className="grid w-full grid-cols-2 gap-1.5 sm:flex sm:w-auto"
      >
        {ACCENTS.map((color) => (
          <label
            key={color}
            data-accent={color}
            className="flex min-h-11 cursor-pointer items-center gap-2 rounded-lg border border-line px-2.5 text-sm capitalize hover:bg-hover has-checked:border-control has-checked:bg-control/10 has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-control sm:min-h-9 pointer-coarse:min-h-11"
          >
            <input
              type="radio"
              name="accent"
              value={color}
              checked={accent === color}
              onChange={() => setAccent(color)}
              className="sr-only"
            />
            <span
              aria-hidden
              className="grid size-4 shrink-0 place-items-center rounded-full bg-control text-bg"
            >
              {accent === color && <Check className="size-3" strokeWidth={3} />}
            </span>
            {color}
          </label>
        ))}
      </div>
    </div>
  );
}

function AppearanceSection() {
  const available = useAvailableVerticals();
  const hidden = useHiddenTabs();
  const mapsTarget = useMapsTarget();
  const savedInResults = useSavedInResults();
  const theme = useTheme();
  const density = useDensity();
  const readings = useReadings();
  return (
    <Section id="appearance" title="Appearance" description="Saved on this device only.">
      <Segmented<Theme>
        label="Theme"
        value={theme}
        onChange={setTheme}
        options={[
          { value: "system", label: "System", icon: <Monitor aria-hidden className="size-3.5" /> },
          { value: "light", label: "Light", icon: <Sun aria-hidden className="size-3.5" /> },
          { value: "dark", label: "Dark", icon: <Moon aria-hidden className="size-3.5" /> },
          {
            value: "black",
            label: "Black",
            icon: <Circle aria-hidden className="size-3.5 fill-current" />,
          },
        ]}
      />
      <AccentPicker />
      <div className="py-3 text-sm font-medium">Tabs on this device</div>
      <div className="flex justify-between py-3 text-sm">
        <span>Web</span>
        <span className="text-muted">Always on (locked)</span>
      </div>
      {VERTICALS.filter((v) => v.id !== "web" && available.includes(v.id)).map((v) => (
        <Switch
          key={v.id}
          label={v.label}
          checked={!hidden.includes(v.id)}
          description={
            v.id === "maps"
              ? "Maps searches are answered by OpenStreetMap services through your SearXNG."
              : undefined
          }
          onChange={(on) => setTabHidden(v.id, !on)}
        />
      ))}
      {available.includes("maps") && (
        <SelectRow
          label="Open maps in"
          value={mapsTarget}
          onChange={(v) => {
            if (v === "device" || v === "osm" || v === "google" || v === "apple") setMapsTarget(v);
          }}
          options={[
            ...(isAndroid() ? [{ value: "device" as const, label: "Device maps app" }] : []),
            { value: "osm", label: "OpenStreetMap" },
            { value: "google", label: "Google Maps" },
            { value: "apple", label: "Apple Maps" },
          ]}
        />
      )}
      <Switch
        label="Show saved items in results"
        description="Matches appear above web results. Your library is never sent to a search provider."
        checked={savedInResults}
        onChange={setSavedInResults}
      />
      <Segmented<Density>
        label="Density"
        value={density}
        onChange={setDensity}
        options={[
          { value: "comfortable", label: "Comfortable" },
          { value: "compact", label: "Compact" },
        ]}
      />
      <div>
        <Segmented<Readings>
          label="Hiragana over kanji"
          value={readings}
          onChange={setReadings}
          options={[
            { value: "above", label: "Above" },
            { value: "below", label: "Below" },
            { value: "off", label: "Off" },
          ]}
        />
        <p className="-mt-1.5 pb-3 text-[0.82rem] leading-relaxed text-muted">
          In translations and dictionary results. Readings are found automatically by this server,
          and are sometimes wrong when they depend on the meaning: press a word in a translation for
          its other readings and meanings. They need the Japanese dictionary of this installation.
        </p>
      </div>
    </Section>
  );
}

function SearchSection() {
  const { data, isError } = useQuery(prefsQuery);
  const prefs = data ?? DEFAULT_PREFS;
  const mutation = useUpdatePrefs();
  const [lastPatch, setLastPatch] = useState<PrefsPatch | null>(null);
  const update = (patch: PrefsPatch) => {
    setLastPatch(patch);
    mutation.mutate(patch);
  };

  // Never let edits made before the real values load overwrite them with defaults.
  if (!data) {
    return (
      <Section id="search" title="Search" description="Shared by all your devices.">
        <p className={`py-4 text-sm ${isError ? "text-danger" : "text-muted"}`}>
          {isError ? "Couldn't load preferences. Reload the page to try again." : "Loading…"}
        </p>
      </Section>
    );
  }

  const languageOptions = isSearchLanguage(prefs.language)
    ? LANGUAGES
    : [...LANGUAGES, { value: prefs.language, label: prefs.language }];

  return (
    <Section
      id="search"
      title="Search"
      description="Shared by all your devices."
      status={
        isError ? (
          <span className="text-danger">Couldn't load preferences.</span>
        ) : (
          <SaveStatus
            state={mutation.status}
            savedAt={mutation.submittedAt}
            onRetry={() => lastPatch && mutation.mutate(lastPatch)}
          />
        )
      }
    >
      <SelectRow
        label="Safe search"
        description="Also applies to images. Your server fetches images for you, so your browser never contacts image hosts."
        value={String(prefs.safeSearch)}
        onChange={(v) => update({ safeSearch: Number(v) })}
        options={[
          { value: "0", label: "Off" },
          { value: "1", label: "Moderate" },
          { value: "2", label: "Strict" },
        ]}
      />
      <SelectRow
        label="Results language"
        value={prefs.language}
        onChange={(v) => update({ language: v })}
        options={languageOptions}
      />
      <SelectRow
        label="Translate into"
        description="For requests that name no language, like “translate どうぞ” or a Japanese sentence on its own."
        value={prefs.translateTo || "auto"}
        onChange={(v) => update({ translateTo: v === "auto" ? "" : v })}
        options={[
          { value: "auto", label: "Automatic" },
          // Only Japanese is understood without a language, so not into itself.
          ...TRANSLATION_LANGUAGES.filter((l) => l.value !== "ja"),
        ]}
      />
      <Switch
        label="Open results in a new tab"
        checked={prefs.openInNewTab}
        onChange={(v) => update({ openInNewTab: v })}
      />
      <Switch
        label="Show site icons"
        description="Icons are fetched by your server and cached; your browser never contacts the sites."
        checked={prefs.favicons}
        onChange={(v) => update({ favicons: v })}
      />
      <Switch
        label="Show places for local searches"
        description="Searches that look local (a shop type and a town, an address, “near me”) are also sent to OpenStreetMap services through SearXNG (when SearXNG is enabled)."
        checked={prefs.placesInWeb}
        onChange={(v) => update({ placesInWeb: v })}
      />
      <Switch
        label="Search suggestions"
        description="Unfinished queries are sent to SearXNG autocomplete while you type (when SearXNG is enabled), except text that looks like a password or key."
        checked={prefs.suggestions}
        onChange={(v) => update({ suggestions: v })}
      />
      <p className="py-3 text-sm text-muted">
        When you paste an error message, the search box offers a shorter search without file paths,
        addresses and other private details. It also asks before sending text that looks like a
        password or key. This only covers the search box here: a search from your browser&apos;s
        address bar has already been sent by the time this site opens.
      </p>
      <Switch
        label="Currency conversion"
        description="Your server downloads the European Central Bank's daily reference rates when you convert a currency. No search terms or amounts are sent."
        checked={prefs.currencyRates}
        onChange={(v) => update({ currencyRates: v })}
      />
      <Switch
        label="Weather for your home area"
        description="Your server sends your home area, rounded to about 10 km, to Open-Meteo when you ask for the weather. Your search terms are not sent to Open-Meteo."
        checked={prefs.weather}
        onChange={(v) => update({ weather: v })}
      />
      <Switch
        label="Peek at results"
        description="Adds a button (and the p key) that shows a Web or News result's text without opening the site. Only when you press it, your server downloads that page. The site sees your server's IP address, not your cookies or browser."
        checked={prefs.peek}
        onChange={(v) => update({ peek: v })}
      />
      <HomeAreaSetting
        home={prefs.homeArea}
        save={(homeArea) => update({ homeArea })}
        saving={mutation.isPending}
      />
    </Section>
  );
}

function DomainsSection() {
  const qc = useQueryClient();
  const { data: rules = [], isPending } = useQuery({
    queryKey: ["domain-rules"],
    queryFn: listDomainRules,
  });
  const [domain, setDomain] = useState("");
  const [action, setAction] = useState<DomainAction>("block");
  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ["domain-rules"] });
    // Rules are applied server-side; cached result pages must refresh.
    invalidateResults(qc);
  };
  const add = useProfileMutation({
    mutationFn: createDomainRule,
    onSuccess: () => {
      setDomain("");
      invalidate();
    },
  });
  const remove = useProfileMutation({
    mutationFn: deleteDomainRule,
    onSuccess: () => {
      invalidate();
    },
  });
  const change = useProfileMutation({
    mutationFn: createDomainRule,
    onSuccess: () => {
      invalidate();
    },
  });

  function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (domain.trim()) add.mutate({ domain: domain.trim(), action });
  }

  return (
    <Section
      id="domains"
      title="Site rules"
      description="Pin, raise, lower or block sites. Rules apply to a site and its subdomains, within each page of results."
      status={
        change.isPending || add.isPending || remove.isPending
          ? "Saving…"
          : change.isSuccess || add.isSuccess || remove.isSuccess
            ? "Saved"
            : null
      }
    >
      <form onSubmit={onSubmit} className="flex flex-wrap gap-2 py-4">
        <label htmlFor="block-domain" className="sr-only">
          Site domain
        </label>
        <input
          id="block-domain"
          value={domain}
          onChange={(e) => {
            setDomain(e.target.value);
            add.reset();
          }}
          placeholder="example.com"
          autoCapitalize="off"
          autoCorrect="off"
          spellCheck={false}
          inputMode="url"
          aria-invalid={add.isError}
          aria-describedby={add.isError ? "block-domain-err" : undefined}
          className="h-10 pointer-coarse:min-h-11 min-w-0 flex-1 rounded-xl border border-line bg-bg px-3 text-base sm:text-sm text-fg placeholder:text-muted focus-visible:border-link aria-[invalid=true]:border-danger"
        />
        <Select
          label="Action for new site rule"
          triggerClassName="min-h-10"
          value={action}
          onChange={setAction}
          items={RULE_ACTIONS}
        />
        <button
          type="submit"
          disabled={add.isPending || !domain.trim()}
          aria-label="Add site rule"
          className="h-10 pointer-coarse:min-h-11 rounded-xl bg-action px-4 text-sm font-medium text-on-action disabled:opacity-50"
        >
          Add
        </button>
        {add.isError ? (
          <p id="block-domain-err" className="basis-full text-sm text-danger">
            {add.error instanceof ApiError ? add.error.message : "Couldn't add this domain."}
          </p>
        ) : !isPending && rules.length === 0 ? (
          <p className="basis-full text-sm text-muted">
            No site rules yet. You can also add one from a result’s ⋯ menu.
          </p>
        ) : null}
      </form>
      {remove.isError && (
        <p role="alert" className="py-3 text-sm text-danger">
          Couldn't remove this rule.
        </p>
      )}
      {change.isError && (
        <p role="alert" className="py-3 text-sm text-danger">
          Couldn't save this rule.
        </p>
      )}
      {[...rules]
        .sort(
          (a, b) =>
            RULE_ACTIONS.findIndex((r) => r.value === a.action) -
              RULE_ACTIONS.findIndex((r) => r.value === b.action) ||
            a.domain.localeCompare(b.domain),
        )
        .map((r) => (
          <div key={r.id} className="flex items-center justify-between gap-4 py-2.5">
            <span className="min-w-0 flex-1 truncate font-mono text-sm text-fg">{r.domain}</span>
            <Select
              label={`Action for ${r.domain}`}
              value={r.action}
              onChange={(action) => change.mutate({ domain: domainInput(r.domain), action })}
              items={RULE_ACTIONS}
            />
            <button
              type="button"
              aria-label={`Remove rule for ${r.domain}`}
              onClick={() => remove.mutate(r.id)}
              className="grid size-8 shrink-0 place-items-center rounded-lg text-muted hover:bg-raised hover:text-danger pointer-coarse:size-11"
            >
              <Trash2 aria-hidden className="size-4" />
            </button>
          </div>
        ))}
      <SiteTagsSettings />
    </Section>
  );
}

function CopyField({ label, value }: { label: string; value: string }) {
  const inputRef = useRef<HTMLInputElement>(null);
  const [copied, setCopied] = useState(false);
  const [manual, setManual] = useState(false);
  async function copy() {
    setCopied(false);
    setManual(false);
    try {
      if (!navigator.clipboard) throw new Error("Clipboard unavailable");
      await navigator.clipboard.writeText(value);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch {
      inputRef.current?.focus();
      inputRef.current?.select();
      setManual(true);
    }
  }
  return (
    <div className="py-3">
      <div className="mb-1.5 text-sm text-fg-soft">{label}</div>
      <div className="flex gap-2">
        <input
          ref={inputRef}
          readOnly
          aria-label={label}
          value={value}
          onFocus={(e) => e.currentTarget.select()}
          className="min-w-0 flex-1 rounded-lg border border-line bg-bg px-3 py-2 font-mono text-base sm:text-[0.82rem] text-fg"
        />
        <button
          type="button"
          aria-label={`Copy ${label}`}
          onClick={() => void copy()}
          className="grid size-9 shrink-0 place-items-center rounded-lg border border-line text-muted hover:text-fg pointer-coarse:size-11"
        >
          {copied ? (
            <Check aria-hidden className="size-4 text-ok" />
          ) : (
            <Copy aria-hidden className="size-4" />
          )}
        </button>
      </div>
      <p role="status" className="mt-1 text-[0.78rem] text-muted">
        {manual
          ? `Press ${navigator.platform.startsWith("Mac") ? "⌘" : "Ctrl+"}C to copy`
          : copied
            ? "Copied"
            : ""}
      </p>
    </div>
  );
}

export function BrowserSection({
  keyMode,
  embedded = false,
}: {
  keyMode: boolean;
  /** Inside first-run setup, which shows its own heading. */
  embedded?: boolean;
}) {
  const origin = window.location.origin;
  const [showKeyed, setShowKeyed] = useState(false);
  const [localKey, setLocalKey] = useState("");
  const trimmedKey = localKey.trim();
  const validKey = /^[A-Za-z0-9_-]{43}$/.test(trimmedKey);
  // Embedded under setup's own heading, these sit one level higher.
  const Heading = embedded ? "h2" : "h3";

  return (
    <Section
      id="browser"
      title="Browser setup"
      embedded={embedded}
      description={
        keyMode
          ? "Make ze-search your default search engine. Recommended: use the ordinary cookie-backed URL below (contains no credential)."
          : "Make ze-search your default search engine."
      }
    >
      <CopyField
        label={keyMode ? "Search URL (recommended, cookie-backed)" : "Search URL"}
        value={`${origin}/search?q=%s`}
      />
      <CopyField label="Suggestions URL (optional)" value={`${origin}/suggest?q=%s`} />
      {keyMode && (
        <p className="py-2 text-[0.78rem] text-muted">
          Address-bar suggestions use your current browser session when signed in and enabled in
          Search preferences; otherwise they return empty without querying upstreams.
        </p>
      )}
      {keyMode && (
        <div className="py-4">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="min-w-0 flex-1">
              <Heading className="text-sm font-medium text-fg">
                Private keyed search template (optional)
              </Heading>
              <p className="mt-0.5 text-[0.82rem] text-muted">
                Signs in automatically via the URL fragment (<code className="font-mono">#k=…</code>
                ) before searching, without sending your key in query strings or subsequent pages.
              </p>
            </div>
            <button
              type="button"
              onClick={() => setShowKeyed((v) => !v)}
              className="h-9 shrink-0 rounded-lg border border-line-strong px-3 text-sm font-medium text-fg hover:bg-raised pointer-coarse:min-h-11"
            >
              {showKeyed ? "Hide" : "Configure"}
            </button>
          </div>
          {showKeyed && (
            <div className="mt-3 space-y-3 rounded-xl border border-warn/40 bg-warn/8 p-4 text-sm">
              <p className="flex items-start gap-2 text-fg-soft">
                <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-warn" />
                <span>
                  <strong>Treat a private template as a saved credential.</strong> Anyone with it
                  can sign in to your profile, and your browser may sync search engines across
                  devices. Signing out ends this browser's session, but searching again with an
                  installed private template will sign you back in until you remove the search
                  engine from your browser settings (or replace your account key).
                </span>
              </p>
              <div>
                <label htmlFor="ze-local-template-key" className="mb-1 block text-sm text-fg-soft">
                  Paste your saved account key (stays in this browser tab only)
                </label>
                <input
                  id="ze-local-template-key"
                  type="password"
                  autoComplete="off"
                  autoCapitalize="off"
                  autoCorrect="off"
                  spellCheck={false}
                  placeholder="43-character account key"
                  value={localKey}
                  onChange={(e) => setLocalKey(e.target.value)}
                  className="h-10 w-full rounded-lg border border-line bg-bg px-3 font-mono text-sm text-fg placeholder:text-muted focus-visible:border-link pointer-coarse:min-h-11"
                />
                <p className="mt-1 text-[0.78rem] text-muted">
                  Your session never reveals your permanent key. Paste your saved copy here (or
                  replace your key under Account) to generate the template locally.
                </p>
              </div>
              {trimmedKey && !validKey && (
                <p className="text-xs text-danger">
                  Enter your 43-character base64url account key.
                </p>
              )}
              {validKey && (
                <div className="divide-y divide-line rounded-lg border border-line bg-surface px-3">
                  <CopyField
                    label="Private Search URL (manual %s template)"
                    value={`${origin}/access#k=${trimmedKey}&q=%s`}
                  />
                  <CopyField
                    label="Personal setup link (sign-in without query)"
                    value={`${origin}/access#k=${trimmedKey}`}
                  />
                </div>
              )}
            </div>
          )}
        </div>
      )}
      <div className="space-y-4 py-4 text-sm leading-relaxed text-fg-soft">
        <div>
          <Heading className="font-medium text-fg">Helium, Chrome, Edge, Brave (desktop)</Heading>
          <p>
            Open{" "}
            <code className="font-mono text-[0.82rem] break-all">
              chrome://settings/searchEngines
            </code>
            . Click <em>Add</em> next to “Site search” and paste the Search URL (cookie-backed or
            private keyed template with <code className="font-mono text-[0.82rem]">%s</code>), then
            choose <em>Make default</em>. Automatic OpenSearch discovery uses the credential-free
            URL. To remove a private template later, delete it from this same list.
          </p>
        </div>
        <div>
          <Heading className="font-medium text-fg">Waterfox / Firefox (Android)</Heading>
          <p>
            Settings → Search → Default search engine → <em>Add search engine</em>. Name it
            “ze-search” and paste the Search URL (use{" "}
            <code className="font-mono text-[0.82rem]">%s</code> as shown). Add the suggestions URL
            if offered, then select it as default. Remove it from the same menu to stop automatic
            private-template sign-in.
          </p>
        </div>
        <div>
          <Heading className="font-medium text-fg">Waterfox / Firefox (desktop)</Heading>
          <p>
            For the cookie-backed engine, right-click the address bar while on this site and choose{" "}
            <em>Add “ze-search”</em>, then pick it in Settings → Search → Default search engine. For
            a private keyed template (fragments are never included in OpenSearch XML), add a custom
            search engine or keyword bookmark pointing to the private Search URL above.
          </p>
        </div>
      </div>
    </Section>
  );
}
