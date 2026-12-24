import type { VerticalId } from "../lib/verticals";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { ArrowRight, History, Search, X } from "lucide-react";
import {
  useEffect,
  useId,
  useImperativeHandle,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ClipboardEvent,
  type FocusEvent,
  type KeyboardEvent,
  type Ref,
} from "react";
import { flushSync } from "react-dom";
import type { Bang } from "../gen/api";
import { boundSearchURL, fetchSuggestions, searchBangs, searchQueryString } from "../lib/api";
import { hasBang } from "../lib/format";
import {
  clearSearchHistory,
  dedupeRemoteSuggestions,
  matchHistoryEntries,
  recordSearchHistory,
  removeSearchHistoryEntry,
  useSearchHistory,
  type HistoryOwner,
} from "../lib/history";
import {
  currencyCandidate,
  definitionCandidate,
  deviceContext,
  instantAnswer,
} from "../lib/instant";
import { convert } from "../lib/instant/currency";
import { definitionSummary } from "../lib/instant/define";
import { excessChars, tooLongText } from "../lib/query-limit";
import { looksSensitiveQuery } from "../lib/sensitive";
import {
  insertion,
  pasteToHold,
  returnedIn,
  stillHolds,
  type HeldPaste,
  type Insertion,
} from "../lib/held-paste";
import { definitionQuery, prefsQuery, ratesQuery, usePrefs } from "../lib/queries";
import { bangLookupQuery } from "../lib/shortcuts";
import { hasOpenModal } from "../lib/overlays";
import { DefinitionCard } from "./definition-card";
import { Favicon } from "./favicon";
import { PasteOffer, SensitiveWarning } from "./paste-guard";

export type SearchBoxHandle = {
  /** Activates a bang (shown as a chip) and focuses the field. */
  insertBang: (trigger: string) => void;
  /** Drops any bang, keeps the query and focuses the field. */
  clearBang: () => void;
  /** Focuses and selects the search input so the user can edit the query. */
  focus: (options?: { select: boolean }) => void;
};

type Props = {
  initial?: string;
  size?: "lg" | "md";
  autoFocus?: boolean;
  /** Vertical kept when searching again (e.g. from the images tab). */
  type?: VerticalId;
  lens?: string;
  /** Names the lens in the field when nothing else on the page does. */
  lensName?: string;
  /** Strict per-device owner for local search history; null/omitted keeps history disabled. */
  historyOwner?: HistoryOwner | null;
  /** Suppresses upstream /suggest calls (e.g. Compare mode before explicit Run). */
  disableSuggest?: boolean;
  ref?: Ref<SearchBoxHandle>;
};

type Option =
  | { kind: "history"; text: string }
  | { kind: "query"; text: string }
  | { kind: "bang"; bang: Bang };

function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return v;
}

/** The bang being typed at the end of the input ("rust !y" → "y"), if any. */
const bangToken = (s: string) => /(?:^|\s)!([^\s!]*)$/.exec(s)?.[1];
/** Drops a first or last word that is a bang; elsewhere "!" is query text. */
const withoutBang = (s: string) =>
  s
    .trim()
    .replace(/^![^\s!]*(\s+|$)/, "")
    .replace(/(^|\s+)![^\s!]*$/, "");
/** Bangs redirect to another site, so the server's query limit doesn't apply. */
const redirects = (s: string) => {
  const text = s.trim();
  const last = text.slice(text.lastIndexOf(" ") + 1);
  return /^![^\s!]/.test(text) || /^![^\s!]+$/.test(last);
};
/** The server drops `!ai` and searches for the rest itself. */
const withoutAI = (s: string) => {
  const text = s.trim();
  if (/^!ai(?:\s|$)/i.test(text)) return text.slice(3).trim();
  return /\s!ai$/i.test(text.slice(-4)) ? text.slice(0, -4).trim() : text;
};
/** A completed leading bang ("!yt cats" → "yt"), confirmed once a space follows. */
const leadingBang = (s: string) => /^!([^\s!]+)\s/.exec(s)?.[1];

/**
 * Search input with an accessible autocomplete listbox (WAI-ARIA combobox).
 *
 * Bangs: typing `!yt ` (or picking a bang suggestion) turns the bang into a
 * chip at the start of the field, showing the destination's icon and name;
 * the input then only holds the query. Backspace at the start (or tapping
 * the chip) turns the chip back into editable text.
 */
export function SearchBox({
  initial = "",
  size = "md",
  autoFocus,
  type,
  lens,
  lensName,
  historyOwner = null,
  disableSuggest = false,
  ref,
}: Props) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const prefs = usePrefs();
  const history = useSearchHistory(historyOwner);
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const listRef = useRef<HTMLUListElement>(null);
  const listId = useId();
  const [value, setValue] = useState(initial);
  const [chip, setChip] = useState<Bang | null>(null);
  const [open, setOpen] = useState(false);
  const [selectedOption, setSelectedOption] = useState<{
    kind: Option["kind"];
    key: string;
  } | null>(null);
  // Keyboard-previewed option kept separate from hover and base `value` so hovering
  // preserves preview text while cross-tab deletion still reverts to `typed`.
  const [previewOption, setPreviewOption] = useState<{
    kind: Option["kind"];
    key: string;
  } | null>(null);
  const [historyError, setHistoryError] = useState<string | null>(null);
  // Suppress opening the empty recent-searches dropdown on initial autoFocus mount.
  const suppressAutoFocusOpen = useRef(Boolean(autoFocus));
  // Clear after mount commit so a browser that ignores autoFocus doesn't swallow later focus.
  useEffect(() => {
    suppressAutoFocusOpen.current = false;
  }, []);
  // What the user actually typed; arrow keys preview query suggestions in the
  // input without changing the suggestion source.
  const [typed, setTyped] = useState(initial);

  // A pasted error or credential stays in the browser until the user searches.
  const [held, setHeld] = useState<HeldPaste | null>(null);
  // Undo can bring back a paste that was already replaced.
  const pastHeld = useRef<HeldPaste[]>([]);
  const [warning, setWarning] = useState<string | null>(null);
  const holds = useRef(0);
  const pasteRef = useRef<Insertion | null>(null);
  const formRef = useRef<HTMLFormElement>(null);
  const choiceRef = useRef<HTMLButtonElement>(null);
  const offer = held?.offer ?? null;
  const asking = offer !== null || warning !== null;
  const searched = withoutAI(typed);
  const excess = excessChars(searched);
  const tooLong = excess > 0 && !chip && !redirects(searched);
  /** Nothing about the text may leave the browser before it is submitted. */
  const quiet = useMemo(
    () => asking || held !== null || excess > 0 || looksSensitiveQuery(typed),
    [asking, held, excess, typed],
  );

  const bangPrefix = chip ? undefined : bangToken(typed);
  const bangMode = bangPrefix !== undefined;
  const debounced = useDebounced(typed.trim(), bangMode ? 50 : 120);
  const debouncedBang = chip ? undefined : bangToken(debounced);

  const suggestEnabled =
    open &&
    !disableSuggest &&
    !bangMode &&
    prefs.suggestions &&
    debounced.length > 0 &&
    !hasBang(debounced) &&
    !quiet;
  // Until typing pauses, `debounced` is older text that may since have been held or removed.
  const settled = debounced === typed.trim();
  const { data: suggestions = [] } = useQuery({
    queryKey: ["suggest", debounced],
    queryFn: ({ signal }) => fetchSuggestions(debounced, signal),
    enabled: suggestEnabled && settled,
    staleTime: 10 * 60_000,
    placeholderData: (prev) => prev,
  });
  const bangEnabled = open && bangMode && debouncedBang !== undefined && !quiet;
  const { data: bangs = [] } = useQuery({
    queryKey: ["bangs", "suggest", debouncedBang ?? ""],
    queryFn: ({ signal }) => searchBangs(`!${debouncedBang ?? ""}`, 6, signal),
    enabled: bangEnabled && settled,
    staleTime: 10 * 60_000,
    placeholderData: (prev) => prev,
  });

  // Computed on every keystroke; never while a bang is active or being typed.
  // On the results page the card already shows the answer to the unedited query.
  const local = useMemo(
    () =>
      chip ||
      asking ||
      bangMode ||
      typed.trimStart().startsWith("!") ||
      hasBang(typed) ||
      (initial.trim() !== "" && typed.trim() === initial.trim())
        ? null
        : instantAnswer(typed, deviceContext()),
    [typed, chip, asking, bangMode, initial],
  );
  const currency =
    local ||
    chip ||
    quiet ||
    bangMode ||
    hasBang(typed) ||
    (initial.trim() !== "" && typed.trim() === initial.trim())
      ? null
      : currencyCandidate(typed);
  const currencyOn = useQuery(prefsQuery).data?.currencyRates === true;
  // Amount edits reuse one rates query; only a settled currency shape enables it.
  const currencyShape = useDebounced(currency ? `${currency.from}:${currency.to}` : null, 120);
  const rates = useQuery({
    ...ratesQuery,
    enabled:
      open && currencyOn && !!currency && currencyShape === `${currency.from}:${currency.to}`,
  });
  const conversion =
    currency && currencyOn && rates.data ? convert(currency, rates.data, deviceContext()) : null;
  const instant =
    local ??
    (conversion?.ok
      ? conversion.answer
      : conversion
        ? {
            result:
              "missing" in conversion ? `No ECB rate for ${conversion.missing}` : conversion.error,
            detail: undefined,
          }
        : null);
  const defineWord =
    local ||
    currency ||
    chip ||
    quiet ||
    bangMode ||
    hasBang(typed) ||
    (initial.trim() !== "" && typed.trim() === initial.trim())
      ? null
      : definitionCandidate(typed);
  // Looked up once typing pauses; the card is only ever for the current text.
  const settledWord = useDebounced(defineWord, 120);
  const { data: defined } = useQuery({
    ...definitionQuery(settledWord ?? ""),
    enabled: open && !!defineWord && settledWord === defineWord,
  });
  const definition =
    defineWord && settledWord === defineWord && defined?.groups.length ? defined : null;
  // Announce settled answers only, not one per keystroke.
  const announced = useDebounced(
    open && offer
      ? `This looks like an error message. Suggested search: ${offer.query}. Press Enter to choose.`
      : open && tooLong
        ? tooLongText(excess)
        : open && instant
          ? `= ${instant.result}${instant.detail ? `. ${instant.detail}` : ""}`
          : open && definition
            ? definitionSummary(definition)
            : "",
    500,
  );

  const historyEligible =
    open &&
    !asking &&
    !chip &&
    !bangMode &&
    !typed.trimStart().startsWith("!") &&
    !hasBang(typed) &&
    history.enabled &&
    history.entries.length > 0;
  const historyLimit = typed.trim() === "" ? 8 : 5;
  const matchedHistory = useMemo(
    () => (historyEligible ? matchHistoryEntries(history.entries, typed, historyLimit) : []),
    [historyEligible, history.entries, typed, historyLimit],
  );
  const historyOptions = useMemo(
    () => matchedHistory.map((entry) => ({ kind: "history" as const, text: entry.q })),
    [matchedHistory],
  );
  const remoteOptions = useMemo(
    () =>
      suggestEnabled
        ? dedupeRemoteSuggestions(suggestions, matchedHistory).map((text) => ({
            kind: "query" as const,
            text,
          }))
        : [],
    [suggestEnabled, suggestions, matchedHistory],
  );
  const options: Option[] = useMemo(
    () =>
      bangMode
        ? bangEnabled
          ? bangs.map((bang) => ({ kind: "bang" as const, bang }))
          : []
        : [...historyOptions, ...remoteOptions],
    [bangMode, bangEnabled, bangs, historyOptions, remoteOptions],
  );

  const optionKey = (o: Option) => (o.kind === "bang" ? o.bang.trigger : o.text);
  // Derive active index and preview text by { kind, key } so cross-tab edits or expiry
  // never drift the highlight or morph a deleted history preview into a remote duplicate.
  const safeActive = selectedOption
    ? options.findIndex(
        (o) => o.kind === selectedOption.kind && optionKey(o) === selectedOption.key,
      )
    : -1;
  const previewIndex = previewOption
    ? options.findIndex((o) => o.kind === previewOption.kind && optionKey(o) === previewOption.key)
    : -1;
  const displayedValue =
    previewIndex >= 0 && options[previewIndex].kind !== "bang" ? options[previewIndex].text : value;

  useLayoutEffect(() => {
    const input = inputRef.current;
    if (!input) return;
    // Firefox needs an explicit measurement; reset first so short queries shrink.
    const resize = () => {
      input.style.height = "0px";
      const lineHeight = Number.parseFloat(getComputedStyle(input).lineHeight);
      const mobile = window.matchMedia("(width < 640px)").matches;
      input.style.height = `${mobile ? Math.min(Math.max(input.scrollHeight, lineHeight), lineHeight * 4) : lineHeight}px`;
    };
    resize();
    const observer = new ResizeObserver(resize);
    if (input.parentElement) observer.observe(input.parentElement);
    return () => observer.disconnect();
  }, [displayedValue, chip]);

  // "/" focuses the search box from anywhere (unless typing in a field).
  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey) return;
      const t = e.target as HTMLElement | null;
      if (t?.closest("input, textarea, select, [contenteditable=true]")) return;
      if (hasOpenModal()) return;
      e.preventDefault();
      inputRef.current?.focus();
      inputRef.current?.select();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  // Unresolved bangs stay as text, which the server resolves on submit.
  const resolveBang = (trigger: string) =>
    qc.fetchQuery(bangLookupQuery(trigger)).catch(() => null);
  // A slow lookup must not undo a newer choice.
  const latestInsert = useRef(0);

  function activateChip(bang: Bang | null, rest: string) {
    latestInsert.current++;
    setChip(bang);
    setWarning(null);
    setValue(rest);
    setTyped(rest);
    setSelectedOption(null);
    setPreviewOption(null);
    setOpen(true);
    requestAnimationFrame(() => {
      inputRef.current?.focus();
      inputRef.current?.setSelectionRange(rest.length, rest.length);
    });
  }

  function update(raw: string, inputType = "") {
    if (panelRef.current) panelRef.current.scrollTop = 0;
    let v = raw;
    const paste = pasteRef.current;
    pasteRef.current = null;
    // Drops and a phone keyboard's clipboard button insert text without a paste event.
    const caret = inputRef.current?.selectionEnd ?? v.length;
    const edit = paste ?? insertion(displayedValue, v, caret);
    const inserted = paste || edit.text.length >= 8 ? edit : null;
    const undone = inputType.startsWith("history");
    const candidate =
      held ?? (undone ? pastHeld.current.findLast((past) => returnedIn(past, v)) : null);
    // Only what was there before counts, so new text can't match by chance.
    const rest = inserted && !undone ? `${edit.before}\n${edit.after}` : v;
    const earlier = candidate && stillHolds(candidate, rest) ? candidate : null;
    // Replacing text that starts or ends the same makes the edit look shorter than it was,
    // and a path that arrives in one go wasn't typed.
    const replaced = edit.before.length + edit.after.length < displayedValue.length;
    const typing = inputType === "insertCompositionText" || inputType === "insertReplacementText";
    const whole =
      !paste && !earlier && !typing && edit.text.length > 1 && (replaced || /[\\/]/.test(edit.text))
        ? { text: v, before: "", after: "" }
        : null;
    const hold =
      (inserted && pasteToHold(inserted, earlier)) ??
      (whole && pasteToHold(whole, earlier)) ??
      earlier;
    if (hold) holds.current++;
    if (hold && hold !== held) pastHeld.current = [...pastHeld.current.slice(-4), hold];
    setHeld(hold);
    setWarning(null);
    v = v.replace(/[\r\n]+/g, " ");
    setValue(v);
    setTyped(v);
    setSelectedOption(null);
    setPreviewOption(null);
    setOpen(true);
    // "!yt " typed by hand: confirm the trigger, then turn it into a chip.
    const trigger = chip || hold ? undefined : leadingBang(v);
    if (!trigger || looksSensitiveQuery(v)) return;
    const known = bangs.find((b) => b.trigger === trigger.toLowerCase());
    if (known) {
      activateChip(known, v.replace(/^!\S+\s+/, ""));
      return;
    }
    const before = holds.current;
    void resolveBang(trigger).then((bang) => {
      // An offer made in the meantime already includes the bang.
      if (!bang || holds.current !== before) return;
      const input = inputRef.current?.value ?? "";
      // Only if the user hasn't changed the bang in the meantime.
      if (leadingBang(input) === trigger) activateChip(bang, input.replace(/^!\S+\s+/, ""));
    });
  }

  function removeChip(keepTrigger: boolean) {
    if (!chip) return;
    const text = keepTrigger ? `!${chip.trigger}${value ? ` ${value}` : ""}` : value;
    setChip(null);
    setWarning(null);
    setValue(text);
    setTyped(text);
    setSelectedOption(null);
    setPreviewOption(null);
    requestAnimationFrame(() => {
      const caret = keepTrigger ? chip.trigger.length + 1 : 0;
      inputRef.current?.focus();
      inputRef.current?.setSelectionRange(caret, caret);
    });
  }

  useImperativeHandle(ref, () => ({
    clearBang: () => activateChip(null, withoutBang(typed)),
    insertBang: (trigger) => {
      const insert = ++latestInsert.current;
      void resolveBang(trigger).then((bang) => {
        if (insert !== latestInsert.current) return;
        const rest = withoutBang(inputRef.current?.value ?? "");
        activateChip(bang, bang ? rest : `!${trigger} ${rest}`);
      });
    },
    focus: ({ select } = { select: true }) => {
      inputRef.current?.focus();
      if (select) inputRef.current?.select();
      else inputRef.current?.setSelectionRange(displayedValue.length, displayedValue.length);
    },
  }));

  /** Shows the open question and moves to its first button. */
  function ask() {
    flushSync(() => setOpen(true));
    choiceRef.current?.focus();
  }

  function submit(q: string) {
    if (offer) ask();
    else check(q);
  }

  /** Searches unless the text is too long or looks like a credential. */
  function check(q: string) {
    const text = q.trim();
    if (!chip && !redirects(withoutAI(text)) && excessChars(withoutAI(text)) > 0) {
      setOpen(true);
      inputRef.current?.focus();
    } else if (looksSensitiveQuery(text)) {
      setValue(text);
      setTyped(text);
      setSelectedOption(null);
      setPreviewOption(null);
      setWarning(text);
      ask();
    } else send(text);
  }

  function send(text: string) {
    const query = chip ? `!${chip.trigger}${text ? ` ${text}` : ""}` : text;
    if (!query) return;
    setWarning(null);
    setOpen(false);
    setSelectedOption(null);
    setPreviewOption(null);
    setHistoryError(null);
    inputRef.current?.blur();
    if (hasBang(query)) {
      // Bangs are resolved by the server with an instant redirect.
      window.location.assign(boundSearchURL(searchQueryString({ q: query, type, lens })));
      return;
    }
    // Keep the submitted preview in the field when submitting the same route query.
    setValue(text);
    setTyped(text);
    recordSearchHistory(historyOwner, query);
    void navigate({ to: "/search", search: { q: query, type, lens } });
  }

  function keepOriginal() {
    if (held) setHeld({ ...held, offer: null });
    inputRef.current?.focus();
  }

  function onPaste(e: ClipboardEvent<HTMLTextAreaElement>) {
    const el = e.currentTarget;
    pasteRef.current = {
      text: e.clipboardData.getData("text/plain"),
      before: el.value.slice(0, el.selectionStart),
      after: el.value.slice(el.selectionEnd),
    };
    // The change event follows at once; without one, nothing was pasted.
    setTimeout(() => (pasteRef.current = null));
  }

  function closeUnlessInside(e: FocusEvent) {
    if (formRef.current?.contains(e.relatedTarget)) return;
    setOpen(false);
  }

  function hoverOption(o: Option) {
    const key = optionKey(o);
    setSelectedOption((prev) => {
      if (prev?.kind === o.kind && prev.key === key) return prev;
      return { kind: o.kind, key };
    });
  }

  function removeHistoryItem(text: string) {
    const res = removeSearchHistoryEntry(historyOwner, text);
    if (!res.ok) {
      setHistoryError(res.error ?? "Could not remove this entry from browser storage.");
      return;
    }
    setHistoryError(null);
    if (selectedOption?.kind === "history") {
      setSelectedOption(null);
    }
    if (previewOption?.kind === "history") {
      setPreviewOption(null);
    }
  }

  function clearHistoryItems() {
    const res = clearSearchHistory(historyOwner);
    if (!res.ok) {
      setHistoryError(res.error ?? "Could not clear saved history from browser storage.");
      return;
    }
    setHistoryError(null);
    if (selectedOption?.kind === "history") {
      setSelectedOption(null);
    }
    if (previewOption?.kind === "history") {
      setPreviewOption(null);
    }
  }

  function choose(o: Option) {
    if (o.kind === "query" || o.kind === "history") {
      setValue(o.text);
      submit(o.text);
      return;
    }
    // The chosen bang becomes the chip; the rest of the text is the query.
    activateChip(o.bang, typed.replace(/(^|\s)![^\s!]*$/, "").trim());
  }

  function onKeyDown(e: KeyboardEvent<HTMLTextAreaElement>) {
    // IME candidate keys belong to the editor, including Safari's confirming Enter.
    if (e.nativeEvent.isComposing || e.keyCode === 229) return;
    const n = options.length;
    const el = e.currentTarget;
    if (e.key === "Backspace" && chip && el.selectionStart === 0 && el.selectionEnd === 0) {
      e.preventDefault();
      removeChip(true);
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      if (e.shiftKey || e.altKey || e.ctrlKey || e.metaKey) return;
      if (!open) {
        // Suggestions only load while open, so a plain ArrowDown reopens the
        // list (e.g. after Escape); other arrows keep moving the caret.
        if (e.key !== "ArrowDown") return;
        e.preventDefault();
        setOpen(true);
        return;
      }
      if (n === 0) return;
      e.preventDefault();
      const next =
        e.key === "ArrowDown"
          ? ((safeActive + 2) % (n + 1)) - 1
          : ((safeActive + n + 1) % (n + 1)) - 1;
      const nextSel =
        next === -1 ? null : { kind: options[next].kind, key: optionKey(options[next]) };
      setSelectedOption(nextSel);
      setPreviewOption(bangMode ? null : nextSel);
      const list = listRef.current;
      if (list) {
        if (next <= 0) {
          if (panelRef.current) panelRef.current.scrollTop = 0;
        } else {
          list.querySelectorAll('[role="option"]')[next]?.scrollIntoView?.({ block: "nearest" });
        }
      }
    } else if (e.key === "Tab" && bangMode && n > 0 && !e.shiftKey) {
      e.preventDefault();
      choose(options[Math.max(safeActive, 0)]);
    } else if (e.key === "Escape") {
      if (showList) {
        e.preventDefault();
        setOpen(false);
        setSelectedOption(null);
        setPreviewOption(null);
      } else {
        inputRef.current?.blur();
      }
    } else if (e.key === "Enter") {
      e.preventDefault();
      const o = safeActive >= 0 ? options[safeActive] : undefined;
      if (o?.kind === "bang") choose(o);
      else submit(displayedValue);
    }
  }

  const lg = size === "lg";
  const showList =
    open &&
    (asking ||
      tooLong ||
      options.length > 0 ||
      instant !== null ||
      definition !== null ||
      historyError !== null);
  const target = chip ? `Search ${chip.name}` : lensName ? `Search in ${lensName}` : null;
  const placeholder = target ?? (lg ? "Search the web" : "Search");

  return (
    <form
      ref={formRef}
      role="search"
      action="/search"
      method="get"
      className="relative w-full"
      onSubmit={(e) => {
        e.preventDefault();
        submit(displayedValue);
      }}
    >
      <div
        className={[
          "group grid grid-cols-[auto_minmax(0,1fr)_auto] items-start gap-x-2.5 border bg-surface transition-[border-color,box-shadow,border-radius] sm:flex sm:items-center",
          "focus-within:border-link/55 focus-within:shadow-[var(--ze-shadow-lg)] focus-within:ring-4 focus-within:ring-link/12",
          lg
            ? "rounded-2xl py-3.5 pr-2.5 pl-5 sm:h-14 sm:py-0"
            : "rounded-xl py-[9px] pr-1.5 pl-3.5 sm:h-11 sm:py-0",
          lg && chip ? "gap-y-2" : "",
          // The focus may be on the question's buttons, below.
          showList && asking
            ? "border-link/55 shadow-[var(--ze-shadow-lg)] ring-4 ring-link/12"
            : "border-line-strong shadow-[var(--ze-shadow-sm)]",
          showList
            ? "rounded-b-none border-b-transparent [clip-path:inset(-48px_-48px_0_-48px)]"
            : "",
        ].join(" ")}
      >
        {chip ? (
          <button
            type="button"
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => removeChip(true)}
            title={`Searching ${chip.name} (${chip.domain}). Click or press Backspace to edit the shortcut.`}
            aria-label={`Bang active: ${chip.name}. Edit shortcut`}
            className={[
              "group/chip relative -ml-1.5 inline-flex shrink-0 items-center gap-1.5 rounded-lg bg-raised pr-2 pl-1.5 font-medium text-fg ring-1 ring-line hover:ring-line-strong pointer-coarse:before:absolute pointer-coarse:before:inset-x-0 pointer-coarse:before:top-1/2 pointer-coarse:before:h-11 pointer-coarse:before:-translate-y-1/2",
              lg
                ? "col-span-2 row-start-1 h-8 max-w-full justify-self-start text-[0.95rem] sm:max-w-[45%]"
                : "-my-0.5 h-7 text-sm sm:my-0 sm:max-w-[45%]",
            ].join(" ")}
          >
            <Favicon host={chip.domain} enabled={prefs.favicons} size="sm" />
            <span className={lg ? "truncate" : "hidden truncate sm:inline"}>{chip.name}</span>
            <X
              aria-hidden
              className="size-3.5 shrink-0 text-muted opacity-60 group-hover/chip:opacity-100"
            />
          </button>
        ) : (
          <Search
            aria-hidden
            className={`mt-1 size-[1.1rem] shrink-0 text-muted sm:mt-0 ${lg ? "" : "max-sm:hidden"}`}
          />
        )}
        <textarea
          ref={inputRef}
          name="q"
          rows={1}
          role="combobox"
          aria-label={target ?? "Search"}
          aria-keyshortcuts="/"
          aria-expanded={showList && options.length > 0}
          aria-controls={listId}
          aria-autocomplete="list"
          aria-activedescendant={
            safeActive >= 0 && showList ? `${listId}-${safeActive}` : undefined
          }
          aria-describedby={
            showList && tooLong && !asking
              ? `${listId}-long`
              : showList && instant
                ? `${listId}-instant`
                : undefined
          }
          autoComplete="off"
          autoCorrect="off"
          autoCapitalize="off"
          spellCheck={false}
          enterKeyHint={chip ? "go" : "search"}
          autoFocus={autoFocus}
          placeholder={placeholder}
          value={displayedValue}
          aria-invalid={tooLong || undefined}
          onPaste={onPaste}
          onChange={(e) => update(e.target.value, (e.nativeEvent as Partial<InputEvent>).inputType)}
          onFocus={() => {
            if (suppressAutoFocusOpen.current) {
              suppressAutoFocusOpen.current = false;
              return;
            }
            setOpen(true);
          }}
          onPointerDown={() => {
            suppressAutoFocusOpen.current = false;
            if (!open) setOpen(true);
          }}
          onBlur={(e) => {
            suppressAutoFocusOpen.current = false;
            if (asking) closeUnlessInside(e);
            else setOpen(false);
            setSelectedOption(null);
            setPreviewOption(null);
            setHistoryError(null);
          }}
          onKeyDown={onKeyDown}
          className={[
            "block min-w-0 flex-1 resize-none overflow-x-hidden overflow-y-auto [scrollbar-width:none] border-0 bg-transparent p-0 text-fg outline-none placeholder:text-muted focus-visible:outline-none sm:overflow-hidden sm:whitespace-pre",
            lg ? "text-[1.06rem] leading-[26px]" : "text-base leading-6",
            lg && chip ? "col-span-3 row-start-2 sm:order-none" : "",
            !lg && !chip ? "max-sm:col-span-2" : "",
          ].join(" ")}
        />
        {displayedValue || chip ? (
          <div className="col-start-3 row-start-1 -my-1.5 flex shrink-0 items-center gap-1 sm:my-0 pointer-coarse:gap-2">
            <button
              type="button"
              aria-label="Clear search"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => {
                setChip(null);
                update("");
                inputRef.current?.focus();
              }}
              className="relative grid size-8 place-items-center rounded-full text-muted hover:bg-raised hover:text-fg pointer-coarse:before:absolute pointer-coarse:before:inset-y-[-6px] pointer-coarse:before:-inset-x-1"
            >
              <X aria-hidden className="size-4" />
            </button>
            <button
              type="submit"
              aria-label="Submit search"
              disabled={!chip && !displayedValue.trim()}
              onMouseDown={(e) => e.preventDefault()}
              className={`relative grid place-items-center rounded-lg bg-accent text-on-accent hover:brightness-110 disabled:opacity-50 pointer-coarse:before:absolute pointer-coarse:before:-inset-1 ${lg ? "size-9" : "size-8"}`}
            >
              <ArrowRight aria-hidden className="size-5" />
            </button>
          </div>
        ) : (
          !open && (
            <kbd
              aria-hidden
              className="hidden h-6 min-w-6 place-items-center rounded-md border border-line px-1.5 font-mono text-[0.72rem] text-muted sm:grid"
            >
              /
            </kbd>
          )
        )}
      </div>

      <div
        ref={panelRef}
        hidden={!showList}
        className={[
          "absolute inset-x-0 top-full z-30 max-h-[45dvh] overflow-x-hidden overflow-y-auto overscroll-contain border border-t-0 border-link/55 bg-surface pt-1 pb-2",
          // Continue the input's focus ring and shadow around the list, without a seam.
          "shadow-[var(--ze-shadow-lg),0_0_0_4px_color-mix(in_oklab,var(--ze-link)_12%,transparent)] [clip-path:inset(0_-48px_-48px_-48px)]",
          lg ? "rounded-b-2xl" : "rounded-b-xl",
        ].join(" ")}
      >
        <div aria-hidden className={`mb-1 h-px bg-line ${lg ? "mx-5" : "mx-3.5"}`} />
        {warning !== null ? (
          <SensitiveWarning
            lg={lg}
            firstRef={choiceRef}
            onBlur={closeUnlessInside}
            onEdit={() => {
              setWarning(null);
              inputRef.current?.focus();
            }}
            onSearch={() => send(warning)}
          />
        ) : offer ? (
          <PasteOffer
            lg={lg}
            firstRef={choiceRef}
            offer={offer}
            tooLong={tooLong}
            onBlur={closeUnlessInside}
            onLeave={() => inputRef.current?.focus()}
            onSearch={() => {
              setHeld(null);
              setValue(offer.query);
              setTyped(offer.query);
              check(offer.query);
            }}
            onKeep={keepOriginal}
          />
        ) : tooLong ? (
          <p
            id={`${listId}-long`}
            className={`py-1.5 text-sm text-danger ${lg ? "px-5" : "px-3.5"}`}
          >
            {tooLongText(excess)}
          </p>
        ) : null}
        {historyError && (
          <div role="alert" className={`pb-1 text-[0.75rem] text-danger ${lg ? "px-5" : "px-3.5"}`}>
            {historyError}
          </div>
        )}
        {definition && (
          // Buttons keep the focus in the input, so the list stays open.
          <div
            onMouseDown={(e) => e.preventDefault()}
            className={`py-2 ${options.length > 0 ? "mb-1 border-b border-line" : ""} ${lg ? "mx-5" : "mx-3.5"}`}
          >
            <DefinitionCard key={defineWord} definition={definition} compact />
          </div>
        )}
        {historyOptions.length > 0 && (
          <div
            className={`flex items-center justify-between gap-2 pb-1 text-[0.72rem] font-medium text-muted ${lg ? "px-5" : "px-3.5"}`}
          >
            <span id={`${listId}-history-h`}>Recent searches · On this device</span>
            <button
              type="button"
              tabIndex={-1}
              onMouseDown={(e) => e.preventDefault()}
              onClick={clearHistoryItems}
              className="rounded px-1.5 py-0.5 font-medium text-muted hover:bg-raised hover:text-fg pointer-coarse:min-h-11 pointer-coarse:px-2.5"
            >
              Clear all
            </button>
          </div>
        )}
        <ul
          ref={listRef}
          id={listId}
          role="listbox"
          aria-label={bangMode ? "Bangs" : "Suggestions"}
        >
          {instant && (
            // Not an option: arrow keys skip it and Enter still searches. It
            // describes the combobox so screen readers can read it on demand.
            <li
              id={`${listId}-instant`}
              role="presentation"
              data-instant
              onMouseDown={(e) => e.preventDefault()}
              className={[
                "flex flex-wrap items-baseline gap-x-3 gap-y-0.5",
                lg ? "px-5 py-2" : "px-3.5 py-1.5",
                options.length > 0 ? "mb-1" : "",
              ].join(" ")}
            >
              <span className="min-w-0 font-semibold break-words text-fg tabular-nums">
                = {instant.result}
              </span>
              {instant.detail && (
                <span className="min-w-0 text-[0.8125rem] text-muted">{instant.detail}</span>
              )}
            </li>
          )}
          {historyOptions.length > 0 ? (
            <>
              <li role="presentation">
                <div role="group" aria-labelledby={`${listId}-history-h`}>
                  <ul role="presentation">
                    {historyOptions.map((o, i) => (
                      <li
                        key={`h:${o.text}`}
                        role="presentation"
                        className={[
                          "flex items-center gap-1 text-fg-soft pointer-coarse:min-h-11",
                          lg ? "pr-3 pl-5" : "pr-2 pl-3.5",
                          i === safeActive ? "bg-link/10 text-fg" : "",
                        ].join(" ")}
                      >
                        <div
                          id={`${listId}-${i}`}
                          role="option"
                          aria-selected={i === safeActive}
                          onMouseDown={(e) => e.preventDefault()}
                          onMouseMove={() => hoverOption(o)}
                          onClick={() => choose(o)}
                          className={[
                            "flex min-w-0 flex-1 cursor-pointer items-center gap-3",
                            lg ? "py-2" : "py-1.5",
                          ].join(" ")}
                        >
                          <History aria-hidden className="size-3.5 shrink-0 text-muted" />
                          <SuggestionText text={o.text} typed={typed.trim()} />
                        </div>
                        <button
                          type="button"
                          tabIndex={-1}
                          aria-label={`Remove ${o.text} from history`}
                          onMouseDown={(e) => e.preventDefault()}
                          onClick={() => removeHistoryItem(o.text)}
                          className="grid size-7 shrink-0 place-items-center rounded-full text-muted hover:bg-raised hover:text-fg pointer-coarse:size-11"
                        >
                          <X aria-hidden className="size-3.5" />
                        </button>
                      </li>
                    ))}
                  </ul>
                </div>
              </li>
              {remoteOptions.length > 0 && (
                <li role="presentation">
                  <div role="group" aria-labelledby={`${listId}-suggest-h`}>
                    <div
                      id={`${listId}-suggest-h`}
                      className={`mt-1 border-t border-line pt-2 pb-1 text-[0.72rem] font-medium text-muted ${lg ? "mx-5" : "mx-3.5"}`}
                    >
                      Suggestions
                    </div>
                    <ul role="presentation">
                      {remoteOptions.map((o, j) => {
                        const i = historyOptions.length + j;
                        return (
                          <li
                            key={`q:${o.text}`}
                            id={`${listId}-${i}`}
                            role="option"
                            aria-selected={i === safeActive}
                            onMouseDown={(e) => e.preventDefault()}
                            onMouseMove={() => hoverOption(o)}
                            onClick={() => choose(o)}
                            className={[
                              "flex cursor-pointer items-center gap-3 text-fg-soft pointer-coarse:min-h-11",
                              lg ? "px-5 py-2" : "px-3.5 py-1.5",
                              i === safeActive ? "bg-link/10 text-fg" : "",
                            ].join(" ")}
                          >
                            {chip ? (
                              <Favicon host={chip.domain} enabled={prefs.favicons} size="sm" />
                            ) : (
                              <Search aria-hidden className="size-3.5 shrink-0 text-muted" />
                            )}
                            <SuggestionText text={o.text} typed={typed.trim()} />
                          </li>
                        );
                      })}
                    </ul>
                  </div>
                </li>
              )}
            </>
          ) : (
            options.map((o, i) => (
              <li
                key={o.kind === "bang" ? `b:${o.bang.trigger}` : `q:${o.text}`}
                id={`${listId}-${i}`}
                role="option"
                aria-selected={i === safeActive}
                onMouseDown={(e) => e.preventDefault()}
                onMouseMove={() => hoverOption(o)}
                onClick={() => choose(o)}
                className={[
                  "flex cursor-pointer items-center gap-3 text-fg-soft pointer-coarse:min-h-11",
                  lg ? "px-5 py-2" : "px-3.5 py-1.5",
                  i === safeActive ? "bg-link/10 text-fg" : "",
                ].join(" ")}
              >
                {o.kind === "bang" ? (
                  <BangOption bang={o.bang} favicons={prefs.favicons} />
                ) : (
                  <>
                    {chip ? (
                      <Favicon host={chip.domain} enabled={prefs.favicons} size="sm" />
                    ) : (
                      <Search aria-hidden className="size-3.5 shrink-0 text-muted" />
                    )}
                    <SuggestionText text={o.text} typed={typed.trim()} />
                  </>
                )}
              </li>
            ))
          )}
          {bangMode && showList && (
            <li
              role="presentation"
              className={`mt-1 border-t border-line pt-2 text-[0.75rem] text-muted ${lg ? "mx-5" : "mx-3.5"}`}
            >
              Bangs take you straight to that site&apos;s own search ·{" "}
              <kbd className="font-mono">Tab</kbd> completes
            </li>
          )}
        </ul>
      </div>
      <p className="sr-only" aria-live="polite">
        {announced}
      </p>
    </form>
  );
}

function BangOption({ bang, favicons }: { bang: Bang; favicons: boolean }) {
  return (
    <>
      <Favicon host={bang.domain} enabled={favicons} size="sm" cachedOnly />
      <code className="shrink-0 font-mono text-[0.88rem] font-medium text-fg">!{bang.trigger}</code>
      <span className="min-w-0 truncate">{bang.name}</span>
      <span className="ml-auto hidden shrink-0 font-mono text-[0.72rem] text-muted sm:inline">
        {bang.source === "custom" ? "yours" : bang.domain}
      </span>
    </>
  );
}

/** Emphasises the completion part, like most search engines do. */
function SuggestionText({ text, typed }: { text: string; typed: string }) {
  if (typed && text.toLowerCase().startsWith(typed.toLowerCase())) {
    return (
      <span className="truncate">
        {text.slice(0, typed.length)}
        <span className="font-semibold text-fg">{text.slice(typed.length)}</span>
      </span>
    );
  }
  return <span className="truncate">{text}</span>;
}
