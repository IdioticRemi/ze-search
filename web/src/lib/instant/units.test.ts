import { expect, test } from "vite-plus/test";
import { instantAnswer, type InstantContext } from "./index";
import { UNITS } from "./units";

const ctx: InstantContext = {
  now: new Date(Date.UTC(2026, 10, 17, 13, 32)),
  timeZone: "Europe/Brussels",
  locale: "en-US",
};
const answer = (q: string) => {
  const a = instantAnswer(q, ctx);
  return a?.kind === "unit" ? a : null;
};

test.each([
  // Length
  ["10 mm to cm", "1 cm"],
  ["1 m in cm", "100 cm"],
  ["1 km to m", "1,000 m"],
  ["1 in to cm", "2.54 cm"],
  ["1 ft to in", "12 in"],
  ["1 yd to ft", "3 ft"],
  ["1 mi to km", "1.609 km"],
  ["1 nautical mile to m", "1,852 m"],
  ["2 miles as kilometres", "3.219 km"],
  ["5 km naar mi", "3.107 mi"],
  ["5 km en mi", "3.107 mi"],
  ["5 km -> mi", "3.107 mi"],
  // Mass
  ["1000 mg to g", "1 g"],
  ["100 g to oz", "3.527 oz"],
  ["1 kg to lb", "2.205 lb"],
  ["1 t to kg", "1,000 kg"],
  ["1 lb to oz", "16 oz"],
  ["1 st to lb", "14 lb"],
  ["150 pounds in kg", "68.04 kg"],
  // Temperature
  ["72 f to c", "22.22 °C"],
  ["100 °C to °F", "212 °F"],
  ["0 celsius to kelvin", "273.2 K"],
  ["-40 c to f", "-40 °F"],
  ["−40 c to f", "-40 °F"],
  ["300 k to c", "26.85 °C"],
  ["98.6 fahrenheit in celsius", "37 °C"],
  ["20 degrees c to f", "68 °F"],
  // Volume
  ["1 cl to ml", "10 ml"],
  ["1 dl to ml", "100 ml"],
  ["1 l to ml", "1,000 ml"],
  ["1 tbsp to tsp", "3 tsp"],
  ["1 cup to ml", "236.6 ml"],
  ["1 fl oz to ml", "29.57 ml"],
  ["1 pint to cups", "2 cups"],
  ["1 gal to l", "3.785 L"],
  // Area
  ["1 cm² to mm²", "100 mm²"],
  ["1 m2 to cm2", "10,000 cm²"],
  ["1 km² to m²", "1,000,000 m²"],
  ["1 ha to m²", "10,000 m²"],
  ["1 acre to m2", "4,047 m²"],
  ["1 sq ft to in²", "144 in²"],
  ["1 mi² to km²", "2.59 km²"],
  ["1 square metre to sq ft", "10.76 ft²"],
  ["1 sq m to square feet", "10.76 ft²"],
  // Speed
  ["10 m/s to km/h", "36 km/h"],
  ["100 km/h to mph", "62.14 mph"],
  ["60 mph to kph", "96.56 km/h"],
  ["10 kn to km/h", "18.52 km/h"],
  // Data
  ["1 byte to bits", "8 bits"],
  ["1 kB to bit", "8,000 bits"],
  ["1 KiB to B", "1,024 B"],
  ["1 GB to MB", "1,000 MB"],
  ["1 GiB to MiB", "1,024 MiB"],
  ["1 TB to GB", "1,000 GB"],
  ["1 TiB to GiB", "1,024 GiB"],
  ["8 Kb to B", "1,000 B"],
  ["1 Gb to MB", "125 MB"],
  ["1 Tb to GB", "125 GB"],
  // Duration
  ["1 s to ms", "1,000 ms"],
  ["1 min to s", "60 s"],
  ["1 h to min", "60 min"],
  ["1 day to h", "24 h"],
  ["2 weeks to days", "14 days"],
  ["36 hours in days", "1.5 days"],
  // Energy
  ["1 kJ to J", "1,000 J"],
  ["1 kWh to kJ", "3,600 kJ"],
  ["100 cal to J", "418.4 J"],
  ["1 kcal to cal", "1,000 cal"],
  // Decimal rules from the calculator.
  ["1,5 km to m", "1,500 m"],
  ["1,500 m to km", "1.5 km"],
  ["1e6 mm to km", "1 km"],
  ["0,125 kg to g", "125 g"],
])("%s = %s", (q, result) => {
  expect(answer(q)?.result).toBe(result);
});

test("MB is a megabyte and Mb a megabit; lower-case mb is a megabyte", () => {
  expect(answer("100 Mb to MB")?.result).toBe("12.5 MB");
  expect(answer("100 MB to Mb")?.result).toBe("800 Mbit");
  expect(answer("100 mb to Mb")?.result).toBe("800 Mbit");
  expect(answer("1 mb to kb")?.result).toBe("1,000 kB");
});

test.each([
  [`5'11" in cm`, "180.3 cm"],
  ["5′11″ to cm", "180.3 cm"],
  ["5 ft 11 in to cm", "180.3 cm"],
  ["5 feet 11 inches in cm", "180.3 cm"],
  ["6' 0\" to m", "1.829 m"],
])("feet and inches: %s = %s", (q, result) => {
  expect(answer(q)?.result).toBe(result);
});

test("heights in feet also read as feet and inches; copy is plain", () => {
  expect(answer("180 cm to ft")).toMatchObject({
    input: "180 cm to ft",
    result: "5.906 ft",
    detail: "5 ft 10.9 in",
    copy: "5.906",
  });
  expect(answer("1 km to m")?.copy).toBe("1000");
});

test("every unit converts", () => {
  for (const u of UNITS) {
    const peer = UNITS.find((o) => o.dim === u.dim && o !== u)!;
    const name = u.exact?.[0] ?? u.names[0];
    expect(answer(`1 ${name} to ${peer.names[0]}`), name).not.toBeNull();
  }
});

test("aliases are unambiguous", () => {
  const names = UNITS.flatMap((u) => u.names);
  expect(names.filter((n, i) => names.indexOf(n) !== i)).toEqual([]);
});

test.each([
  "5 km",
  "5 km to",
  "to km",
  "km to m",
  "c to f",
  "5 km to kg",
  "1 kg to m",
  "1 m to s",
  "1 kWh to kg",
  "100 usd to eur",
  "100 eur in usd",
  "5 foo to bar",
  "5 km to foo",
  "-300 c to k",
  "-1 k to c",
  "-500 f to c",
  "five km to m",
  "1 b to kb",
])("%j is not a unit conversion", (q) => {
  expect(answer(q)).toBeNull();
});
