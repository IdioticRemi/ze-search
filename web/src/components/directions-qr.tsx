import { X } from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState, type RefObject } from "react";
import { encode } from "uqr";
import { linkProps } from "../lib/links";

/** Dark modules as one SVG path; `size` includes a four-module quiet zone. */
function qrPath(text: string) {
  const { data, size } = encode(text, { ecc: "M", border: 4 });
  let d = "";
  data.forEach((row, y) => {
    for (let x = 0; x < size; x++) {
      if (!row[x]) continue;
      let end = x;
      while (row[end + 1]) end++;
      d += `M${x} ${y}h${end - x + 1}v1H${x}z`;
      x = end;
    }
  });
  return { d, size };
}

function tryQrPath(text: string) {
  try {
    return qrPath(text);
  } catch {
    return null;
  }
}

/** Hands a place's coordinate-only directions link to a phone. Built on the
 * device: nothing is fetched and no map provider is contacted until the
 * phone scans the code or the link is activated. */
export function DirectionsQrDialog({
  name,
  url,
  newTab,
  returnFocus,
  onClose,
}: {
  name: string;
  url: string;
  newTab: boolean;
  returnFocus: RefObject<HTMLElement | null>;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const id = useId();
  const [copy, setCopy] = useState("");
  const qr = useMemo(() => tryQrPath(url), [url]);

  useEffect(() => {
    const d = ref.current;
    const trigger = returnFocus.current;
    if (!d) return;
    if (!d.open) d.showModal();
    return () => {
      if (d.open) d.close();
      // The menu trigger is inert while the modal is open, so focus it after closing.
      trigger?.focus();
    };
  }, [returnFocus]);

  const copyLink = () => {
    if (!navigator.clipboard?.writeText) return setCopy("Couldn't copy link");
    navigator.clipboard.writeText(url).then(
      () => setCopy("Link copied"),
      () => setCopy("Couldn't copy link"),
    );
  };

  return (
    <dialog
      ref={ref}
      aria-labelledby={`${id}-title`}
      aria-describedby={`${id}-hint`}
      onClose={onClose}
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
      onClick={(e) => {
        if (e.target === ref.current) onClose();
      }}
      className="m-auto w-[min(20rem,calc(100vw-2rem))] max-w-none rounded-2xl border border-line bg-surface p-0 text-fg shadow-(--ze-shadow-lg) backdrop:bg-bg/80"
    >
      <div className="flex flex-col items-center gap-3 p-4 pt-3">
        <div className="flex w-full items-center justify-between gap-2">
          <h2 id={`${id}-title`} className="font-medium">
            Directions on your phone
          </h2>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close"
            className="-mr-2 grid size-11 shrink-0 place-items-center rounded-lg text-muted hover:bg-hover hover:text-fg"
          >
            <X aria-hidden className="size-5" />
          </button>
        </div>
        <p className="-mt-3 w-full text-sm break-words text-fg-soft">{name}</p>
        {qr ? (
          <>
            <svg
              role="img"
              aria-label="QR code for Google Maps directions"
              viewBox={`0 0 ${qr.size} ${qr.size}`}
              shapeRendering="crispEdges"
              className="size-60 rounded-lg bg-qr-light forced-color-adjust-none"
            >
              <path d={qr.d} className="fill-qr-dark" />
            </svg>
            <p id={`${id}-hint`} className="text-sm">
              Scan to open Google Maps directions
            </p>
          </>
        ) : (
          <p
            id={`${id}-hint`}
            className="grid size-60 place-items-center rounded-lg border border-line p-4 text-center text-sm text-muted"
          >
            Couldn't create the QR code. Open or copy the Google Maps directions link below.
          </p>
        )}
        <a
          href={url}
          {...linkProps(newTab)}
          className="flex min-h-11 w-full items-center text-xs break-all text-link hover:underline"
        >
          {url}
        </a>
        <div className="flex w-full flex-wrap items-center gap-x-3 gap-y-1">
          <button
            type="button"
            onClick={copyLink}
            className="inline-flex min-h-11 items-center rounded-lg border border-line-strong px-3 text-sm hover:bg-hover"
          >
            Copy directions link
          </button>
          <p role="status" className="text-xs text-muted">
            {copy}
          </p>
        </div>
      </div>
    </dialog>
  );
}
