import { expect, test } from "vite-plus/test";
import { mayAskForJapanese } from "./japanese";

// Everything the server's rules accept (TestRecognize) must get through.
test.each([
  "猫",
  " 猫？ ",
  "「駅」",
  "Tシャツ",
  "人々",
  "ﾗｰﾒﾝ",
  "arigatou",
  "Ohayō",
  "konnichiwa",
  "shimbun",
  "matcha",
  "kitte",
  "shinkansen",
  "kin'en",
  "good morning in japanese",
  "Good Morning In Japanese?",
  "how to say thank you in japanese",
  'translate "good night" into japanese',
  "japanese for cat",
  "猫 in english",
  "neko in english",
  "ohayo\u0304",
  "「 arigatou 」",
  "gummooningu",
  "waffuru",
  "burijji",
  "cyotto",
  "jidzuki",
])("%s is worth asking", (q) => expect(mayAskForJapanese(q)).toBe(true));

test("long input that almost matches is rejected quickly", () => {
  const start = performance.now();
  for (const part of ["na", "tsu", "mma", "nna", "kka", "nya"]) {
    expect(mayAskForJapanese(`${part.repeat(120)}x`)).toBe(false);
  }
  expect(performance.now() - start).toBeLessThan(500);
});

test.each([
  "",
  "cat",
  "neko",
  "rust axum",
  "weather",
  "github",
  "!w 猫",
  "東京 天気",
  "japanesefood",
  "https://example.com",
  "猫".repeat(401),
])("%s is an ordinary search", (q) => expect(mayAskForJapanese(q)).toBe(false));
