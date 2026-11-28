import type { SetupState } from "../gen/api";
import { ApiError, getSetupState, openSetupLink } from "./api";
import { parseTokenFragment } from "./auth";

// The link token is read once, before the first render, and stripped from the
// address bar so it never lands in history, bookmarks or screenshots.
let pendingLinkToken = "";
/** Captures a #t= link token; reports whether one was found. */
export function takeLinkFragment(): boolean {
  const token = parseTokenFragment(window.location.hash);
  if (!token) return false;
  pendingLinkToken = token;
  try {
    window.history.replaceState(null, "", window.location.pathname);
  } catch {
    /* Best effort. */
  }
  return true;
}

export async function loadSetupState(): Promise<SetupState> {
  const token = pendingLinkToken;
  pendingLinkToken = "";
  let linkError: unknown;
  if (token) {
    try {
      await openSetupLink(token);
    } catch (err) {
      linkError = err;
    }
  }
  try {
    return await getSetupState();
  } catch (err) {
    // Reopening a used link in the tab that already has a session is fine.
    if (linkError && err instanceof ApiError && err.status === 401) throw linkError;
    throw err;
  }
}
