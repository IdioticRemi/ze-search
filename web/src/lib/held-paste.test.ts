import { expect, test } from "vite-plus/test";
import { insertedLength, pasteToHold, stillHolds } from "./held-paste";

const error = "Error: boom\n    at load (/home/alice/app.js:1:1)";

test("holds a paste until no piece of it is left", () => {
  const held = pasteToHold({ text: error }, null)!;
  expect(held.offer?.query).toBe("Error: boom");
  for (const left of ["x /home/alice", "boom at load", "alice/app"]) {
    expect(stillHolds(held, left), left).toBe(true);
  }
  for (const left of ["", "boom", "rust axum"]) expect(stillHolds(held, left), left).toBe(false);

  const token = pasteToHold({ text: `ghp_${"F".repeat(24)}` }, held)!;
  expect(token.offer).toBeNull();
  expect(stillHolds(token, "fix ghp_FFF")).toBe(true);
  expect(stillHolds(token, "/home/alice"), "the earlier paste is still held").toBe(true);

  const huge = pasteToHold({ text: `${error}\n`.repeat(1_000) }, null)!;
  expect(stillHolds(huge, "anything")).toBe(true);
  expect(stillHolds(huge, "")).toBe(false);

  expect(pasteToHold({ text: "rust axum router" }, null)).toBeNull();
});

test("measures what one change inserted", () => {
  expect(insertedLength("ab", "axxb")).toBe(2);
  expect(insertedLength("aa", "aaa")).toBe(1);
  expect(insertedLength("abc", "")).toBe(0);
  expect(insertedLength("old", "new text")).toBe(8);
});
