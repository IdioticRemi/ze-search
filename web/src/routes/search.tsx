import { PlacesCard } from "../components/places-card";
import { useWebPlaces } from "../lib/web-places";
import { localIntent } from "../lib/places";
import { verticalsQuery } from "../lib/available-verticals";
import { HomeAreaHint, PlaceItem, PlacesEmpty } from "../components/places";
import { useAvailableVerticals } from "../lib/available-verticals";
import { useHiddenTabs } from "../lib/device";
import { VERTICALS, supportsLens, type VerticalId } from "../lib/verticals";
import { LensEmpty, SearchAllSites } from "../components/lens-state";
import { VerticalTabs } from "../components/vertical-tabs";
import { keepPreviousData, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import { Clock, Languages, Sparkles } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { AIAnswer } from "../components/ai-answer";
import { SessionErrorScreen, SignInGate } from "../components/auth-views";
import { VideoResults } from "../components/videos";
import { ImageResults } from "../components/images";
import { aiConfigQuery, aiEvidence, aiStatusQuery, isQuestion } from "../lib/ai";
import { useAuthSession } from "../lib/auth";
import { Select } from "../components/select";
import { Logo, SettingsLink } from "../components/chrome";
import {
  AnswerCard,
  DegradedNote,
  ErrorState,
  HiddenResultsNote,
  InfoboxCard,
  CurrencyAnswerCard,
  InstantAnswerCard,
  Pager,
  ResultItem,
  ResultSkeleton,
  SourcesFailure,
} from "../components/results";
import { SearchBox } from "../components/search-box";
import { ApiError } from "../lib/api";
import { hasBang } from "../lib/format";
import { currencyCandidate, deviceContext, instantAnswer } from "../lib/instant";
import {
  DEFAULT_LANGUAGE_VALUE,
  LANGUAGES,
  languageLabel,
  type SearchLanguage,
} from "../lib/languages";
import {
  lensesQuery,
  paywallCheckAllows,
  paywallChecksQuery,
  prefsQuery,
  ratesQuery,
  sameResultScope,
  searchQuery,
  usePrefs,
  videoSearchQuery,
} from "../lib/queries";
import { searchRoute } from "../router";
import { useSiteRules } from "../lib/site-rules";
import { dismissalDomain } from "../lib/site-tags";
import { SiteMenuProvider, SiteRuleNotice } from "../components/site-menu";

const TIME_OPTIONS = [
  { value: "any", label: "Any time" },
  { value: "day", label: "Past day" },
  { value: "week", label: "Past week" },
  { value: "month", label: "Past month" },
  { value: "year", label: "Past year" },
];

/** j/k move focus between results; Enter opens the focused one natively. */
function useResultKeys() {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.ctrlKey || e.metaKey || e.altKey || (e.key !== "j" && e.key !== "k")) return;
      const t = e.target as HTMLElement | null;
      if (t?.closest("input, textarea, select, [contenteditable=true]")) return;
      if (document.querySelector('dialog[open], [role="menu"], [data-popup-open]')) return;
      const links = [...document.querySelectorAll<HTMLAnchorElement>("[data-result-link]")];
      if (links.length === 0) return;
      e.preventDefault();
      const i = links.indexOf(document.activeElement as HTMLAnchorElement);
      const next = e.key === "j" ? Math.min(i + 1, links.length - 1) : Math.max(i - 1, 0);
      links[next].focus();
      links[next].scrollIntoView({ block: "nearest" });
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
}

export function SearchPage() {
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
  const [ownerProfile, setOwnerProfile] = useState<string | null>(
    () => new URLSearchParams(window.location.search).get("_p")?.trim() || null,
  );
  useEffect(() => {
    const qs = new URLSearchParams(window.location.search);
    const bound = qs.get("_p")?.trim();
    if (qs.has("_p")) {
      qs.delete("_p");
      const next = qs.toString();
      const target = next
        ? `/search?${next}${window.location.hash}`
        : `/search${window.location.hash}`;
      // Move the binding into history state in the same step, so a reload
      // before the session loads still carries it (boot prefetch sends it as _p).
      const state = window.history.state as Record<string, unknown> | null;
      window.history.replaceState(bound ? { ...state, zeProfile: bound } : state, "", target);
    }
  }, []);
  // A history entry remembers the profile that created it: Back/Forward can
  // remount this page after a cross-tab switch, and must not replay the query.
  const entryProfile = useRouterState({ select: (s) => s.location.state.zeProfile });
  const owner = entryProfile ?? ownerProfile;
  // Bind this search route to the first authenticated key-mode profile that owns
  // it so a cross-tab switch to Profile B never silently replays Profile A's query.
  if (keyMode && authenticated && session?.profileId && owner === null) {
    setOwnerProfile(session.profileId);
  }
  const sessionProfile = session?.profileId;
  useEffect(() => {
    if (keyMode && owner && sessionProfile && owner !== sessionProfile) {
      // This entry's boot prefetch is bound to the other profile; drop it so a
      // later search for the same query isn't refused as a profile mismatch.
      window.__zeBoot = undefined;
      return;
    }
    if (
      !keyMode ||
      !authenticated ||
      !sessionProfile ||
      (owner ?? sessionProfile) !== sessionProfile
    ) {
      return;
    }
    const state = window.history.state as Record<string, unknown> | null;
    if (state?.zeProfile !== sessionProfile) {
      window.history.replaceState({ ...state, zeProfile: sessionProfile }, "");
    }
  });
  if (waitingForSession) {
    return <div className="min-h-dvh" />;
  }
  if (!modeKnown) {
    return (
      <SessionErrorScreen
        error={authError}
        retrying={authFetching}
        onRetry={() => void refetchAuth()}
      />
    );
  }
  if (keyMode && !authenticated) {
    return (
      <SignInGate
        returnTo={`${window.location.pathname}${window.location.search}`}
        expectedProfile={owner ?? undefined}
      />
    );
  }
  if (owner && keyMode && session?.profileId !== owner) {
    return (
      <div className="safe-area-x flex min-h-dvh flex-col items-center justify-center py-12">
        <div className="w-full max-w-[28rem] space-y-4 rounded-2xl border border-line bg-surface p-6">
          <h1 className="text-base font-semibold text-fg">Session changed</h1>
          <p className="text-sm text-muted">
            Your browser switched to another profile before this search could run.
          </p>
          <Link
            to="/"
            className="inline-flex h-10 items-center rounded-xl bg-fg px-4 text-sm font-medium text-bg pointer-coarse:min-h-11"
          >
            Back to home
          </Link>
        </div>
      </div>
    );
  }
  // Key by profileId so switching profiles remounts search state cleanly.
  return <AuthenticatedSearchPage key={session?.profileId ?? "none"} keyMode={keyMode} />;
}

function AuthenticatedSearchPage({ keyMode }: { keyMode: boolean }) {
  const qc = useQueryClient();
  const params = searchRoute.useSearch();
  const navigate = useNavigate();
  const prefs = usePrefs();
  const { q, time, page, type, lang } = params;
  const lens = supportsLens(type ?? "web") ? params.lens : undefined;
  const lenses = useQuery(lensesQuery);
  const activeLens = lenses.data?.find((item) => String(item.id) === lens);
  const images = type === "images";
  const videos = type === "videos";
  const maps = type === "maps";
  const web = !type || type === "web";
  const available = useAvailableVerticals();
  const availability = useQuery(verticalsQuery);
  const hidden = useHiddenTabs();
  const vertical = VERTICALS.find((v) => v.id === (type ?? "web"))!;
  const aiConfigQ = useQuery({ ...aiConfigQuery, enabled: !keyMode });
  const aiStatusQ = useQuery({ ...aiStatusQuery, enabled: keyMode });
  const prefsQ = useQuery(prefsQuery);
  const aiConfig = aiConfigQ.data;
  const aiStatus = aiStatusQ.data;
  const aiReady = keyMode ? !!aiStatus?.enabled : !!aiConfig?.enabled && !!aiConfig.model;
  const aiModelKey = keyMode ? "" : (aiConfig?.model ?? "");
  const aiReadPages = keyMode ? !!aiStatus?.readPages : !!aiConfig?.readPages;
  // null means a decision still needs data. Any definitive negative releases
  // results immediately; explicit requests don't depend on automatic prefs.
  const explicit = params.ai === "1";
  const wantsAI = web && !page && (explicit || isQuestion(q));
  const configKnown = keyMode
    ? aiStatus !== undefined || aiStatusQ.isFetched || aiStatusQ.isError
    : aiConfig !== undefined || aiConfigQ.isFetched || aiConfigQ.isError;
  const autoAllowed = prefsQ.data?.aiOnQuestion;
  const decision =
    !wantsAI ||
    (configKnown && !aiReady) ||
    (!explicit && (autoAllowed === false || (prefsQ.isFetched && !prefsQ.data)))
      ? false
      : aiReady && (explicit || autoAllowed === true)
        ? true
        : null;
  // Freeze the automatic reservation for this displayed search. Background
  // recovery must not insert a panel above results already on screen.
  const decisionKey = JSON.stringify([q, time, page, params.ai, type, lens, lang]);
  const [panel, setPanel] = useState({ key: decisionKey, decision, asked: false });
  if (panel.key !== decisionKey) {
    setPanel({ key: decisionKey, decision, asked: false });
  } else if (panel.decision === null && decision !== null) {
    setPanel({ ...panel, decision });
  }
  const aiDecided = panel.decision !== null;
  const showAI = aiReady && web && !page && (panel.decision === true || panel.asked);

  const query = useQuery({
    ...searchQuery({
      q,
      page: maps ? undefined : page,
      time: maps ? undefined : time,
      type,
      lens,
      lang,
    }),
    enabled: q.trim() !== "" && !images && !videos,
    placeholderData: (previous, previousQuery) =>
      sameResultScope(previousQuery?.queryKey, lens, lang) ? keepPreviousData(previous) : undefined,
  });
  const { data: cachedData, error, isPending, isFetching, isPlaceholderData, refetch } = query;
  const invalidLens = error instanceof ApiError && error.code === "invalid_lens";
  const data = invalidLens ? undefined : cachedData;
  const siteRules = useSiteRules(
    videos
      ? videoSearchQuery({ q, time, lang }).queryKey
      : searchQuery({ q, page, time, type, lens, lang }).queryKey,
    decisionKey,
  );
  // Keep the displayed infobox and its disclosure stable during background refreshes.
  const hasData = !!data && !isPlaceholderData;
  const [info, setInfo] = useState({
    key: decisionKey,
    loaded: hasData,
    box: hasData ? data.infobox : undefined,
  });
  if (info.key !== decisionKey || (!info.loaded && hasData)) {
    setInfo({ key: decisionKey, loaded: hasData, box: hasData ? data.infobox : undefined });
  }
  const infobox = web && info.key === decisionKey ? info.box : undefined;
  const evidence = data && !isPlaceholderData ? aiEvidence(data.results) : undefined;
  const paywallAllowed =
    (web || type === "news") && paywallCheckAllows(prefsQ.data?.articlePaywallCheck, type ?? "web");
  const paywallHandles = useMemo(() => {
    if (!paywallAllowed || !hasData || !aiDecided || !data) return [];
    const seen = new Set<string>();
    for (const r of data.results) {
      if (r.paywallCheck && !seen.has(r.paywallCheck)) {
        seen.add(r.paywallCheck);
        if (seen.size >= 3) break;
      }
    }
    return [...seen];
  }, [paywallAllowed, hasData, aiDecided, data]);
  const paywallScope = JSON.stringify([
    q,
    page ?? "",
    time ?? "",
    type ?? "",
    lens ?? "",
    lang ?? "",
  ]);
  const paywallChecksQ = useQuery({
    ...paywallChecksQuery(paywallHandles, paywallScope),
    enabled:
      paywallAllowed && paywallHandles.length > 0 && !isFetching && !error && !siteRules.saving,
  });
  useEffect(() => {
    if (!paywallAllowed) {
      void qc.cancelQueries({ queryKey: ["paywall-checks"] });
    }
  }, [paywallAllowed, qc]);
  const restrictedHandles = useMemo(
    () => new Set(paywallAllowed ? (paywallChecksQ.data?.restricted ?? []) : []),
    [paywallAllowed, paywallChecksQ.data],
  );
  // Computed during render, so the card is in the first paint above the skeletons.
  const local = useMemo(() => {
    if (!web || page || lens || hasBang(q)) return null;
    const ctx = deviceContext();
    const answer = instantAnswer(q, ctx);
    return { ctx, answer, currency: answer ? null : currencyCandidate(q) };
  }, [q, web, page, lens]);
  const instant = local?.answer ?? null;
  // Rates are only requested for a currency query, and never with the setting off.
  const currencyOn = prefsQ.data?.currencyRates;
  const currency = currencyOn === false ? null : (local?.currency ?? null);
  const ratesQ = useQuery({ ...ratesQuery, enabled: !!currency && currencyOn === true });
  const isLocal = !lens && web && !page && !showAI && params.ai !== "1" && localIntent(q);
  const lookup = isLocal && prefsQ.data?.placesInWeb === true && available.includes("maps");
  const reservePlaces =
    isLocal &&
    prefsQ.data?.placesInWeb !== false &&
    (available.includes("maps") || !availability.isFetched);
  const webPlaces = useWebPlaces(q, lang, lookup, reservePlaces, hasData && aiDecided);
  const placeCard = (
    <PlacesCard
      key={JSON.stringify([q, lang ?? ""])}
      q={q}
      lang={lang}
      places={webPlaces.places}
      pending={webPlaces.pending}
      hint={webPlaces.hint}
      newTab={prefs.openInNewTab}
    />
  );

  useEffect(() => {
    document.title = q ? `${q} – ze-search` : "ze-search";
  }, [q]);
  useResultKeys();
  useEffect(() => {
    if (!q.trim()) void navigate({ to: "/", replace: true });
  }, [q, navigate]);

  if (!q.trim()) return null;

  const stale = isFetching && isPlaceholderData;
  const errMsg =
    error instanceof ApiError
      ? error.message
      : error
        ? "Something went wrong while searching."
        : "";
  const contents = (
    <div className="min-h-dvh">
      <h1 className="sr-only">Search results for &quot;{q}&quot;</h1>
      <header className="sticky top-0 z-20 border-b border-line bg-bg">
        <div className="safe-area-x group/header mx-auto flex max-w-[80rem] items-center gap-3 py-2.5 [--page-gutter:0.75rem] sm:[--page-gutter:1.5rem] md:gap-8">
          <div className="shrink-0 max-md:group-has-[textarea:focus]/header:hidden md:w-40">
            <Logo />
          </div>
          <div className="min-w-0 flex-1 md:max-w-[44rem]">
            <SearchBox key={q} initial={q} type={type} lens={lens} />
          </div>
          <div className="ml-auto">
            <SettingsLink />
          </div>
        </div>
      </header>

      <div className="safe-area-x mx-auto flex max-w-[80rem] gap-8 pt-4 pb-16 sm:[--page-gutter:1.5rem]">
        <div aria-hidden className="hidden shrink-0 md:block md:w-40" />
        <div className={`min-w-0 flex-1 ${images ? "" : "md:max-w-[44rem]"}`}>
          <div className="mb-3 flex min-h-11 flex-wrap items-center gap-2 sm:gap-3">
            <VerticalTabs
              q={q}
              time={time}
              lens={lens}
              lang={lang}
              active={type ?? "web"}
              available={available}
              hidden={hidden}
            />
            {vertical.time && (
              <Select
                label="Time range"
                value={time ?? "any"}
                onChange={(v) =>
                  void navigate({
                    to: "/search",
                    search: { q, time: v === "any" ? undefined : v, type, lens, lang },
                  })
                }
                items={TIME_OPTIONS}
                icon={<Clock aria-hidden className="size-3.5" />}
                triggerClassName={
                  time
                    ? "border-link/40 bg-link/8 font-medium text-link hover:border-link/60"
                    : "text-fg-soft"
                }
              />
            )}
            <Select<typeof DEFAULT_LANGUAGE_VALUE | SearchLanguage>
              label="Results language"
              value={lang ?? DEFAULT_LANGUAGE_VALUE}
              valueLabel={
                lang ? (
                  languageLabel(lang)
                ) : prefsQ.data ? (
                  <>
                    <span>{languageLabel(prefsQ.data.language)}</span>
                    <span className="sr-only"> (default)</span>
                  </>
                ) : (
                  "Language"
                )
              }
              onChange={(value) =>
                void navigate({
                  to: "/search",
                  search: {
                    q,
                    time: vertical.time ? time : undefined,
                    type,
                    lens,
                    lang: value === DEFAULT_LANGUAGE_VALUE ? undefined : value,
                  },
                })
              }
              items={[
                {
                  value: DEFAULT_LANGUAGE_VALUE,
                  label: prefsQ.data
                    ? `Use my default (${languageLabel(prefsQ.data.language)})`
                    : "Use my default",
                },
                ...LANGUAGES,
              ]}
              icon={<Languages aria-hidden className="size-3.5 shrink-0" />}
              triggerClassName={
                lang
                  ? "max-w-full border-link/40 bg-link/8 font-medium text-link hover:border-link/60"
                  : "max-w-full text-fg-soft"
              }
            />
            {supportsLens(type ?? "web") && !!lenses.data?.length && (
              <Select
                label="Lens"
                value={lens ?? "all"}
                onChange={(value) =>
                  void navigate({
                    to: "/search",
                    search: { q, time, type, lens: value === "all" ? undefined : value, lang },
                  })
                }
                items={[
                  { value: "all", label: "All sites" },
                  ...lenses.data.map((item) => ({ value: String(item.id), label: item.name })),
                ]}
                triggerClassName={
                  lens
                    ? "max-w-full border-link/40 bg-link/8 font-medium text-link hover:border-link/60"
                    : "text-fg-soft"
                }
              />
            )}
            {lens && <SearchAllSites q={q} time={time} type={type} lang={lang} />}
            {aiReady && web && !showAI && !page && data && data.results.length > 0 && (
              <button
                type="button"
                onClick={() => setPanel((p) => ({ ...p, asked: true }))}
                className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-line px-3 text-sm text-fg-soft hover:border-line-strong hover:text-fg pointer-coarse:min-h-11"
              >
                <Sparkles aria-hidden className="size-3.5 text-accent" />
                Ask AI
              </button>
            )}
            {data && !stale && !images && (
              <span className="ml-auto hidden text-[0.8125rem] text-muted tabular-nums sm:inline">
                {data.tookMs > 0 ? `${(data.tookMs / 1000).toFixed(2)} s` : "cached"}
              </span>
            )}
          </div>

          {images ? (
            <ImageResults
              q={q}
              lens={lens}
              lensName={activeLens?.name}
              lang={lang}
              time={time}
              img={params.img}
              ip={params.ip}
              newTab={prefs.openInNewTab}
            />
          ) : videos ? (
            <VideoResults
              key={JSON.stringify([q, time, lang])}
              q={q}
              time={time}
              lang={lang}
              newTab={prefs.openInNewTab}
              favicons={prefs.favicons}
              siteRules={siteRules}
              editsDisabled={!prefsQ.data}
            />
          ) : (
            <>
              <p className="sr-only" role="status" aria-live="polite">
                {isPending ? "Searching…" : data ? `${data.results.length} results` : ""}
              </p>

              {instant && (
                <div className="mb-6">
                  <InstantAnswerCard answer={instant} />
                </div>
              )}
              {currency && local && (
                <div className="mb-6">
                  <CurrencyAnswerCard
                    query={currency}
                    rates={ratesQ.data}
                    failed={ratesQ.isError || prefsQ.isError}
                    ctx={local.ctx}
                  />
                </div>
              )}

              {showAI && (
                <AIAnswer
                  key={JSON.stringify([q, time, lens, lang, aiModelKey, evidence])}
                  params={{ q, time, lens, lang }}
                  ready={!!data && !isPlaceholderData && !isFetching && !siteRules.pending}
                  evidence={evidence}
                  favicons={prefs.favicons}
                  newTab={prefs.openInNewTab}
                  model={aiModelKey}
                  readPages={aiReadPages}
                />
              )}

              {webPlaces.visible && <div className="mb-6 xl:hidden">{placeCard}</div>}

              {infobox && aiDecided && (
                <div className="mb-6 xl:hidden">
                  <InfoboxCard
                    key={decisionKey}
                    box={infobox}
                    newTab={prefs.openInNewTab}
                    compact
                  />
                </div>
              )}

              <main className={`min-w-0 transition-opacity ${stale ? "opacity-50" : ""}`}>
                <SiteRuleNotice siteRules={siteRules} />
                {(isPending || !aiDecided) && <ResultSkeleton />}

                {error && !data && aiDecided && (
                  <ErrorState
                    title={invalidLens ? "This lens is unavailable" : undefined}
                    message={errMsg}
                    onRetry={invalidLens ? undefined : () => void refetch()}
                    retrying={isFetching}
                  />
                )}

                {data && aiDecided && (
                  <div className="flex flex-col gap-[calc(var(--ze-result-gap)-1.25rem)]">
                    {data.corrections.length > 0 && (
                      <p className="text-[0.95rem] text-fg-soft">
                        Did you mean{" "}
                        <Link
                          to="/search"
                          search={{ q: data.corrections[0], time, type, lens, lang }}
                          className="font-medium text-link italic hover:underline"
                        >
                          {data.corrections[0]}
                        </Link>
                        ?
                      </p>
                    )}

                    {/* SearXNG's calculator, unit and currency plugins would repeat it. */}
                    {web && !instant && !currency && data.answers.length > 0 && (
                      <AnswerCard answers={data.answers} />
                    )}

                    {data.results.length === 0 ? (
                      data.degraded.length > 0 && !data.hidden ? (
                        <SourcesFailure
                          items={data.degraded}
                          onRetry={() => void refetch()}
                          retrying={isFetching}
                        />
                      ) : data.hidden > 0 ? (
                        <p className="py-6 text-sm text-muted">
                          Results were hidden by your site rules.{" "}
                          <a href="/settings#domains" className="text-link hover:underline">
                            Review site rules
                          </a>
                          .
                        </p>
                      ) : lens ? (
                        <LensEmpty
                          q={q}
                          time={time}
                          type={type}
                          lens={lens}
                          lang={lang}
                          name={activeLens?.name ?? "this lens"}
                        />
                      ) : maps ? (
                        data.hint === "home_area_required" ? (
                          <HomeAreaHint />
                        ) : (
                          <PlacesEmpty q={q} lang={lang} />
                        )
                      ) : (
                        <EmptyState type={type} q={q} time={time} lang={lang} hasPage={!!page} />
                      )
                    ) : (
                      data.results.map((r) =>
                        r.kind === "place" && r.place ? (
                          <PlaceItem key={r.id} result={r} newTab={prefs.openInNewTab} />
                        ) : (
                          <ResultItem
                            key={r.id}
                            result={r}
                            query={q}
                            news={type === "news"}
                            restricted={
                              !!r.paywallCheck &&
                              restrictedHandles.has(r.paywallCheck) &&
                              !dismissalDomain(r.host, "paywall", siteRules.sites)
                            }
                            favicons={prefs.favicons}
                            newTab={prefs.openInNewTab}
                          />
                        ),
                      )
                    )}

                    {data.suggestions.length > 0 && (
                      <section aria-labelledby="related" className="border-t border-line pt-5">
                        <h2 id="related" className="mb-3 text-sm font-medium text-fg-soft">
                          Related searches
                        </h2>
                        <ul className="flex flex-wrap gap-2">
                          {data.suggestions.slice(0, 8).map((s) => (
                            <li key={s}>
                              <Link
                                to="/search"
                                search={{ q: s, time, type, lens, lang }}
                                className="inline-flex items-center rounded-full border border-line bg-surface px-3 py-1.5 text-sm text-fg-soft hover:border-line-strong hover:text-fg pointer-coarse:min-h-11"
                              >
                                {s}
                              </Link>
                            </li>
                          ))}
                        </ul>
                      </section>
                    )}

                    {!maps && (
                      <Pager
                        type={type}
                        q={q}
                        time={time}
                        lens={lens}
                        lang={lang}
                        prev={data.prev}
                        next={data.next}
                      />
                    )}
                    {(data.results.length > 0 || data.hidden > 0) && (
                      <DegradedNote items={data.degraded} />
                    )}
                    <HiddenResultsNote hidden={data.hidden} />
                  </div>
                )}
              </main>
            </>
          )}
        </div>
        {(infobox || webPlaces.visible) && web && (
          <aside className="hidden w-80 shrink-0 pt-14 xl:block">
            <div className="sticky top-24 space-y-6">
              {webPlaces.visible && placeCard}
              {infobox && <InfoboxCard box={infobox} newTab={prefs.openInNewTab} />}
            </div>
          </aside>
        )}
      </div>
    </div>
  );
  return videos ? (
    contents
  ) : (
    <SiteMenuProvider
      key={decisionKey}
      query={q}
      siteRules={siteRules}
      disabled={stale || !prefsQ.data}
      findResult={(id) => {
        const index = data?.results.findIndex((row) => row.id === id) ?? -1;
        if (!data || index < 0) return;
        const result = data.results[index];
        const original = result.originalIndex;
        // Hidden rows can explain a move up by at most their count.
        const moved =
          original !== undefined && (index > original || original - index > data.hidden);
        return { result, index: moved ? index : undefined };
      }}
    >
      {contents}
    </SiteMenuProvider>
  );
}

function EmptyState({
  q,
  time,
  lang,
  hasPage,
  type,
}: {
  q: string;
  time?: string;
  lang?: SearchLanguage;
  hasPage: boolean;
  type?: VerticalId;
}) {
  return (
    <div className="py-6">
      <p className="text-fg">
        {hasPage ? "No more results for " : "No results for "}
        <span className="font-semibold">“{q}”</span>
      </p>
      <ul className="mt-3 list-disc space-y-1 pl-5 text-sm text-muted">
        {time && (
          <li>
            <Link to="/search" search={{ q, type, lang }} className="text-link hover:underline">
              Search any time
            </Link>{" "}
            instead of the selected range.
          </li>
        )}
        {lang && (
          <li>
            <Link to="/search" search={{ q, type, time }} className="text-link hover:underline">
              Use my default language
            </Link>{" "}
            instead of the selected language.
          </li>
        )}
        <li>Try fewer or more general words.</li>
        <li>Check the spelling.</li>
        {type === "news" && (
          <li>
            <Link to="/search" search={{ q, time, lang }} className="text-link hover:underline">
              Search Web
            </Link>
          </li>
        )}
      </ul>
    </div>
  );
}
