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
])("%s is worth asking", (q) => expect(mayAskForJapanese(q)).toBe(true));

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
