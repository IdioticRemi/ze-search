import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Search, X } from "lucide-react";
import {
  useEffect,
  useId,
  useImperativeHandle,
  useRef,
  useState,
  type KeyboardEvent,
  type Ref,
} from "react";
import type { Bang } from "../gen/api";
import { fetchSuggestions, lookupBang, searchBangs } from "../lib/api";
import { hasBang } from "../lib/format";
import { usePrefs } from "../lib/queries";
import { Favicon } from "./favicon";

export type SearchBoxHandle = {
  /** Activates a bang (shown as a chip) and focuses the field. */
  insertBang: (trigger: string) => void;
};

type Props = {
  initial?: string;
  size?: "lg" | "md";
  autoFocus?: boolean;
  /** Vertical kept when searching again (e.g. from the images tab). */
  type?: "images";
  ref?: Ref<SearchBoxHandle>;
};

type Option = { kind: "query"; text: string } | { kind: "bang"; bang: Bang };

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
export function SearchBox({ initial = "", size = "md", autoFocus, type, ref }: Props) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const prefs = usePrefs();
  const inputRef = useRef<HTMLInputElement>(null);
  const listId = useId();
  const [value, setValue] = useState(initial);
  const [chip, setChip] = useState<Bang | null>(null);
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(-1);
  // What the user actually typed; arrow keys preview query suggestions in the
  // input without changing the suggestion source.
  const [typed, setTyped] = useState(initial);

  const bangPrefix = chip ? undefined : bangToken(typed);
  const bangMode = bangPrefix !== undefined;
  const debounced = useDebounced(typed.trim(), bangMode ? 50 : 120);
  const debouncedBang = chip ? undefined : bangToken(debounced);

  const suggestEnabled =
    open && !bangMode && prefs.suggestions && debounced.length > 0 && !hasBang(debounced);
  const { data: suggestions = [] } = useQuery({
    queryKey: ["suggest", debounced],
    queryFn: ({ signal }) => fetchSuggestions(debounced, signal),
    enabled: suggestEnabled,
    staleTime: 10 * 60_000,
    placeholderData: (prev) => prev,
  });
  const bangEnabled = open && bangMode && debouncedBang !== undefined;
  const { data: bangs = [] } = useQuery({
    queryKey: ["bangs", "suggest", debouncedBang ?? ""],
    queryFn: ({ signal }) => searchBangs(`!${debouncedBang ?? ""}`, 6, signal),
    enabled: bangEnabled,
    staleTime: 10 * 60_000,
    placeholderData: (prev) => prev,
  });

  const options: Option[] = bangMode
    ? bangEnabled
      ? bangs.map((bang) => ({ kind: "bang", bang }))
      : []
    : suggestEnabled
      ? suggestions.map((text) => ({ kind: "query", text }))
      : [];

  // "/" focuses the search box from anywhere (unless typing in a field).
  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey) return;
      const t = e.target as HTMLElement | null;
      if (t?.closest("input, textarea, select, [contenteditable=true]")) return;
      if (document.querySelector("dialog[open]")) return;
      e.preventDefault();
      inputRef.current?.focus();
      inputRef.current?.select();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const resolveBang = (trigger: string) =>
    qc.fetchQuery({
      queryKey: ["bangs", "lookup", trigger.toLowerCase()],
      queryFn: ({ signal }) => lookupBang(trigger, signal),
      staleTime: 10 * 60_000,
    });

  function activateChip(bang: Bang, rest: string) {
    setChip(bang);
    setValue(rest);
    setTyped(rest);
    setActive(-1);
    setOpen(true);
    requestAnimationFrame(() => {
      inputRef.current?.focus();
      inputRef.current?.setSelectionRange(rest.length, rest.length);
    });
  }

  function update(v: string) {
    setValue(v);
    setTyped(v);
    setActive(-1);
    setOpen(true);
    // "!yt " typed by hand: confirm the trigger, then turn it into a chip.
    const trigger = chip ? undefined : leadingBang(v);
    if (!trigger) return;
    const known = bangs.find((b) => b.trigger === trigger.toLowerCase());
    if (known) {
      activateChip(known, v.replace(/^!\S+\s+/, ""));
      return;
    }
    void resolveBang(trigger).then((bang) => {
      if (!bang) return;
      const input = inputRef.current?.value ?? "";
      // Only if the user hasn't changed the bang in the meantime.
      if (leadingBang(input) === trigger) activateChip(bang, input.replace(/^!\S+\s+/, ""));
    });
  }

  function removeChip(keepTrigger: boolean) {
    if (!chip) return;
    const text = keepTrigger ? `!${chip.trigger}${value ? ` ${value}` : ""}` : value;
    setChip(null);
    setValue(text);
    setTyped(text);
    setActive(-1);
    requestAnimationFrame(() => {
      const caret = keepTrigger ? chip.trigger.length + 1 : 0;
      inputRef.current?.focus();
      inputRef.current?.setSelectionRange(caret, caret);
    });
  }

  useImperativeHandle(ref, () => ({
    insertBang: (trigger) => {
      const rest = typed.replace(/(^|\s)![^\s!]*/g, " ").trim();
      void resolveBang(trigger).then((bang) => {
        if (bang) activateChip(bang, rest);
        else update(`!${trigger} ${rest}`);
      });
    },
  }));

  function submit(q: string) {
    const text = q.trim();
    const query = chip ? `!${chip.trigger}${text ? ` ${text}` : ""}` : text;
    if (!query) return;
    setOpen(false);
    setActive(-1);
    inputRef.current?.blur();
    if (hasBang(query)) {
      // Bangs are resolved by the server with an instant redirect.
      window.location.assign(`/search?q=${encodeURIComponent(query)}`);
      return;
    }
    void navigate({ to: "/search", search: { q: query, type } });
  }

  function choose(o: Option) {
    if (o.kind === "query") {
      setValue(o.text);
      submit(o.text);
      return;
    }
    // The chosen bang becomes the chip; the rest of the text is the query.
    activateChip(o.bang, typed.replace(/(^|\s)![^\s!]*$/, "").trim());
  }

  function onKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    // IME candidate keys belong to the editor, including Safari's confirming Enter.
    if (e.nativeEvent.isComposing || e.keyCode === 229) return;
    const n = options.length;
    const el = e.currentTarget;
    if (e.key === "Backspace" && chip && el.selectionStart === 0 && el.selectionEnd === 0) {
      e.preventDefault();
      removeChip(true);
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      if (n === 0) return;
      e.preventDefault();
      setOpen(true);
      const next =
        e.key === "ArrowDown" ? ((active + 2) % (n + 1)) - 1 : ((active + n + 1) % (n + 1)) - 1;
      setActive(next);
      if (!bangMode) setValue(next === -1 ? typed : (options[next] as { text: string }).text);
    } else if (e.key === "Tab" && bangMode && n > 0 && !e.shiftKey) {
      e.preventDefault();
      choose(options[Math.max(active, 0)]);
    } else if (e.key === "Escape") {
      if (open && n > 0) {
        e.preventDefault();
        setOpen(false);
        setActive(-1);
        setValue(typed);
      } else {
        inputRef.current?.blur();
      }
    } else if (e.key === "Enter") {
      e.preventDefault();
      const o = active >= 0 ? options[active] : undefined;
      if (o?.kind === "bang") choose(o);
      else submit(value);
    }
  }

  const lg = size === "lg";
  const showList = open && options.length > 0;
  const placeholder = chip
    ? `Search ${chip.name}`
    : lg
      ? "Search the web, or type ! for a bang"
      : "Search";

  return (
    <form
      role="search"
      action="/search"
      method="get"
      className="relative w-full"
      onSubmit={(e) => {
        e.preventDefault();
        submit(value);
      }}
    >
      <div
        className={[
          "group flex items-center gap-2.5 border bg-surface transition-[border-color,box-shadow,border-radius]",
          "border-line-strong shadow-[var(--ze-shadow-sm)] focus-within:border-link/55 focus-within:shadow-[var(--ze-shadow-lg)] focus-within:ring-4 focus-within:ring-link/12",
          lg ? "h-14 rounded-2xl pr-2.5 pl-5" : "h-11 rounded-xl pr-1.5 pl-3.5",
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
            title={`Searching ${chip.name} (${chip.domain}). Click or Backspace to remove.`}
            aria-label={`Bang active: ${chip.name}. Remove`}
            className={[
              "group/chip relative -ml-1.5 inline-flex max-w-[45%] shrink-0 items-center gap-1.5 rounded-lg bg-raised pr-2 pl-1.5 font-medium text-fg ring-1 ring-line hover:ring-line-strong pointer-coarse:before:absolute pointer-coarse:before:inset-x-0 pointer-coarse:before:top-1/2 pointer-coarse:before:h-11 pointer-coarse:before:-translate-y-1/2",
              lg ? "h-8 text-[0.95rem]" : "h-7 text-sm",
            ].join(" ")}
          >
            <Favicon host={chip.domain} enabled={prefs.favicons} size="sm" />
            <span className="truncate">{chip.name}</span>
            <X
              aria-hidden
              className="size-3.5 shrink-0 text-muted opacity-60 group-hover/chip:opacity-100"
            />
          </button>
        ) : (
          <Search aria-hidden className="size-[1.1rem] shrink-0 text-muted" />
        )}
        <input
          ref={inputRef}
          name="q"
          type="search"
          role="combobox"
          aria-label={chip ? `Search ${chip.name}` : "Search"}
          aria-expanded={showList}
          aria-controls={listId}
          aria-autocomplete="list"
          aria-activedescendant={active >= 0 && showList ? `${listId}-${active}` : undefined}
          autoComplete="off"
          autoCorrect="off"
          autoCapitalize="off"
          spellCheck={false}
          enterKeyHint={chip ? "go" : "search"}
          autoFocus={autoFocus}
          placeholder={placeholder}
          value={value}
          onChange={(e) => update(e.target.value)}
          onFocus={() => setOpen(true)}
          onBlur={() => setOpen(false)}
          onKeyDown={onKeyDown}
          className={[
            "min-w-0 flex-1 bg-transparent text-fg outline-none placeholder:text-muted focus-visible:outline-none",
            lg ? "text-[1.06rem]" : "text-[0.97rem]",
          ].join(" ")}
        />
        {value || chip ? (
          <button
            type="button"
            aria-label="Clear search"
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => {
              setChip(null);
              update("");
              inputRef.current?.focus();
            }}
            className="relative grid size-8 shrink-0 place-items-center rounded-full text-muted hover:bg-raised hover:text-fg pointer-coarse:before:absolute pointer-coarse:before:top-1/2 pointer-coarse:before:left-1/2 pointer-coarse:before:size-11 pointer-coarse:before:-translate-1/2"
          >
            <X aria-hidden className="size-4" />
          </button>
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

      <ul
        id={listId}
        role="listbox"
        aria-label={bangMode ? "Bangs" : "Suggestions"}
        hidden={!showList}
        className={[
          "absolute inset-x-0 top-full z-30 overflow-hidden border border-t-0 border-link/55 bg-surface pt-1 pb-2",
          // Continue the input's focus ring and shadow around the list, without a seam.
          "shadow-[var(--ze-shadow-lg),0_0_0_4px_color-mix(in_oklab,var(--ze-link)_12%,transparent)] [clip-path:inset(0_-48px_-48px_-48px)]",
          lg ? "rounded-b-2xl" : "rounded-b-xl",
        ].join(" ")}
      >
        <li
          role="presentation"
          aria-hidden
          className={`mb-1 h-px bg-line ${lg ? "mx-5" : "mx-3.5"}`}
        />
        {options.map((o, i) => (
          <li
            key={o.kind === "bang" ? `b:${o.bang.trigger}` : `q:${o.text}`}
            id={`${listId}-${i}`}
            role="option"
            aria-selected={i === active}
            onMouseDown={(e) => e.preventDefault()}
            onMouseEnter={() => setActive(i)}
            onClick={() => choose(o)}
            className={[
              "flex cursor-pointer items-center gap-3 text-fg-soft pointer-coarse:min-h-11",
              lg ? "px-5 py-2" : "px-3.5 py-1.5",
              i === active ? "bg-hover text-fg" : "",
            ].join(" ")}
          >
            {o.kind === "query" ? (
              <>
                {chip ? (
                  <Favicon host={chip.domain} enabled={prefs.favicons} size="sm" />
                ) : (
                  <Search aria-hidden className="size-3.5 shrink-0 text-muted" />
                )}
                <SuggestionText text={o.text} typed={typed.trim()} />
              </>
            ) : (
              <BangOption bang={o.bang} favicons={prefs.favicons} />
            )}
          </li>
        ))}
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
