import type { InstantAnswer, InstantContext } from "./index";

/**
 * Calculator: a small tokenizer and a precedence-climbing (Pratt) parser.
 * Never eval: the CSP forbids it and it would be an injection hole.
 *
 * It must stay quiet on ordinary searches, so it only answers when the whole
 * query is a valid expression with at least one real operation, and refuses
 * shapes that are usually dates, versions, idioms or phone numbers.
 */

const FUNCTIONS = {
  sqrt: Math.sqrt,
  abs: Math.abs,
  round: Math.round,
  floor: Math.floor,
  ceil: Math.ceil,
  ln: Math.log,
  log: Math.log10,
  sin: (x: number) => snap(Math.sin(x)),
  cos: (x: number) => snap(Math.cos(x)),
  tan: (x: number) => snap(Math.tan(x)),
} satisfies Record<string, (x: number) => number>;
const VARIADIC = { min: Math.min, max: Math.max } satisfies Record<
  string,
  (...x: number[]) => number
>;
type Fn = keyof typeof FUNCTIONS | keyof typeof VARIADIC;
const CONSTANTS: Record<string, number> = { pi: Math.PI, π: Math.PI, e: Math.E };
const MAX_DEPTH = 50;

// sin(pi) is 1.2e-16, not 0: hide trigonometric float noise near zero.
const snap = (x: number) => (Math.abs(x) < 1e-15 ? 0 : x);

type Op = "+" | "-" | "*" | "/" | "^";
type Tok =
  | { t: "num"; v: number; raw: string }
  | { t: "op"; v: Op; raw?: string }
  | { t: "lp" }
  | { t: "rp" }
  | { t: "comma" }
  | { t: "pct" }
  | { t: "of" }
  | { t: "fn"; v: Fn }
  | { t: "const"; v: number };

type Node =
  | { k: "num"; v: number }
  | { k: "neg"; a: Node }
  | { k: "bin"; op: Op; a: Node; b: Node }
  | { k: "pct"; a: Node }
  | { k: "of"; a: Node; b: Node }
  | { k: "fn"; name: Fn; args: Node[] };

class CalcError extends Error {}
function fail(): never {
  throw new CalcError();
}

const NUMBER_START = /[0-9.]/;

/**
 * Reads a number literal at s[i]. "." is always decimal; "," followed by
 * exactly three digits groups thousands ("1,500"), any other "," before a
 * digit is decimal ("1,5"). Returns null when there is no number there.
 */
function readNumber(s: string, i: number): { v: number; end: number } | null {
  const radix = /^0([xb])([0-9a-f]+)/i.exec(s.slice(i));
  if (radix) {
    const base = radix[1].toLowerCase() === "x" ? 16 : 2;
    if (base === 2 && /[^01]/.test(radix[2])) return null;
    return { v: Number.parseInt(radix[2], base), end: i + radix[0].length };
  }
  let j = i;
  let int = "";
  while (j < s.length && /\d/.test(s[j])) int += s[j++];
  // "0,125" is a decimal: a leading zero never starts a thousands group.
  while (s[j] === "," && /^\d{3}(?!\d)/.test(s.slice(j + 1)) && int !== "" && int !== "0") {
    int += s.slice(j + 1, j + 4);
    j += 4;
  }
  let frac = "";
  if ((s[j] === "." || (s[j] === "," && int !== "")) && /\d/.test(s[j + 1] ?? "")) {
    j++;
    while (j < s.length && /\d/.test(s[j])) frac += s[j++];
  }
  if (int === "" && frac === "") return null;
  let exp = "";
  const e = /^e([+-]?\d+)/i.exec(s.slice(j));
  if (e) {
    exp = `e${e[1]}`;
    j += e[0].length;
  }
  return { v: Number(`${int || "0"}.${frac || "0"}${exp}`), end: j };
}

/** Parses a whole string as one number literal, with the same rules as the calculator. */
export function parseNumber(s: string): number | null {
  const neg = s.startsWith("-");
  const body = neg ? s.slice(1) : s;
  if (!NUMBER_START.test(body[0] ?? "")) return null;
  const n = readNumber(body, 0);
  if (!n || n.end !== body.length || !Number.isFinite(n.v)) return null;
  return neg ? -n.v : n.v;
}

function tokenize(s: string): Tok[] {
  const toks: Tok[] = [];
  // Which open parentheses belong to a function call (where ", " separates arguments).
  const parens: boolean[] = [];
  let i = 0;
  while (i < s.length) {
    const c = s[i];
    if (/\s/.test(c)) {
      i++;
    } else if (NUMBER_START.test(c)) {
      const n = readNumber(s, i);
      if (!n) fail();
      const { v, end } = n;
      if (/[0-9a-z.]/i.test(s[end] ?? "") && !/^x\s*[\d.(]/i.test(s.slice(end))) fail();
      toks.push({ t: "num", v, raw: s.slice(i, end) });
      i = end;
    } else if (c === "*" && s[i + 1] === "*") {
      toks.push({ t: "op", v: "^" });
      i += 2;
    } else if ("+-*/^×÷·".includes(c)) {
      const v = c === "×" || c === "·" ? "*" : c === "÷" ? "/" : (c as Op);
      toks.push({ t: "op", v, raw: c });
      i++;
    } else if (c === "(") {
      parens.push(toks.at(-1)?.t === "fn");
      toks.push({ t: "lp" });
      i++;
    } else if (c === ")") {
      parens.pop();
      toks.push({ t: "rp" });
      i++;
    } else if (c === "%") {
      toks.push({ t: "pct" });
      i++;
    } else if (c === "," && parens.at(-1) === true && /\s/.test(s[i + 1] ?? "")) {
      toks.push({ t: "comma" });
      i++;
    } else if (/[a-zπ]/i.test(c)) {
      const word = /^[a-zπ]+/i.exec(s.slice(i))![0].toLowerCase();
      const prev = toks.at(-1);
      if (word in FUNCTIONS || word in VARIADIC) toks.push({ t: "fn", v: word as Fn });
      else if (word in CONSTANTS) toks.push({ t: "const", v: CONSTANTS[word] });
      else if (word === "of") toks.push({ t: "of" });
      else if (
        word === "x" &&
        (prev?.t === "num" || prev?.t === "rp" || prev?.t === "const") &&
        /^x\s*[\d.(]/i.test(s.slice(i))
      )
        toks.push({ t: "op", v: "*" });
      else fail();
      i += word.length;
    } else {
      fail();
    }
  }
  return toks;
}

const BINARY: Record<Op | "of", [left: number, right: number]> = {
  "+": [10, 11],
  "-": [10, 11],
  "*": [20, 21],
  "/": [20, 21],
  of: [20, 21],
  // Right-associative: 2^3^2 = 2^9.
  "^": [31, 30],
};
const UNARY_MINUS = 25; // Below "^", so -2^2 = -(2^2).
const PERCENT = 40;

class Parser {
  i = 0;
  operations = 0;
  private toks: Tok[];
  constructor(toks: Tok[]) {
    this.toks = toks;
  }

  peek = () => this.toks[this.i];
  next = () => this.toks[this.i++];

  expr(min: number, depth: number): Node {
    if (depth > MAX_DEPTH) fail();
    let left = this.prefix(depth);
    for (;;) {
      const tok = this.peek();
      if (!tok) break;
      if (tok.t === "pct") {
        if (PERCENT < min) break;
        this.next();
        left = { k: "pct", a: left };
        continue;
      }
      if (tok.t !== "op" && tok.t !== "of") break;
      const [lbp, rbp] = BINARY[tok.t === "of" ? "of" : tok.v];
      if (lbp < min) break;
      this.next();
      this.operations++;
      const right = this.expr(rbp, depth + 1);
      left =
        tok.t === "of"
          ? { k: "of", a: left, b: right }
          : { k: "bin", op: tok.v, a: left, b: right };
    }
    return left;
  }

  prefix(depth: number): Node {
    const tok = this.next();
    if (!tok) return fail();
    switch (tok.t) {
      case "num":
      case "const":
        return { k: "num", v: tok.v };
      case "op":
        if (tok.v !== "-") return fail();
        return { k: "neg", a: this.expr(UNARY_MINUS, depth + 1) };
      case "lp": {
        const e = this.expr(0, depth + 1);
        if (this.next()?.t !== "rp") fail();
        return e;
      }
      case "fn": {
        if (this.next()?.t !== "lp") fail();
        const args = [this.expr(0, depth + 1)];
        while (this.peek()?.t === "comma") {
          this.next();
          args.push(this.expr(0, depth + 1));
        }
        if (this.next()?.t !== "rp") fail();
        if (tok.v in FUNCTIONS ? args.length !== 1 : args.length < 1) fail();
        this.operations++;
        return { k: "fn", name: tok.v, args };
      }
      default:
        return fail();
    }
  }
}

function evaluate(n: Node): number {
  switch (n.k) {
    case "num":
      return n.v;
    case "neg":
      return -evaluate(n.a);
    case "pct":
      return evaluate(n.a) / 100;
    case "of":
      // "15% of 80"; "15 of 80" means nothing.
      if (n.a.k !== "pct") fail();
      return evaluate(n.a) * evaluate(n.b);
    case "fn": {
      const args = n.args.map(evaluate);
      return n.name in FUNCTIONS
        ? FUNCTIONS[n.name as keyof typeof FUNCTIONS](args[0])
        : VARIADIC[n.name as keyof typeof VARIADIC](...args);
    }
    case "bin": {
      const a = evaluate(n.a);
      // "80 + 15%" adds 15% of 80.
      const b =
        (n.op === "+" || n.op === "-") && n.b.k === "pct" ? a * evaluate(n.b) : evaluate(n.b);
      switch (n.op) {
        case "+":
        case "-": {
          const r = n.op === "+" ? a + b : a - b;
          // 0.1 + 0.2 - 0.3 is 5.6e-17: cancellation noise, not an answer.
          return Math.abs(r) < 1e-12 * Math.max(Math.abs(a), Math.abs(b)) ? 0 : r;
        }
        case "*":
          return a * b;
        case "/":
          return b === 0 ? fail() : a / b;
        case "^":
          return a ** b;
      }
    }
  }
}

const isInt = (t: Tok | undefined): t is Tok & { t: "num" } =>
  t?.t === "num" && /^\d+$/.test(t.raw);

/** Shapes that are rarely sums: dates, versions, IP addresses, phone numbers. */
const NOT_MATH = [
  /^\d{4}[-/.]\d{1,2}[-/.]\d{1,2}$/,
  /^\d{1,2}[-/.]\d{1,2}[-/.]\d{2,4}$/,
  /^v?\d+(\.\d+){2,}$/i,
  /^\d{1,3}(\.\d{1,3}){3}(:\d+)?(\/\d+)?$/,
  /^\+/,
  /^\(?\d+\)?([ -]+\(?\d+\)?){3,}$/,
  // Integers joined by unspaced hyphens are ranges, names and numbers, not
  // subtractions: "7-11", "9-5", "2024-25", "800-555-1234". "7 - 11" answers.
  /^\d+(-\d+)+$/,
  // Dimensions and names: "4x4", "1920x1080". "4 x 4" answers.
  /^\d+x\d+$/i,
];

const BASES = {
  hex: 16,
  hexadecimal: 16,
  binary: 2,
  octal: 8,
  decimal: 10,
} as const;
const PREFIX = { 16: "0x", 2: "0b", 8: "0o", 10: "" } as const;

/** Rounds to 12 significant digits to hide float noise (0.1 + 0.2 = 0.3). */
export const tidy = (v: number) => (v === 0 ? 0 : Number(v.toPrecision(12)));

export function formatNumber(v: number, locale: string): string {
  const abs = Math.abs(v);
  if (abs >= 1e15 || (abs > 0 && abs < 1e-9)) {
    return new Intl.NumberFormat(locale, {
      notation: "scientific",
      maximumSignificantDigits: 12,
    }).format(v);
  }
  return new Intl.NumberFormat(locale, { maximumFractionDigits: 20 }).format(v);
}

export function calc(q: string, ctx: InstantContext): InstantAnswer | null {
  let s = q;
  let base: 2 | 8 | 10 | 16 | undefined;
  const suffix = /\s+(?:in|to|as)\s+([a-z]+)$/i.exec(s);
  if (suffix && suffix[1].toLowerCase() in BASES) {
    base = BASES[suffix[1].toLowerCase() as keyof typeof BASES];
    s = s.slice(0, suffix.index).trim();
  }
  if (!s || NOT_MATH.some((re) => re.test(s))) return null;

  let value: number;
  try {
    const toks = tokenize(s);
    // "9/11", "24/7", "1/2": dates and idioms far more often than fractions.
    if (toks.length === 3 && isInt(toks[0]) && isInt(toks[2]) && toks[1].t === "op") {
      const [a, b] = [toks[0].v, toks[2].v];
      // An explicit "÷" is always a division.
      if (toks[1].raw === "/" && a <= 31 && b <= 12) return null;
      // The same for month first ("12/25") and month/year ("11/2026").
      if (toks[1].raw === "/" && a <= 12 && (b <= 31 || (b >= 1900 && b <= 2100))) return null;
      // "2024-2025" is a range of years.
      const year = (t: Tok & { t: "num" }) => t.raw.length === 4 && t.v >= 1900 && t.v <= 2100;
      if (toks[1].v === "-" && year(toks[0]) && year(toks[2])) return null;
    }
    const p = new Parser(toks);
    const tree = p.expr(0, 0);
    if (p.i !== toks.length) return null;
    if (p.operations === 0 && base === undefined) return null;
    value = evaluate(tree);
  } catch (e) {
    if (e instanceof CalcError || e instanceof RangeError) return null;
    throw e;
  }
  if (!Number.isFinite(value)) return null;
  value = tidy(value);
  if (Object.is(value, -0)) value = 0;
  const input = s.replace(/\s+/g, " ");

  if (base !== undefined) {
    if (!Number.isSafeInteger(value)) return null;
    const text = `${value < 0 ? "-" : ""}${PREFIX[base]}${Math.abs(value).toString(base)}`;
    return {
      kind: "calc",
      input: `${input} in ${suffix![1].toLowerCase()}`,
      result: text,
      copy: text,
    };
  }
  return { kind: "calc", input, result: formatNumber(value, ctx.locale), copy: String(value) };
}
