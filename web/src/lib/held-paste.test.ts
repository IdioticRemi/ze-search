import { expect, test } from "vite-plus/test";
import { insertion, pasteToHold, returnedIn, stillHolds } from "./held-paste";

const error = "Error: boom\n    at load (/home/alice/app.js:1:1)";
const pasted = (text: string, before = "", after = "") => ({ text, before, after });

test("holds a paste until no piece of it is left", () => {
  const held = pasteToHold(pasted(error), null)!;
  expect(held.offer?.query).toBe("Error: boom");
  for (const left of ["x /home/alice", "boom     at load", "alice/app"]) {
    expect(stillHolds(held, left), left).toBe(true);
  }
  for (const left of ["", "boom", "rust axum"]) expect(stillHolds(held, left), left).toBe(false);

  const token = pasteToHold(pasted(`ghp_${"F".repeat(24)}`), held)!;
  expect(token.offer).toBeNull();
  expect(stillHolds(token, "fix ghp_FFF")).toBe(true);
  expect(stillHolds(token, "/home/alice"), "the earlier paste is still held").toBe(true);

  const huge = pasteToHold(pasted(`${error}\n`.repeat(1_000)), null)!;
  expect(stillHolds(huge, "anything")).toBe(true);
  expect(stillHolds(huge, "")).toBe(false);

  const labelled = pasteToHold(pasted("example-private-value", "password: "), null)!;
  expect(stillHolds(labelled, "example-private-value")).toBe(true);
  const short = pasteToHold(pasted("q4Z9p", "password: "), null)!;
  expect(stillHolds(short, "q4Z9")).toBe(true);
  expect(stillHolds(short, "cats")).toBe(false);
  expect(stillHolds(pasteToHold(pasted("password: q4Z9p"), null)!, "q4Z9p")).toBe(true);
  // Text that isn't a known error has no offer, but isn't used for suggestions either.
  for (const text of ["Dear Jane,\nsee you", "open /home/alice/notes"]) {
    expect(pasteToHold(pasted(text), null), text).toMatchObject({ offer: null });
  }
  expect(returnedIn(huge, "an ordinary search")).toBe(false);
  expect(pasteToHold(pasted(`!gh ${error}`), null)?.offer?.query).toBe("!gh Error: boom");
  expect(pasteToHold(pasted("rust axum router"), null)).toBeNull();
});

test("finds what one edit inserted", () => {
  expect(insertion("ab", "axxb", 3)).toEqual(pasted("xx", "a", "b"));
  expect(insertion("Error: a", "Error: bError: a", 8)).toEqual(pasted("Error: b", "", "Error: a"));
  expect(insertion("fix ", "fix Error: b", 12)).toEqual(pasted("Error: b", "fix "));
  expect(insertion("abc", "", 0)).toEqual(pasted(""));
});
