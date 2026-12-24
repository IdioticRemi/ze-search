import { Popover } from "@base-ui/react/popover";
import { useQuery } from "@tanstack/react-query";
import { Loader2 } from "lucide-react";
import { useRef, useState, type KeyboardEvent, type MouseEvent, type ReactNode } from "react";
import type { ReadingsWord, RubyText } from "../gen/api";
import { toggleReadings, useReadings } from "../lib/device";
import { japaneseQuery, mayHaveReadings, readingsQuery } from "../lib/japanese";
import { JapaneseEntries } from "./japanese-card";

// Browsers differ in whether they copy readings, and put them on lines of their
// own when they do. Take the text that is selected without them instead.
document.addEventListener("copy", (e) => {
  const selection = document.getSelection();
  if (e.defaultPrevented || !e.clipboardData || !selection || selection.isCollapsed) return;
  if (e.target instanceof Element && e.target.closest("input, textarea")) return;
  const within = selection.getRangeAt(0).commonAncestorContainer;
  const parent = within instanceof Element ? within : within.parentElement;
  if (![...(parent?.querySelectorAll("rt") ?? [])].some((rt) => selection.containsNode(rt, true)))
    return;
  const root = document.documentElement;
  root.classList.add("copy-without-readings");
  e.clipboardData.setData("text/plain", selection.toString());
  root.classList.remove("copy-without-readings");
  const rich = document.createElement("div");
  rich.append(selection.getRangeAt(0).cloneContents());
  rich.querySelectorAll("rt").forEach((rt) => rt.remove());
  e.clipboardData.setData("text/html", rich.innerHTML);
  e.preventDefault();
});

/**
 * Words with their readings, for inside an element with the class ja-readings.
 * Screen readers know how to read kanji, so they don't get the readings too.
 */
export function Ruby({ parts, shown }: { parts: RubyText[]; shown: boolean }) {
  return parts.map((p, i) =>
    p.reading && shown ? (
      <ruby key={i}>
        {p.text}
        <rt aria-hidden>{p.reading}</rt>
      </ruby>
    ) : (
      p.text
    ),
  );
}

/** Shows or hides readings on this device, wherever there are any. */
export function ReadingsSwitch() {
  const on = useReadings() !== "off";
  return (
    <button
      type="button"
      aria-pressed={on}
      title="Hiragana over kanji"
      onClick={toggleReadings}
      className="inline-flex h-8 shrink-0 items-center rounded-lg border border-line px-2.5 text-sm text-fg-soft hover:bg-raised hover:text-fg aria-pressed:border-link/40 aria-pressed:bg-link/8 aria-pressed:text-link pointer-coarse:min-h-11"
    >
      Readings
    </button>
  );
}

/**
 * Japanese text, with readings while they are switched on. Each word then opens
 * its other readings and meanings. Show a ReadingsSwitch near it.
 */
export function JapaneseText(props: { text: string; className?: string }) {
  // Two components, so switching readings off also ends a request for them.
  return useReadings() !== "off" && mayHaveReadings(props.text) ? (
    <TextWithReadings {...props} />
  ) : (
    <Plain {...props}>{props.text}</Plain>
  );
}

function Plain({ className = "", children }: { className?: string; children: ReactNode }) {
  return (
    <p
      lang="ja"
      data-readings={useReadings()}
      className={`ja-readings [overflow-wrap:anywhere] whitespace-pre-wrap ${className}`}
    >
      {children}
    </p>
  );
}

function TextWithReadings({ text, className }: { text: string; className?: string }) {
  const { data, isError, isFetching, refetch } = useQuery(readingsQuery(text));
  const words = data?.available ? data.words : null;
  return (
    <>
      <Plain className={className}>{words ? <Words key={text} words={words} /> : text}</Plain>
      {!words && (isError || data) && (
        <p className="text-sm text-muted">
          {isError
            ? "The readings couldn't be loaded. "
            : "Readings need the Japanese dictionary, which isn't installed here or is still downloading. "}
          <button
            type="button"
            aria-disabled={isFetching}
            onClick={() => !isFetching && void refetch()}
            className="font-medium text-link hover:underline aria-disabled:opacity-50 pointer-coarse:min-h-11"
          >
            Try again
          </button>
        </p>
      )}
    </>
  );
}

const wordAt = (target: EventTarget | null) =>
  target instanceof Element ? target.closest<HTMLElement>("[data-word]") : null;

/**
 * One tab stop for all words, however many there are; arrow keys move between
 * them. They are inline elements instead of buttons, which can't wrap or be
 * selected as text.
 */
function Words({ words }: { words: ReadingsWord[] }) {
  const box = useRef<HTMLSpanElement>(null);
  const opened = useRef<HTMLElement>(null);
  const pressed = useRef<{ x: number; y: number }>(null);
  const [open, setOpen] = useState<{ lookup: string; anchor: HTMLElement } | null>(null);
  const first = words.findIndex((w) => w.lookup);

  const show = (el: HTMLElement) => {
    const lookup = words[Number(el.dataset.word)].lookup!;
    opened.current = el;
    setOpen((now) => (now?.anchor === el ? null : { lookup, anchor: el }));
  };
  const onClick = (e: MouseEvent) => {
    const el = wordAt(e.target);
    // Selecting a part of a word by dragging ends in a click as well.
    const { x, y } = pressed.current ?? { x: e.clientX, y: e.clientY };
    pressed.current = null;
    if (el && Math.hypot(e.clientX - x, e.clientY - y) < 5) show(el);
  };
  const onKeyDown = (e: KeyboardEvent) => {
    const el = wordAt(e.target);
    if (!el || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
    const all = [...box.current!.querySelectorAll<HTMLElement>("[data-word]")];
    const at = all.indexOf(el);
    const to = {
      ArrowRight: at + 1,
      ArrowLeft: at - 1,
      Home: 0,
      End: all.length - 1,
    }[e.key];
    if (to !== undefined) all[to]?.focus();
    else if (e.key === "Enter" || e.key === " ") show(el);
    else return;
    e.preventDefault();
  };

  return (
    <>
      <span
        ref={box}
        onPointerDown={(e) => {
          pressed.current = { x: e.clientX, y: e.clientY };
        }}
        onClick={onClick}
        onKeyDown={onKeyDown}
        onFocus={(e) => {
          // Not state: a long text would render again on every key.
          const el = wordAt(e.target);
          if (!el) return;
          box.current!.querySelector('[data-word][tabindex="0"]')?.setAttribute("tabindex", "-1");
          el.setAttribute("tabindex", "0");
        }}
      >
        {words.map((w, i) =>
          w.lookup ? (
            <span
              key={i}
              role="button"
              data-word={i}
              // Without it, some screen readers pause at every reading.
              aria-label={w.ruby.map((r) => r.text).join("")}
              tabIndex={i === first ? 0 : -1}
              aria-haspopup="dialog"
              className="cursor-pointer rounded-sm decoration-line-strong decoration-dotted underline-offset-4 hover:underline"
            >
              <Ruby parts={w.ruby} shown />
            </span>
          ) : (
            <Ruby key={i} parts={w.ruby} shown />
          ),
        )}
      </span>
      <Popover.Root
        open={!!open}
        onOpenChange={(next, { event }) => {
          const pressedWord =
            event.type !== "keydown" && box.current?.contains(wordAt(event.target));
          // A press on a word is handled above, whether it closes or switches.
          if (next || pressedWord) return;
          setOpen(null);
          // Base UI doesn't give the focus back after a switch to another word.
          if (event.type === "keydown") opened.current?.focus();
        }}
      >
        <Popover.Portal>
          <Popover.Positioner
            anchor={open?.anchor}
            side="bottom"
            align="start"
            sideOffset={4}
            collisionPadding={12}
            className="z-50 outline-none"
          >
            <Popover.Popup
              finalFocus={opened}
              className="max-h-[min(24rem,var(--available-height))] w-[21rem] max-w-[calc(100vw-1.5rem)] overflow-y-auto overscroll-contain rounded-xl border border-line-strong bg-surface p-4 text-fg shadow-[var(--ze-shadow-lg)] outline-none"
            >
              {open && <Lookup key={open.lookup} word={open.lookup} />}
            </Popover.Popup>
          </Popover.Positioner>
        </Popover.Portal>
      </Popover.Root>
    </>
  );
}

function Lookup({ word }: { word: string }) {
  const { data, isError, isFetching, refetch } = useQuery(japaneseQuery(word));
  return (
    <>
      <Popover.Title className="sr-only">
        <span lang="ja">{word}</span> in the dictionary
      </Popover.Title>
      {data?.entries.length ? (
        <JapaneseEntries entries={data.entries} readingsSwitch={false} />
      ) : isFetching ? (
        <p role="status" className="flex items-center gap-1.5 text-sm text-muted">
          <Loader2 aria-hidden className="size-3.5 animate-spin" /> Looking it up…
        </p>
      ) : isError ? (
        <p role="alert" className="text-sm">
          The dictionary couldn&apos;t be reached.{" "}
          <button
            type="button"
            onClick={() => void refetch()}
            className="font-medium text-link hover:underline pointer-coarse:min-h-11"
          >
            Try again
          </button>
        </p>
      ) : (
        <p className="text-sm text-muted">
          <span lang="ja">{word}</span> isn&apos;t in the dictionary.
        </p>
      )}
    </>
  );
}
