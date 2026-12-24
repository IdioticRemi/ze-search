import { expect, test } from "vite-plus/test";
import { clipQuery } from "./translate";

const long = "a secret phrase that goes on, ".repeat(30);

test("long searches are cut, except translation requests, whose ending says what they are", () => {
  expect(clipQuery("cats")).toBe("cats");
  expect(clipQuery(long)).toHaveLength(512);
  for (const q of [
    `translate ${long} to japanese`,
    `Please translate ${long} into French?`,
    `traduis ${long} en japonais`,
    `vertaal ${long} naar het japans`,
    `übersetze ${long} ins Japanische`,
    `${long} in japanese`,
    `${long} en français`,
    `${long} in het nederlands`,
    `${long} auf japanisch übersetzen`,
    `${"猫".repeat(600)} in english`,
  ]) {
    expect(clipQuery(q)).toBe(q);
  }
});
