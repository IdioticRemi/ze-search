import { expect, test } from "vite-plus/test";
import sensitiveQueries from "../../../internal/server/testdata/sensitive-queries.json";
import { looksSensitiveQuery } from "./sensitive";

test("recognises the same credentials as the server", () => {
  for (const q of sensitiveQueries.sensitive) expect(looksSensitiveQuery(q), q).toBe(true);
  for (const q of sensitiveQueries.ordinary) expect(looksSensitiveQuery(q), q).toBe(false);
});
