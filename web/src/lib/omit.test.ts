import { describe, expect, test } from "vite-plus/test";
import {
  coverageSearchParams,
  normalizeCoverageQuery,
  normalizeOmitHost,
  parseOmitParam,
  removeOmitHost,
  splitOmitParam,
} from "./omit";

describe("omit host helpers", () => {
  test("normalizeOmitHost normalizes canonical domains idempotently and rejects invalid hosts", () => {
    expect(normalizeOmitHost("Example.COM.")).toBe("example.com");
    expect(normalizeOmitHost("news.example.com")).toBe("news.example.com");
    expect(normalizeOmitHost("www.example.com")).toBe("www.example.com");
    expect(normalizeOmitHost(normalizeOmitHost("www.example.com"))).toBe("www.example.com");
    expect(normalizeOmitHost("münchen.de")).toBe("xn--mnchen-3ya.de");

    for (const bad of [
      "",
      "   ",
      " example.com ",
      "localhost",
      "127.0.0.1",
      "https://example.com",
      "example.com/path",
      "example.com:443",
      "user@example.com",
      "example%2ecom",
      "example.com..",
      "bad!host.com",
    ]) {
      expect(normalizeOmitHost(bad), bad).toBe("");
    }
  });

  test("parseOmitParam canonicalizes, deduplicates, caps at 8, and discards malformed values", () => {
    expect(parseOmitParam("B.com,a.com,a.com")).toBe("a.com,b.com");
    expect(parseOmitParam("a1.com,a2.com,a3.com,a4.com,a5.com,a6.com,a7.com,a8.com")).toBe(
      "a1.com,a2.com,a3.com,a4.com,a5.com,a6.com,a7.com,a8.com",
    );
    expect(
      parseOmitParam("a1.com,a2.com,a3.com,a4.com,a5.com,a6.com,a7.com,a8.com,a9.com"),
    ).toBeUndefined();
    for (const bad of [
      "",
      "a.com,",
      ",a.com",
      "a.com,bad!host",
      "example.com..",
      "example%2ecom",
      "127.0.0.1",
      123,
      null,
    ]) {
      expect(parseOmitParam(bad)).toBeUndefined();
    }
    expect(splitOmitParam("a.com,b.com")).toEqual(["a.com", "b.com"]);
    expect(removeOmitHost("a.com,b.com", "a.com")).toBe("b.com");
    expect(removeOmitHost("a.com", "a.com")).toBeUndefined();
  });
});

describe("coverage query helpers", () => {
  test("normalizeCoverageQuery collapses whitespace, keeps punctuation/accents/bangs, and bounds UTF-8 bytes", () => {
    expect(normalizeCoverageQuery("  Bruxelles & Gent:\n\twhat changed?  ")).toBe(
      "Bruxelles & Gent: what changed?",
    );
    expect(normalizeCoverageQuery("!w Café 2026: naïve & résumé!")).toBe(
      "!w Café 2026: naïve & résumé!",
    );
    expect(normalizeCoverageQuery("   \n\t  ")).toBe("");

    // Multi-byte non-ASCII characters stay <= 512 UTF-8 bytes without splitting code points.
    const accented = "é".repeat(300); // 600 UTF-8 bytes
    const bounded = normalizeCoverageQuery(accented);
    expect(new TextEncoder().encode(bounded).length).toBeLessThanOrEqual(512);
    expect(bounded).toBe("é".repeat(256));

    // Astral plane emoji (4 UTF-8 bytes, surrogate pair in UTF-16) never splits.
    const emojis = "📰".repeat(150);
    const boundedEmoji = normalizeCoverageQuery(emojis);
    expect(new TextEncoder().encode(boundedEmoji).length).toBeLessThanOrEqual(512);
    expect(boundedEmoji).toBe("📰".repeat(128));
  });

  test("coverageSearchParams builds News page-1 params and rejects ineligible rows", () => {
    expect(
      coverageSearchParams({
        result: {
          kind: "web",
          title: "  Bruxelles & Gent: what changed? ",
          host: "Paper.BE",
        },
        time: "week",
        lang: "fr",
      }),
    ).toEqual({
      q: "Bruxelles & Gent: what changed?",
      type: "news",
      omit: "paper.be",
      time: "week",
      lang: "fr",
    });

    // Preserves a remaining www. label from already-normalized result.host (www.www.paper.be).
    expect(
      coverageSearchParams({
        result: { kind: "web", title: "Headline", host: "www.paper.be" },
      }),
    ).toEqual({
      q: "Headline",
      type: "news",
      omit: "www.paper.be",
    });

    expect(
      coverageSearchParams({
        result: { kind: "web", title: "   ", host: "paper.be" },
      }),
    ).toBeNull();
    expect(
      coverageSearchParams({
        result: { kind: "web", title: "Headline", host: "" },
      }),
    ).toBeNull();
    expect(
      coverageSearchParams({
        result: { kind: "web", title: "Headline", host: "127.0.0.1" },
      }),
    ).toBeNull();
    for (const kind of ["place", "video", "image"] as const) {
      expect(
        coverageSearchParams({
          result: { kind, title: "Headline", host: "paper.be" },
        }),
      ).toBeNull();
    }
  });
});
