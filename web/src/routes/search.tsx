import { EmptyResults } from "../components/empty-results";
import { PlacesCard } from "../components/places-card";
import { useWebPlaces } from "../lib/web-places";
import { localIntent } from "../lib/places";
import { verticalsQuery } from "../lib/available-verticals";
import { HomeAreaHint, PlaceItem } from "../components/places";
import { MapResults } from "../components/map-results";
import { OpenAtPicker, OpenAtPlaces } from "../components/open-at";
import {
  ActivePlaceFilters,
  PlaceFilterEmpty,
  PlaceFiltersPicker,
} from "../components/place-filters";
import { groupOpenAt, parseOpenAt } from "../lib/opening-hours";
import { useAvailableVerticals, useMapAreaSearchSupported } from "../lib/available-verticals";
import { formatMapBounds, normalizeViewportBounds, parseMapBounds } from "../lib/map-bounds";
import {
  filterPlaces,
  parsePlaceCategory,
  parseRadiusKm,
  placeCategoryOptions,
  type PlaceFilterState,
} from "../lib/place-filters";
import { useHiddenTabs } from "../lib/device";
import { VERTICALS, supportsLens, supportsOmit, type VerticalId } from "../lib/verticals";
import { LensEmpty, SearchAllSites } from "../components/lens-state";
import { VerticalTabs } from "../components/vertical-tabs";
import { SetupGapState } from "../components/setup-gaps";
import { isSetupGap } from "../lib/api";
import { keepPreviousData, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import { Clock, Columns2, Languages, Loader2, MapPin, Sparkles, X } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import type { MapBounds, SearchResponse } from "../gen/api";
import { AIAnswer } from "../components/ai-answer";
import { CompareView } from "../components/compare-view";
import { SessionErrorScreen, SignInGate } from "../components/auth-views";
import { VideoResults } from "../components/videos";
import { ImageResults } from "../components/images";
import { aiConfigQuery, aiEvidence, aiStatusQuery, isQuestion } from "../lib/ai";
import { useAuthSession } from "../lib/auth";
import {
  historyOwnerFromSession,
  recordInitialAddressBarSearch,
  type HistoryOwner,
} from "../lib/history";
import { Select } from "../components/select";
import { AlertsLink, Logo, SavedLink, SettingsLink } from "../components/chrome";
import { WatchButton } from "../components/watch-dialog";
import { PeekPanel } from "../components/peek";
import {
  AnswerCard,
  AttributionNote,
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
import { SavedMatchesCard } from "../components/saved-matches";
import { DefinitionCard, NoDefinition } from "../components/definition-card";
import { JapaneseCard } from "../components/japanese-card";
import { WeatherCard, WeatherNote, WeatherSkeleton } from "../components/weather-card";
import { HeldTranslation, ShowTranslation, TranslationOffer } from "../components/translation";
import { SearchBox, type SearchBoxHandle } from "../components/search-box";
import { ApiError } from "../lib/api";
import { hasBang } from "../lib/format";
import {
  currencyCandidate,
  definitionCandidate,
  deviceContext,
  instantAnswer,
  weatherCandidate,
} from "../lib/instant";
import { weatherView } from "../lib/instant/weather";
import { japaneseQuery, mayAskForJapanese } from "../lib/japanese";
import {
  DEFAULT_LANGUAGE_VALUE,
  LANGUAGES,
  languageLabel,
  type SearchLanguage,
} from "../lib/languages";
import { compareSourcesQuery } from "../lib/compare";
import { coverageSearchParams, removeOmitHost, splitOmitParam } from "../lib/omit";
import {
  lensesQuery,
  paywallCheckAllows,
  paywallChecksQuery,
  prefsQuery,
  definitionQuery,
  ratesQuery,
  sameResultScope,
  searchQuery,
  usePrefs,
  videoSearchQuery,
  weatherForecastQuery,
} from "../lib/queries";
import { searchRoute } from "../router";
import { useSavedMatches } from "../lib/saved";
import { useSiteRules } from "../lib/site-rules";
import { dismissalDomain } from "../lib/site-tags";
import { hasOpenOverlay } from "../lib/overlays";
import { usePeek } from "../lib/peek";
import { SiteMenuProvider, SiteRuleNotice } from "../components/site-menu";

const TIME_OPTIONS = [
  { value: "any", label: "Any time" },
  { value: "day", label: "Past day" },
  { value: "week", label: "Past week" },
  { value: "month", label: "Past month" },
  { value: "year", label: "Past year" },
];

/**
 * j/k move focus between results; Enter opens the focused one natively and p
 * peeks at it. Peek's side panel isn't an overlay: from inside it, the keys
 * continue from the result it shows. Its small-screen sheet is modal and
 * handles the same keys itself.
 */
function useResultKeys() {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.ctrlKey || e.metaKey || e.altKey || !["j", "k", "p"].includes(e.key)) return;
      const t = e.target as HTMLElement | null;
      if (t?.closest("input, textarea, select, [contenteditable=true]")) return;
      if (hasOpenOverlay()) return;
      const active = document.activeElement;
      const row = active?.closest("[data-peek-panel]")
        ? document.querySelector("[data-peeked]")
        : active?.closest("[data-result]");
      if (e.key === "p") {
        const button = row?.querySelector<HTMLButtonElement>("[data-peek]");
        if (!button || e.repeat) return;
        e.preventDefault();
        button.click();
        return;
      }
      const links = [...document.querySelectorAll<HTMLAnchorElement>("[data-result-link]")];
      if (links.length === 0) return;
      e.preventDefault();
      const current = row?.querySelector("[data-result-link]") ?? active;
      const i = links.indexOf(current as HTMLAnchorElement);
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
  return (
    <AuthenticatedSearchPage
      key={session?.profileId ?? "none"}
      keyMode={keyMode}
      historyOwner={historyOwnerFromSession(session)}
    />
  );
}

function AuthenticatedSearchPage({
  keyMode,
  historyOwner,
}: {
  keyMode: boolean;
  historyOwner: HistoryOwner | null;
}) {
  const qc = useQueryClient();
  const params = searchRoute.useSearch();
  const navigate = useNavigate();
  const prefs = usePrefs();
  const { q, time, page, type, lang } = params;
  const lens = supportsLens(type ?? "web") ? params.lens : undefined;
  const omit = supportsOmit(type ?? "web") ? params.omit : undefined;
  const omittedHosts = useMemo(() => splitOmitParam(omit), [omit]);
  const searchBoxRef = useRef<SearchBoxHandle>(null);
  const lenses = useQuery(lensesQuery);
  const activeLens = lenses.data?.find((item) => String(item.id) === lens);
  const images = type === "images";
  const videos = type === "videos";
  const maps = type === "maps";
  const web = !type || type === "web";
  const compare = web && !page && params.compare === "1";
  const compareSourcesQ = useQuery({ ...compareSourcesQuery, enabled: web && !page });
  const canCompare = (compareSourcesQ.data?.sources.length ?? 0) >= 2;
  const rawBbox = maps ? params.bbox : undefined;
  const hasBbox = maps && rawBbox !== undefined;
  const committedBounds = useMemo(() => parseMapBounds(rawBbox), [rawBbox]);
  const invalidBbox = Boolean(hasBbox && !committedBounds);
  const canonicalBbox = committedBounds ? formatMapBounds(committedBounds) : undefined;
  const mapAreaSupported = useMapAreaSearchSupported(maps);
  const [prevMapKey, setPrevMapKey] = useState<string | null>(null);
  const [viewportState, setViewportState] = useState<{
    key: string;
    bounds: MapBounds | null;
    moved: boolean;
    warning: string | null;
  }>({ key: "", bounds: null, moved: false, warning: null });
  const viewportKey = JSON.stringify([q, lang ?? "", canonicalBbox ?? ""]);
  const activeViewport =
    viewportState.key === viewportKey
      ? viewportState
      : { key: viewportKey, bounds: null, moved: false, warning: null };
  const handleBoundsChange = (bounds: MapBounds, moved: boolean) => {
    setViewportState({ key: viewportKey, bounds, moved, warning: null });
  };
  const available = useAvailableVerticals();
  const availability = useQuery(verticalsQuery);
  const hidden = useHiddenTabs();
  const newsAvailable = available.includes("news") && !hidden.includes("news");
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
  const wantsAI = web && !page && !compare && (explicit || (isQuestion(q) && !params.web));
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
  // Keep SiteMenuProvider stable across area-search bbox changes so the
  // Leaflet map instance and viewport never tear down on "Search this area".
  const siteMenuKey = JSON.stringify([q, time, page, params.ai, type, lens, lang, omit]);
  // Freeze the automatic reservation for this displayed search. Background
  // recovery must not insert a panel above results already on screen.
  const decisionKey = JSON.stringify([
    q,
    time,
    page,
    params.ai,
    type,
    lens,
    lang,
    omit,
    canonicalBbox,
    compare,
    params.web,
  ]);
  const [panel, setPanel] = useState({ key: decisionKey, decision, asked: false });
  if (panel.key !== decisionKey) {
    setPanel({ key: decisionKey, decision, asked: false });
  } else if (panel.decision === null && decision !== null) {
    setPanel({ ...panel, decision });
  }
  const aiDecided = panel.decision !== null;
  const showAI = aiReady && web && !page && !compare && (panel.decision === true || panel.asked);

  const query = useQuery({
    ...searchQuery({
      q,
      page: maps ? undefined : page,
      time: maps ? undefined : time,
      type,
      lens,
      lang,
      omit,
      bbox: maps ? canonicalBbox : undefined,
      web: params.web,
    }),
    enabled: q.trim() !== "" && !images && !videos && !invalidBbox && !compare,
    placeholderData: (previous, previousQuery) =>
      !previous?.translation?.held && sameResultScope(previousQuery?.queryKey, lens, lang, omit)
        ? keepPreviousData(previous)
        : undefined,
  });
  const { data: cachedData, error, isPending, isFetching, isPlaceholderData, refetch } = query;
  const retrySearch = () => void refetch();
  const invalidLens = error instanceof ApiError && error.code === "invalid_lens";
  const areaUnsupported = error instanceof ApiError && error.code === "area_search_unsupported";
  const apiInvalidBbox = error instanceof ApiError && error.code === "invalid_bbox";
  const data = invalidLens || invalidBbox ? undefined : cachedData;
  const siteRules = useSiteRules(
    videos
      ? videoSearchQuery({ q, time, lang, web: params.web }).queryKey
      : searchQuery({
          q,
          page,
          time,
          type,
          lens,
          lang,
          omit,
          bbox: maps ? canonicalBbox : undefined,
          web: params.web,
        }).queryKey,
    decisionKey,
  );
  // Keep the displayed infobox and its disclosure stable during background refreshes.
  const hasData = !!data && !isPlaceholderData;
  const translation = hasData ? data.translation : undefined;
  // Nothing was searched: the translation takes the place of the results.
  const held = !!translation?.held;
  const openAtTrigger = useRef<HTMLButtonElement>(null);
  const filtersTrigger = useRef<HTMLButtonElement>(null);
  const [info, setInfo] = useState({
    key: decisionKey,
    loaded: hasData,
    box: hasData ? data.infobox : undefined,
  });
  if (info.key !== decisionKey || (!info.loaded && hasData)) {
    setInfo({ key: decisionKey, loaded: hasData, box: hasData ? data.infobox : undefined });
  }
  const infobox = web && info.key === decisionKey ? info.box : undefined;
  const savedMatches = useSavedMatches({
    searchKey: decisionKey,
    q,
    // Bangs and lenses send the search somewhere specific; the library isn't it.
    eligible: web && !page && !lens && !compare && !hasBang(q),
    results: hasData && aiDecided ? data.results : undefined,
    placeholder: isPlaceholderData,
    omittedHosts,
  });
  const evidence = data && !isPlaceholderData ? aiEvidence(data.results) : undefined;
  const paywallAllowed =
    !compare &&
    (web || type === "news") &&
    paywallCheckAllows(prefsQ.data?.articlePaywallCheck, type ?? "web");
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
    omit ?? "",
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
  const canPeek = !compare && (web || type === "news") && prefsQ.data?.peek === true;
  const peek = usePeek(decisionKey, canPeek);
  // Computed during render, so the card is in the first paint above the skeletons.
  const local = useMemo(() => {
    if (!web || page || lens || compare || hasBang(q)) return null;
    const ctx = deviceContext();
    const answer = instantAnswer(q, ctx);
    const currency = answer ? null : currencyCandidate(q);
    const weather = answer || currency ? null : weatherCandidate(q);
    const define = answer || currency || weather ? null : definitionCandidate(q);
    return { ctx, answer, currency, weather, define };
  }, [q, web, page, lens, compare]);
  const instant = local?.answer ?? null;
  // Rates are only requested for a currency query, and never with the setting off.
  const currencyOn = prefsQ.data?.currencyRates;
  const currency = currencyOn === false ? null : (local?.currency ?? null);
  const ratesQ = useQuery({ ...ratesQuery, enabled: !!currency && currencyOn === true });
  const defineWord = local?.define ?? null;
  const definitionQ = useQuery({ ...definitionQuery(defineWord ?? ""), enabled: !!defineWord });
  // Off by default. The forecast is only requested for a weather query, with a home area.
  const weather = prefsQ.data?.weather ? (local?.weather ?? null) : null;
  const weatherHome = !!weather && !!prefsQ.data?.homeArea;
  const weatherQ = useQuery({ ...weatherForecastQuery(q), enabled: weatherHome });
  const weatherCode = weatherQ.error instanceof ApiError ? weatherQ.error.code : undefined;
  const weatherShown =
    weatherHome && weatherQ.data && !weatherQ.isError ? weatherView(weatherQ.data, weather) : null;
  // A retry keeps the line that offered it, so that nothing moves and focus stays.
  const weatherLoading = weatherHome && weatherQ.isPending && weatherQ.errorUpdateCount === 0;
  const weatherAnswers = weatherShown !== null || weatherLoading;
  // The server decides whether q asks for a Japanese word.
  const japaneseQ = useQuery({
    ...japaneseQuery(q),
    // "meteo" could be romaji too, and one card is enough.
    enabled: !!local && !weather && !(local.weather && prefsQ.isPending) && mayAskForJapanese(q),
  });
  const isLocal =
    !lens &&
    web &&
    !page &&
    !compare &&
    !showAI &&
    params.ai !== "1" &&
    !params.web &&
    localIntent(q);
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
  useEffect(() => {
    if (!q.trim()) return;
    if (recordInitialAddressBarSearch(historyOwner, q)) return;
    if (
      typeof document !== "undefined" &&
      (document as Document & { prerendering?: boolean }).prerendering
    ) {
      const onActivate = () => void recordInitialAddressBarSearch(historyOwner, q);
      document.addEventListener("prerenderingchange", onActivate, { once: true });
      return () => document.removeEventListener("prerenderingchange", onActivate);
    }
  }, [historyOwner, q]);
  useResultKeys();
  useEffect(() => {
    if (!q.trim()) void navigate({ to: "/", replace: true });
  }, [q, navigate]);

  const stale = isFetching && isPlaceholderData;
  const placeActionsDisabled = isPlaceholderData;
  const placeFilterState = useMemo<PlaceFilterState>(
    () =>
      maps
        ? {
            category: parsePlaceCategory(params.category),
            radiusKm: parseRadiusKm(params.radiusKm),
          }
        : {},
    [maps, params.category, params.radiusKm],
  );
  // Track the last fresh Maps response and its active filters so delayed
  // same-scope Maps → Maps loads keep the map, numbered rows, and outgoing
  // visible set intact until the destination response arrives. Cross-vertical
  // or scope-changed placeholders never render a stale map or filter stale rows.
  const [lastMaps, setLastMaps] = useState<{
    data: SearchResponse;
    lens?: string;
    lang?: SearchLanguage;
    omit?: string;
    openAtRaw?: string;
    filterState: PlaceFilterState;
  } | null>(null);
  if (
    maps &&
    hasData &&
    data &&
    (lastMaps?.data !== data ||
      lastMaps.lens !== lens ||
      lastMaps.lang !== lang ||
      lastMaps.omit !== omit ||
      lastMaps.openAtRaw !== params.openAt ||
      lastMaps.filterState.category !== placeFilterState.category ||
      lastMaps.filterState.radiusKm !== placeFilterState.radiusKm)
  ) {
    setLastMaps({
      data,
      lens,
      lang,
      omit,
      openAtRaw: params.openAt,
      filterState: placeFilterState,
    });
  }
  const isMapsPlaceholder =
    maps &&
    isPlaceholderData &&
    !!data &&
    lastMaps?.data === data &&
    lastMaps.lens === lens &&
    lastMaps.lang === lang &&
    lastMaps.omit === omit;
  const effectiveOpenAtRaw = isMapsPlaceholder ? lastMaps.openAtRaw : params.openAt;
  const effectiveOpenAt = useMemo(
    () => (maps ? parseOpenAt(effectiveOpenAtRaw) : null),
    [maps, effectiveOpenAtRaw],
  );
  const effectiveFilterState = isMapsPlaceholder ? lastMaps.filterState : placeFilterState;
  // Only filters/regroups loaded or same-scope Maps placeholder places: openAt,
  // category and radiusKm are never part of the API request or cache key.
  const isPlaceResults =
    maps &&
    (hasData || isMapsPlaceholder) &&
    !!data &&
    data.results.length > 0 &&
    data.results.every((r) => r.kind === "place" && r.place);
  const categoryOptions = useMemo(
    () => (isPlaceResults ? placeCategoryOptions(data.results) : []),
    [isPlaceResults, data],
  );
  const filteredPlaces = useMemo(
    () => (isPlaceResults ? filterPlaces(data.results, effectiveFilterState) : null),
    [isPlaceResults, data, effectiveFilterState],
  );
  const openGroups = useMemo(
    () =>
      effectiveOpenAt && filteredPlaces
        ? groupOpenAt(filteredPlaces.visible, effectiveOpenAt)
        : null,
    [effectiveOpenAt, filteredPlaces],
  );
  const visiblePlaceCount = openGroups
    ? openGroups.open.length + openGroups.unknown.length
    : (filteredPlaces?.visible.length ?? 0);
  if (!q.trim()) return null;
  const hasLocalFilter =
    !!effectiveFilterState.category || effectiveFilterState.radiusKm !== undefined;
  const setMapsParams = (patch: {
    openAt?: string;
    category?: string;
    radiusKm?: PlaceFilterState["radiusKm"];
  }) => {
    if (placeActionsDisabled) return;
    const next: Record<string, unknown> = {
      ...params,
      q,
      type,
      lang,
      openAt: "openAt" in patch ? patch.openAt : params.openAt,
      bbox: maps ? rawBbox : undefined,
    };
    const nextCategory = "category" in patch ? patch.category : placeFilterState.category;
    const nextRadiusKm = "radiusKm" in patch ? patch.radiusKm : placeFilterState.radiusKm;
    if (nextCategory) next.category = nextCategory;
    else delete next.category;
    if (nextRadiusKm) next.radiusKm = nextRadiusKm;
    else delete next.radiusKm;
    void navigate({
      to: "/search",
      search: next as typeof params,
    });
  };
  const setOpenAt = (value: string | undefined) => setMapsParams({ openAt: value });
  const setPlaceFilters = (next: PlaceFilterState) =>
    setMapsParams({ category: next.category, radiusKm: next.radiusKm });
  const clearPlaceFilter = (patch: Partial<PlaceFilterState> & { openAt?: undefined }) => {
    filtersTrigger.current?.focus();
    setMapsParams(patch);
  };
  const clearArea = () => {
    setViewportState({ key: "", bounds: null, moved: false, warning: null });
    void navigate({ to: "/search", search: { ...params, q, type, lang, bbox: undefined } });
  };
  const searchThisArea = () => {
    if (!activeViewport.bounds) return;
    const norm = normalizeViewportBounds(activeViewport.bounds);
    if (!norm.ok) {
      const warning =
        norm.reason === "dateline"
          ? "Area crosses the date line. Zoom in or pan away from 180°."
          : "Zoom out or pan to choose a valid map area.";
      setViewportState((prev) => ({ ...prev, key: viewportKey, warning }));
      return;
    }
    const nextBbox = formatMapBounds(norm.bounds);
    if (nextBbox === canonicalBbox) {
      setViewportState({ key: viewportKey, bounds: norm.bounds, moved: false, warning: null });
      return;
    }
    void navigate({
      to: "/search",
      search: { ...params, q, type: "maps", lang, bbox: nextBbox },
    });
  };
  const searchingArea = Boolean(
    mapAreaSupported && isFetching && canonicalBbox && !activeViewport.moved && !error,
  );
  const showAreaButton = Boolean(
    maps && !activeViewport.warning && mapAreaSupported && (activeViewport.moved || searchingArea),
  );
  const areaToolbar = maps && (
    <>
      {activeViewport.warning ? (
        <div
          role="status"
          aria-live="polite"
          className="rounded-full border border-warn/40 bg-surface px-3.5 py-1.5 text-center text-xs font-medium text-fg shadow-sm"
        >
          {activeViewport.warning}
        </div>
      ) : showAreaButton ? (
        <button
          type="button"
          onClick={searchThisArea}
          disabled={!activeViewport.moved && searchingArea}
          aria-busy={!activeViewport.moved && searchingArea}
          className="inline-flex h-9 cursor-pointer items-center gap-1.5 rounded-full border border-line-strong bg-surface px-4 text-sm font-medium text-fg shadow-md hover:border-link/60 hover:bg-hover disabled:cursor-default disabled:opacity-80 pointer-coarse:min-h-11"
        >
          {!activeViewport.moved && searchingArea ? (
            <Loader2 aria-hidden className="size-3.5 animate-spin text-link" />
          ) : (
            <MapPin aria-hidden className="size-3.5 text-link" />
          )}
          {!activeViewport.moved && searchingArea ? "Searching…" : "Search this area"}
        </button>
      ) : null}
    </>
  );
  const showAreaToolbar = maps && (Boolean(activeViewport.warning) || showAreaButton);
  const mapFitKey = JSON.stringify([q, lang ?? "", Boolean(committedBounds)]);
  const areaActionCls =
    "inline-flex min-h-9 cursor-pointer items-center rounded-lg border border-line bg-surface px-3 text-sm font-medium text-fg-soft hover:border-line-strong hover:bg-hover hover:text-fg pointer-coarse:min-h-11";
  const mapBaseKey = maps ? JSON.stringify([q, lang ?? ""]) : null;
  const keepPlaceholderMap = Boolean(
    maps && isPlaceholderData && (isMapsPlaceholder || prevMapKey === mapBaseKey) && !error,
  );
  const renderSingleMap = Boolean(
    maps &&
    aiDecided &&
    !invalidBbox &&
    !areaUnsupported &&
    !apiInvalidBbox &&
    !(error && isSetupGap(error)) &&
    (committedBounds !== null || isPlaceResults || keepPlaceholderMap),
  );
  if (renderSingleMap && prevMapKey !== mapBaseKey) {
    setPrevMapKey(mapBaseKey);
  } else if (!maps && prevMapKey !== null) {
    setPrevMapKey(null);
  }
  const areaErrorBody =
    invalidBbox || apiInvalidBbox ? (
      <div className="py-6">
        <p className="text-lg font-medium text-fg">This map area isn&apos;t valid</p>
        <p className="mt-1 text-sm text-muted">
          {error instanceof ApiError && apiInvalidBbox
            ? error.message
            : "Bounding-box coordinates must be valid and cannot cross the date line."}
        </p>
        <div className="mt-4 flex flex-wrap gap-2">
          <button type="button" onClick={clearArea} className={areaActionCls}>
            Clear area
          </button>
        </div>
      </div>
    ) : areaUnsupported ? (
      <div className="py-6">
        <p className="text-lg font-medium text-fg">Area search isn&apos;t configured</p>
        <p className="mt-1 text-sm text-muted">
          Add a bounded maps provider (such as a self-hosted Nominatim instance) to search a map
          viewport.
        </p>
        <div className="mt-4 flex flex-wrap gap-2">
          <button type="button" onClick={clearArea} className={areaActionCls}>
            Clear area
          </button>
        </div>
      </div>
    ) : null;
  const errMsg =
    error instanceof ApiError
      ? error.message
      : error
        ? "Something went wrong while searching."
        : "";
  const editQuery = () => {
    searchBoxRef.current?.focus();
  };
  const omittedCount = data?.omitted ?? 0;

  const contents = (
    <div className="min-h-dvh">
      <h1 className="sr-only">Search results for &quot;{q}&quot;</h1>
      <header className="sticky top-0 z-20 border-b border-line bg-bg">
        <div className="safe-area-x group/header mx-auto flex max-w-[80rem] items-center gap-3 py-2.5 [--page-gutter:0.75rem] sm:[--page-gutter:1.5rem] md:gap-8">
          <div className="shrink-0 max-md:group-has-[form:focus-within]/header:hidden md:w-40">
            <Logo />
          </div>
          <div className="min-w-0 flex-1 md:max-w-[44rem]">
            <SearchBox
              ref={searchBoxRef}
              key={q}
              initial={q}
              type={type}
              lens={lens}
              historyOwner={historyOwner}
              disableSuggest={compare}
            />
          </div>
          <div className="ml-auto flex">
            <SavedLink />
            <AlertsLink />
            <SettingsLink />
          </div>
        </div>
      </header>

      <div className="safe-area-x mx-auto flex max-w-[80rem] gap-8 pt-4 pb-16 sm:[--page-gutter:1.5rem]">
        <div
          aria-hidden
          className={`hidden shrink-0 ${compare ? "" : peek.current ? "md:block md:w-40 lg:max-xl:hidden" : "md:block md:w-40"}`}
        />
        <div className={`min-w-0 flex-1 ${images || maps || compare ? "" : "md:max-w-[44rem]"}`}>
          {compare ? (
            <main className="min-w-0">
              <CompareView
                key={JSON.stringify([q, time ?? "", lang ?? "", lens ?? "", omit ?? ""])}
                q={q}
                time={time}
                lang={lang}
                lens={lens}
                lensName={activeLens?.name}
                omit={omit}
                favicons={prefs.favicons}
                newTab={prefs.openInNewTab}
              />
            </main>
          ) : (
            <>
              <div className="mb-3 flex min-h-11 flex-wrap items-center gap-2 sm:gap-3">
                <VerticalTabs
                  q={q}
                  time={time}
                  lens={lens}
                  lang={lang}
                  omit={omit}
                  web={held ? "1" : undefined}
                  active={type ?? "web"}
                  available={available}
                  hidden={hidden}
                />
                {vertical.time && !held && (
                  <Select
                    label="Time range"
                    value={time ?? "any"}
                    onChange={(v) =>
                      void navigate({
                        to: "/search",
                        search: { q, time: v === "any" ? undefined : v, type, lens, lang, omit },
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
                {maps && (effectiveOpenAt || (isPlaceResults && !error)) && (
                  <OpenAtPicker
                    value={effectiveOpenAtRaw}
                    onChange={setOpenAt}
                    triggerRef={openAtTrigger}
                    disabled={placeActionsDisabled}
                  />
                )}
                {maps && (hasLocalFilter || (isPlaceResults && !error)) && (
                  <PlaceFiltersPicker
                    value={effectiveFilterState}
                    options={categoryOptions}
                    homeArea={prefsQ.data?.homeArea}
                    prefsLoaded={!!prefsQ.data}
                    withDistance={filteredPlaces?.withDistance ?? 0}
                    missingDistance={filteredPlaces?.missingDistance ?? 0}
                    onChange={setPlaceFilters}
                    triggerRef={filtersTrigger}
                    disabled={placeActionsDisabled}
                  />
                )}
                {hasBbox && (
                  <button
                    type="button"
                    onClick={clearArea}
                    className="inline-flex h-9 max-w-full cursor-pointer items-center gap-1.5 rounded-lg border border-link/40 bg-link/8 px-3 text-sm font-medium text-link hover:border-link/60 pointer-coarse:min-h-11"
                  >
                    <span>Clear area</span>
                    <X aria-hidden className="size-3.5 shrink-0" />
                  </button>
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
                  onChange={(value) => {
                    const next: Record<string, unknown> = {
                      ...(maps ? params : {}),
                      q,
                      time: vertical.time ? time : undefined,
                      type,
                      lens,
                      lang: value === DEFAULT_LANGUAGE_VALUE ? undefined : value,
                      omit,
                      openAt: params.openAt,
                    };
                    if (placeFilterState.category) next.category = placeFilterState.category;
                    else delete next.category;
                    if (placeFilterState.radiusKm) next.radiusKm = placeFilterState.radiusKm;
                    else delete next.radiusKm;
                    void navigate({
                      to: "/search",
                      search: next as typeof params,
                    });
                  }}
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
                    held
                      ? "hidden!"
                      : lang
                        ? "max-w-full border-link/40 bg-link/8 font-medium text-link hover:border-link/60"
                        : "max-w-full text-fg-soft"
                  }
                />
                {supportsLens(type ?? "web") && !held && !!lenses.data?.length && (
                  <Select
                    label="Lens"
                    value={lens ?? "all"}
                    onChange={(value) =>
                      void navigate({
                        to: "/search",
                        search: {
                          q,
                          time,
                          type,
                          lens: value === "all" ? undefined : value,
                          lang,
                          omit,
                        },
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
                {lens && <SearchAllSites q={q} time={time} type={type} lang={lang} omit={omit} />}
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
                {canCompare && web && !page && !held && (
                  <Link
                    to="/search"
                    search={{ q, time, lens, lang, omit, compare: "1" }}
                    className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-line px-3 text-sm text-fg-soft hover:border-line-strong hover:text-fg pointer-coarse:min-h-11"
                  >
                    <Columns2 aria-hidden className="size-3.5 text-muted" />
                    Compare
                  </Link>
                )}
                {(web || type === "news") && !page && !hasBang(q) && data && !stale && !held && (
                  <WatchButton query={q} vertical={type === "news" ? "news" : "web"} />
                )}
                {data && !stale && !images && !held && (
                  <span className="ml-auto hidden text-[0.8125rem] text-muted tabular-nums sm:inline">
                    {data.tookMs > 0 ? `${(data.tookMs / 1000).toFixed(2)} s` : "cached"}
                  </span>
                )}
              </div>
              {omittedHosts.length > 0 && (
                <div
                  role="group"
                  aria-label="Excluded sites"
                  className="mb-3 flex flex-wrap items-center gap-2"
                >
                  {omittedHosts.map((host) => (
                    <Link
                      key={host}
                      to="/search"
                      search={{
                        q,
                        page,
                        time: vertical.time ? time : undefined,
                        type,
                        lens,
                        lang,
                        omit: removeOmitHost(omit, host),
                      }}
                      className="inline-flex h-9 max-w-full items-center gap-1.5 rounded-lg border border-link/40 bg-link/8 px-3 text-sm font-medium text-link hover:border-link/60 pointer-coarse:min-h-11"
                    >
                      <span className="min-w-0 truncate">Excluding {host}</span>
                      <span className="sr-only">, remove</span>
                      <X aria-hidden className="size-3.5 shrink-0" />
                    </Link>
                  ))}
                </div>
              )}

              {maps && filteredPlaces && hasLocalFilter && (
                <ActivePlaceFilters
                  value={effectiveFilterState}
                  visibleCount={visiblePlaceCount}
                  totalCount={filteredPlaces.total}
                  homeArea={prefsQ.data?.homeArea}
                  withDistance={filteredPlaces.withDistance}
                  disabled={placeActionsDisabled}
                  onClearCategory={() => clearPlaceFilter({ category: undefined })}
                  onClearRadius={() => clearPlaceFilter({ radiusKm: undefined })}
                  onClearAll={() => clearPlaceFilter({ category: undefined, radiusKm: undefined })}
                />
              )}

              {images ? (
                <ImageResults
                  onEditQuery={editQuery}
                  q={q}
                  lens={lens}
                  lensName={activeLens?.name}
                  lang={lang}
                  time={time}
                  web={params.web}
                  img={params.img}
                  ip={params.ip}
                  newTab={prefs.openInNewTab}
                />
              ) : videos ? (
                <VideoResults
                  onEditQuery={editQuery}
                  key={JSON.stringify([q, time, lang, params.web])}
                  q={q}
                  time={time}
                  web={params.web}
                  lang={lang}
                  newTab={prefs.openInNewTab}
                  favicons={prefs.favicons}
                  siteRules={siteRules}
                  editsDisabled={!prefsQ.data}
                />
              ) : (
                <>
                  <p className="sr-only" role="status" aria-live="polite">
                    {isPending
                      ? "Searching…"
                      : filteredPlaces?.noMatches
                        ? `No places match your filters (0 of ${filteredPlaces.total})`
                        : openGroups && filteredPlaces
                          ? `${hasLocalFilter ? `Showing ${visiblePlaceCount} of ${filteredPlaces.total} places. ` : ""}${openGroups.open.length} open, ${openGroups.unknown.length} with unknown hours, ${openGroups.closed} closed hidden`
                          : filteredPlaces && hasLocalFilter
                            ? `Showing ${filteredPlaces.visible.length} of ${filteredPlaces.total} places`
                            : data && !held
                              ? `${data.results.length} results`
                              : ""}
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

                  {defineWord && !!definitionQ.data?.groups.length && (
                    <div className="mb-6">
                      <DefinitionCard key={defineWord} definition={definitionQ.data} />
                    </div>
                  )}

                  {/* A phrase is more likely a search that happens to start with "define". */}
                  {defineWord &&
                    !/\s/.test(defineWord) &&
                    definitionQ.data?.groups.length === 0 && (
                      <div className="mb-6">
                        <NoDefinition word={defineWord} />
                      </div>
                    )}

                  {/* Turned off on another device: no card, like here. */}
                  {weather && local && !held && weatherCode !== "weather_disabled" && (
                    <div className="mb-6">
                      {!weatherHome || weatherCode === "home_area_required" ? (
                        <WeatherNote reason="home" />
                      ) : weatherShown && weatherQ.data ? (
                        <WeatherCard
                          forecast={weatherQ.data}
                          view={weatherShown}
                          when={weather}
                          locale={local.ctx.locale}
                          deviceZone={local.ctx.timeZone}
                        />
                      ) : weatherLoading ? (
                        <WeatherSkeleton />
                      ) : (
                        <WeatherNote
                          reason="unavailable"
                          retrying={weatherQ.isFetching}
                          onRetry={() => void weatherQ.refetch()}
                        />
                      )}
                    </div>
                  )}

                  {!!local && !weather && !held && !!japaneseQ.data?.entries.length && (
                    <div className="mb-6">
                      <JapaneseCard key={q} entries={japaneseQ.data.entries} />
                    </div>
                  )}

                  {/* The dictionary has answered already, in English or Japanese. */}
                  {web &&
                    translation &&
                    !held &&
                    !japaneseQ.isLoading &&
                    (!japaneseQ.data?.entries.length || !["en", "ja"].includes(translation.to)) && (
                      <div className="mb-6">
                        <TranslationOffer key={q} translation={translation} />
                      </div>
                    )}

                  {showAI && !held && (
                    <AIAnswer
                      key={JSON.stringify([q, time, lens, lang, omit, aiModelKey, evidence])}
                      params={{ q, time, lens, lang, omit, web: params.web }}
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
                    {translation &&
                      held &&
                      (web ? (
                        <HeldTranslation
                          key={q}
                          translation={translation}
                          search={{ q, time, lens, lang, omit }}
                        />
                      ) : (
                        <ShowTranslation q={q} />
                      ))}
                    {(isPending || !aiDecided) && !held && !invalidBbox && !renderSingleMap && (
                      <ResultSkeleton />
                    )}

                    {invalidBbox && aiDecided && areaErrorBody}

                    {error && !data && !invalidBbox && aiDecided && isSetupGap(error) && (
                      <SetupGapState error={error} q={q} type={type} />
                    )}
                    {error &&
                      !data &&
                      !invalidBbox &&
                      aiDecided &&
                      !isSetupGap(error) &&
                      !renderSingleMap &&
                      (areaErrorBody ?? (
                        <ErrorState
                          title={invalidLens ? "This lens is unavailable" : undefined}
                          message={errMsg}
                          onRetry={invalidLens ? undefined : retrySearch}
                          retrying={isFetching}
                        />
                      ))}

                    {renderSingleMap && (
                      <MapResults
                        key={JSON.stringify([data?.query ?? q, lang ?? ""])}
                        results={filteredPlaces ? filteredPlaces.visible : []}
                        groups={filteredPlaces ? openGroups : null}
                        committedBounds={committedBounds}
                        fitKey={mapFitKey}
                        isPlaceholder={isPlaceholderData}
                        keepMap={committedBounds !== null || keepPlaceholderMap}
                        onBoundsChange={handleBoundsChange}
                        toolbar={showAreaToolbar ? areaToolbar : undefined}
                        newTab={prefs.openInNewTab}
                      >
                        <div className="space-y-3">
                          {error && (
                            <div className="space-y-3">
                              <ErrorState
                                message={errMsg}
                                onRetry={retrySearch}
                                retrying={isFetching}
                              />
                              {hasBbox && (
                                <button type="button" onClick={clearArea} className={areaActionCls}>
                                  Clear area
                                </button>
                              )}
                            </div>
                          )}
                          {!data || (isPlaceholderData && !isPlaceResults) ? (
                            !error && <ResultSkeleton />
                          ) : data.results.length === 0 ? (
                            !error &&
                            (data.degraded.length > 0 && !data.hidden && !omittedCount ? (
                              <div className="space-y-3">
                                <SourcesFailure
                                  items={data.degraded}
                                  onRetry={retrySearch}
                                  retrying={isFetching}
                                />
                                {hasBbox && (
                                  <button
                                    type="button"
                                    onClick={clearArea}
                                    className={areaActionCls}
                                  >
                                    Clear area
                                  </button>
                                )}
                              </div>
                            ) : data.hint === "home_area_required" ? (
                              <HomeAreaHint />
                            ) : (
                              <div className="py-6 [overflow-wrap:anywhere]">
                                <p className="text-lg text-fg">
                                  No places found in this area for{" "}
                                  <span className="font-semibold">&ldquo;{q}&rdquo;</span>
                                </p>
                                <p className="mt-1 text-sm text-muted">
                                  Move or zoom out on the map and search again, or clear the area
                                  filter.
                                </p>
                                <div className="mt-4 flex flex-wrap gap-2">
                                  <button
                                    type="button"
                                    onClick={clearArea}
                                    className={areaActionCls}
                                  >
                                    Clear area
                                  </button>
                                  <button
                                    type="button"
                                    onClick={editQuery}
                                    className="inline-flex min-h-9 cursor-pointer items-center rounded-lg border border-line bg-surface px-3 text-sm text-fg-soft hover:border-line-strong hover:bg-hover hover:text-fg pointer-coarse:min-h-11"
                                  >
                                    Edit the search
                                  </button>
                                </div>
                              </div>
                            ))
                          ) : isPlaceResults && filteredPlaces ? (
                            <>
                              {filteredPlaces.noMatches ? (
                                <PlaceFilterEmpty
                                  value={effectiveFilterState}
                                  filtered={filteredPlaces}
                                  homeArea={prefsQ.data?.homeArea}
                                  hasOpenAt={!!effectiveOpenAt}
                                  disabled={placeActionsDisabled}
                                  onClearCategory={() => clearPlaceFilter({ category: undefined })}
                                  onClearRadius={() => clearPlaceFilter({ radiusKm: undefined })}
                                  onClearAll={() =>
                                    clearPlaceFilter({
                                      category: undefined,
                                      radiusKm: undefined,
                                      openAt: undefined,
                                    })
                                  }
                                />
                              ) : openGroups && effectiveOpenAt ? (
                                <OpenAtPlaces
                                  groups={openGroups}
                                  at={effectiveOpenAt}
                                  newTab={prefs.openInNewTab}
                                  disabled={placeActionsDisabled}
                                  onClear={() => {
                                    // The clear button unmounts; keep keyboard focus on the persistent trigger.
                                    openAtTrigger.current?.focus();
                                    setOpenAt(undefined);
                                  }}
                                />
                              ) : (
                                filteredPlaces.visible.map((r) => (
                                  <PlaceItem key={r.id} result={r} newTab={prefs.openInNewTab} />
                                ))
                              )}
                              <DegradedNote items={data.degraded} />
                            </>
                          ) : (
                            <ResultSkeleton />
                          )}
                        </div>
                      </MapResults>
                    )}

                    {!renderSingleMap && data && aiDecided && !held && (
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

                        {/* SearXNG's calculator, unit, currency and weather plugins would repeat it. */}
                        {web &&
                          !instant &&
                          !currency &&
                          !weatherAnswers &&
                          data.answers.length > 0 && <AnswerCard answers={data.answers} />}

                        {savedMatches && (
                          <SavedMatchesCard matches={savedMatches} newTab={prefs.openInNewTab} />
                        )}

                        {data.results.length === 0 ? (
                          data.degraded.length > 0 && !data.hidden && !omittedCount ? (
                            <SourcesFailure
                              items={data.degraded}
                              onRetry={retrySearch}
                              retrying={isFetching}
                            />
                          ) : omittedCount > 0 ? (
                            <OmittedEmpty
                              q={q}
                              page={page}
                              time={time}
                              type={type}
                              lens={lens}
                              lang={lang}
                              hosts={omittedHosts}
                              hasHidden={data.hidden > 0}
                              onEditQuery={editQuery}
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
                              omit={omit}
                              name={activeLens?.name ?? "this lens"}
                            />
                          ) : maps ? (
                            data.hint === "home_area_required" ? (
                              <HomeAreaHint />
                            ) : (
                              <EmptyResults type="maps" q={q} lang={lang} onEditQuery={editQuery} />
                            )
                          ) : (
                            <EmptyResults
                              type={type}
                              q={q}
                              page={page}
                              time={time}
                              lang={lang}
                              omit={omit}
                              omittedHosts={omittedHosts}
                              onEditQuery={editQuery}
                            />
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
                                peeked={peek.current?.result.id === r.id}
                                onPeek={canPeek ? peek.load : undefined}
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
                            omit={omit}
                            prev={data.prev}
                            prevFirst={data.prevFirst}
                            next={data.next}
                          />
                        )}
                        {(data.results.length > 0 || data.hidden > 0 || omittedCount > 0) && (
                          <DegradedNote items={data.degraded} />
                        )}
                        <HiddenResultsNote hidden={data.hidden} />
                        {!maps && <AttributionNote results={data.results} />}
                      </div>
                    )}
                  </main>
                </>
              )}
            </>
          )}
        </div>
        <PeekPanel
          peek={peek}
          results={data?.results.filter((r) => r.kind !== "place") ?? []}
          newTab={prefs.openInNewTab}
        />
        {(infobox || webPlaces.visible) && web && !compare && !peek.current && (
          <aside className="hidden w-80 shrink-0 pt-14 xl:block">
            <div className="sticky top-24 max-h-[calc(100dvh-7rem)] space-y-6 overflow-y-auto">
              {webPlaces.visible && placeCard}
              {infobox && (
                <InfoboxCard key={decisionKey} box={infobox} newTab={prefs.openInNewTab} />
              )}
            </div>
          </aside>
        )}
      </div>
    </div>
  );
  return videos || maps || compare ? (
    contents
  ) : (
    <SiteMenuProvider
      key={siteMenuKey}
      query={q}
      siteRules={siteRules}
      disabled={stale || !prefsQ.data}
      otherCoverage={
        (web || type === "news") && newsAvailable
          ? (result) => coverageSearchParams({ result, time, lang })
          : undefined
      }
      onNavigateSearch={(search) => void navigate({ to: "/search", search })}
      findResult={(id) => {
        const index = data?.results.findIndex((row) => row.id === id) ?? -1;
        if (!data || index < 0) return;
        const result = data.results[index];
        const original = result.originalIndex;
        // Hidden and omitted rows can explain a move up by at most their combined count.
        const moved =
          original !== undefined &&
          (index > original || original - index > data.hidden + (data.omitted ?? 0));
        return { result, index: moved ? index : undefined };
      }}
    >
      {contents}
    </SiteMenuProvider>
  );
}

function OmittedEmpty({
  q,
  page,
  time,
  type,
  lens,
  lang,
  hosts,
  hasHidden,
  onEditQuery,
}: {
  q: string;
  page?: string;
  time?: string;
  type?: VerticalId;
  lens?: string;
  lang?: SearchLanguage;
  hosts: string[];
  hasHidden: boolean;
  onEditQuery: () => void;
}) {
  const siteText = hosts.length === 1 ? hosts[0] : "excluded sites";
  return (
    <div className="py-6">
      <p className="text-fg">
        {hasHidden
          ? "All remaining results on this page were from "
          : "All results on this page were from "}
        <span className="font-semibold">{siteText}</span>.
      </p>
      <div className="mt-2 flex flex-wrap gap-x-4 gap-y-1">
        <Link
          to="/search"
          search={{ q, page, time, type, lens, lang }}
          className="inline-flex min-h-11 items-center text-sm text-link hover:underline"
        >
          {hosts.length === 1 ? "Remove exclusion" : "Remove exclusions"}
        </Link>
        <button
          type="button"
          onClick={onEditQuery}
          className="inline-flex min-h-11 cursor-pointer items-center text-sm text-link hover:underline"
        >
          {type === "news" ? "Edit headline" : "Edit search"}
        </button>
      </div>
    </div>
  );
}
