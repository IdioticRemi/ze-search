import { expect, test } from "vite-plus/test";
import { definitionCandidate } from "./index";

test.each([
  ["define ephemeral", "ephemeral"],
  ["Define  Ephemeral ", "Ephemeral"],
  ["define: ephemeral", "ephemeral"],
  ["define ephemeral?", "ephemeral"],
  ['define "ice cream"', "ice cream"],
  ["define kick the bucket", "kick the bucket"],
  ["definition of happy", "happy"],
  ["the meaning of life", "life"],
  ["meaning of ice cream", "ice cream"],
  ["happy definition", "happy"],
  ["ice cream definition", "ice cream"],
  ["happy meaning", "happy"],
  ["define señor", "señor"],
  ["define definition", "definition"],
  // Only the shape counts; the dictionary has no such phrase.
  ["define function in python", "function in python"],
])("%j defines %j", (q, word) => {
  expect(definitionCandidate(q)).toBe(word);
});

test.each([
  "",
  "define",
  "definition",
  "meaning",
  "definition of",
  "happy",
  "defined benefit pension",
  "how to define a function",
  "song lyrics meaning",
  "what is the meaning of life",
  "high definition",
  "double meaning",
  "define 42",
  "!w define happy",
  `define ${"a".repeat(81)}`,
])("%j asks for no definition", (q) => {
  expect(definitionCandidate(q)).toBeNull();
});
