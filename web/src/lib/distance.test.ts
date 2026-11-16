import { expect, test } from "vite-plus/test";
import { formatDistance } from "./distance";

test.each([
  [undefined, ""],
  [0, "0 m"],
  [4, "0 m"],
  [5, "10 m"],
  [847, "850 m"],
  [994, "990 m"],
  [999, "1000 m"],
  [1000, "1.0 km"],
  [2449, "2.4 km"],
  [2451, "2.5 km"],
  [99999, "100.0 km"],
  [100000, "100 km"],
  [311900, "312 km"],
])("%s metres formats as %s", (m, want) =>
  expect(formatDistance(m as number | undefined)).toBe(want),
);
