import { fitQuery } from "./query-limit";
import { CREDENTIAL_NAME, replaceSensitive } from "./sensitive";

/**
 * Turns a pasted error message into a short search without private details.
 * Pure and local: the caller shows the result, and nothing is sent or stored.
 *
 * Every pattern is anchored, bounded, or guarded by a lookbehind, and the input
 * is capped, so the work stays roughly linear whatever gets pasted.
 */

export type CleanedPaste = {
  /** The suggested search. */
  query: string;
  /** What the suggestion leaves out, in plain words. */
  removed: string[];
};

/** Traces name the error first or last, so a huge paste only needs its ends. */
const MAX_END = 8_000;
const MAX_LINE = 2_000;
/** Longer messages rarely find more. */
const MAX_CLEANED = 200;
/** Words typed around the paste are kept up to this length. */
const MAX_AROUND = 120;

/** Marks a removed detail until the punctuation around it is tidied. */
const GAP = "\u0000";

const FRAMES = [
  // JavaScript, and Rust's "at src/main.rs:2:5"
  /^at (?:.{1,300}\()?[^\s()]{1,500}:\d+(?::\d+)?\)?$/,
  // Java
  /^at [\w.$/<>@-]{1,300}\([^()]{0,200}\)/,
  /^\.\.\. \d+ (?:more|common frames omitted)$/,
  // Python
  /^File "[^"]{1,500}", line \d+/,
  // Go
  /^goroutine \d+ \[/,
  /^\S{1,500}\.go:\d+(?: \+0x[0-9a-f]+)?$/,
  // Rust and rustc
  /^--> \S{1,500}:\d+:\d+$/,
  /^stack backtrace:$/,
];

const PYTHON_TRACE = /^(?:Traceback \(most recent call last\):|File "[^"]{1,500}", line \d+)/;
/** "TypeError: message", "java.io.IOException", "Error [ERR_X]: message" */
const TYPED =
  /^(?:[A-Za-z_$][\w$]{0,80}\.){0,12}(?:[A-Z_$][\w$]{0,80})?(?:Error|Exception)(?: \[[A-Z][A-Z0-9_]*\])?(?::\s|$)/;
const WRAPPER =
  /^(?:Exception in thread "[^"]{0,200}" |Caused by: |Uncaught (?:\(in promise\) )?|Unhandled(?: promise)? rejection:? )/i;
const RUST_PANIC =
  /^thread '[^']{0,200}'(?: \(\d+\))? panicked at (?:'(.{1,1500})', \S+$|\S+:\d+:\d+:$)/;
const NPM = /^npm (?:ERR!|error) ?/;
const PROMPT = /^(?:\S{0,100}[$#%❯➜] |PS [^>]{1,200}> )/;
const LOG_PREFIX =
  /^(?:\[?\d{4}[-/]\d\d[-/]\d\d[T ]\d\d:\d\d(?::\d\d)?(?:[.,]\d{1,9})?(?:Z| ?[+-]\d\d:?\d\d)?\]?|\[?\d\d:\d\d:\d\d(?:[.,]\d{1,9})?\]?|[A-Z][a-z]{2} [ \d]?\d \d\d:\d\d:\d\d)\s*/;
/** A compiler's "file.go:12:3: " or "file.ts(12,3): " */
const SOURCE_PREFIX = /^\S{1,500}?\.[a-z]{1,5}(?::\d+:\d+|\(\d+,\d+\))(?::| -) /;
/** At least two words, so "error: true" in a config file doesn't count. */
const LABELLED =
  /^\[?(?:fatal error|fatal|panic|error|critical|severe)(?![a-z])(?:\[[A-Z]\d{3,5}\])?(?: TS\d{3,5})?\]?:? ?(?:\[[^\]]{1,80}\] ?)?(?=[^\s:]\S* \S)/i;
const LABEL_MARK =
  /^\[?(?:fatal error|fatal|panic|error|critical|severe)\b[^:\]\s]*(?: TS\d+)?[:\]]/i;
/** `error: "text"` and `error: string | null` are settings and code. */
const FIELD = /^\w+: (?:(["'`])[^"'`]{0,1000}\1|[\w.[\]]{1,80}(?: \| [\w.[\]"']{1,80})+)$/;
const APT = /^E: (?:Unable|Could|Failed|Package|Sub-process|The|Version) /;
const LOG_LEVEL = /^\[?(?:FATAL|ERROR|CRITICAL|SEVERE)\b/;
/** What shells, libc and Go say after "program: " */
const SYSTEM_MESSAGE =
  /^.{1,300}?: .*\b(?:command not found|no such file or directory|permission denied|connection (?:refused|reset by peer|timed out)|no such host|i\/o timeout|cannot access|segmentation fault|broken pipe|address already in use|no space left on device|is not recognized)\b(?!.*\?$)/i;
const CRASH = /^(?:segmentation fault|bus error|illegal instruction)\b/i;

/** `cut` names what was left out of the line itself. */
type Headline = { text: string; index: number; cut?: string };

function labelled(line: string): boolean {
  const text = line.replace(LOG_PREFIX, "");
  if (/[{;,]$/.test(text) || FIELD.test(text)) return false;
  if (LABELLED.test(text) && LABEL_MARK.test(text)) return true;
  // "ERROR something broke" is only a log line when a time comes first.
  if (text !== line && LOG_LEVEL.test(text)) return true;
  if (CRASH.test(text) || APT.test(text)) return true;
  // A colon inside quotes is an argument, as in `grep "curl: (7) ..." file`.
  const program = text.slice(0, text.indexOf(": "));
  return SYSTEM_MESSAGE.test(text) && (program.match(/["'`]/g)?.length ?? 0) % 2 === 0;
}

/** A trace pasted from somewhere that flattens it, cut back to its message. */
function flattened(line: string): string {
  if (line.startsWith("Traceback (most recent call last):")) {
    const last = [...line.matchAll(/ (?=(?:\w{1,80}\.){0,12}\w{0,80}(?:Error|Exception): )/g)].at(
      -1,
    );
    return last ? line.slice(last.index + 1) : "";
  }
  const frame = / at (?:async )?(?:[^\s()]{1,300} ){0,4}\(?[^\s()]{1,500}:\d+:\d+\)?(?= |$)/.exec(
    line,
  );
  return frame && TYPED.test(line.replace(WRAPPER, "")) ? line.slice(0, frame.index) : line;
}

/** The line that says what went wrong, or null when the text isn't an error. */
function findHeadline(raw: string[]): Headline | null {
  const lines = raw.map((l) => l.trim());
  const indent = raw.map((l) => l.search(/\S|$/));
  const framed = lines.some((l) => FRAMES.some((re) => re.test(l)));
  const filled = lines.flatMap((l, i) => (l ? [i] : []));
  if (filled.length === 0) return null;
  const at = (index: number, text = lines[index], cut?: string): Headline => ({
    text,
    index,
    cut,
  });

  if (filled.length === 1) {
    const text = flattened(lines[filled[0]]);
    if (text !== lines[filled[0]]) return text ? at(filled[0], text, "the stack trace") : null;
  }

  for (const i of filled) {
    const panic = RUST_PANIC.exec(lines[i]);
    if (!panic) continue;
    const message = panic[1] ? i : filled.find((j) => j > i);
    if (message !== undefined) {
      return panic[1]
        ? at(i, `panicked: ${panic[1]}`, "the source location")
        : at(message, `panicked: ${lines[message]}`);
    }
  }

  // Python prints the exception last, indented less than the frames above it.
  const lastFrame = lines.findLastIndex((l) => PYTHON_TRACE.test(l));
  if (lastFrame >= 0) {
    const limit = indent[lastFrame] + (lines[lastFrame].startsWith("File ") ? 0 : 1);
    const after = filled.filter((j) => j > lastFrame);
    const i =
      after.find((j) => indent[j] < limit && /^[A-Za-z_][\w.]{0,300}(?::\s|$)/.test(lines[j])) ??
      // Some log viewers strip the indentation.
      after.findLast((j) => TYPED.test(lines[j]) || /^[A-Za-z_][\w.]{0,300}: /.test(lines[j]));
    return i === undefined ? null : at(i);
  }

  const cause = lines.findLastIndex((l) => /^Caused by: \S/.test(l));
  if (framed && cause >= 0) return at(cause);

  const npm = filled.filter((i) => NPM.test(lines[i]));
  if (npm.length > 0) {
    const code = lines[npm[0]].replace(NPM, "").replace(/^code /, "");
    const next = lines[npm[1]]?.replace(NPM, "") ?? "";
    return at(npm[0], `npm ${next.startsWith(code) ? next : `${code} ${next}`}`);
  }

  // Without frames, only the top of the text counts: an "Error:" further down
  // is usually part of a document or of code.
  const candidates = framed ? filled : filled.filter((i) => !PROMPT.test(lines[i])).slice(0, 3);
  const typed = candidates.find((i) => {
    const line = lines[i].replace(LOG_PREFIX, "").replace(WRAPPER, "");
    return TYPED.test(line) && (framed || (/: \S/.test(line) && !/[{;,]$/.test(line)));
  });
  if (typed !== undefined) return at(typed);
  // "error: some text" among plain "key: value" lines is a settings file.
  const rest = filled.filter((i) => !LABELLED.test(lines[i]));
  if (!framed && rest.length > 1 && rest.every((i) => /^[\w-]{1,80}: \S+$/.test(lines[i])))
    return null;
  const other = candidates.find(
    (i) => labelled(lines[i]) || (SOURCE_PREFIX.test(lines[i]) && isCompilerLine(lines[i])),
  );
  return other === undefined ? null : at(other);
}

/** Go's compiler doesn't write "error", so its file name has to do. */
function isCompilerLine(line: string): boolean {
  return /^\S{1,500}?\.go:/.test(line) || LABELLED.test(line.replace(SOURCE_PREFIX, ""));
}

const PATH_START = String.raw`(?<![\w./\\~@-])`;
const NAME = String.raw`[^\s\\/:"'<>|]{1,64}`;
/** A home folder and the folders in it may contain spaces, unlike other unquoted paths. */
const HOME = String.raw`(?:/(?:home|Users)/${NAME}(?: ${NAME}){0,2}/|[A-Za-z]:[\\/]Users[\\/]${NAME}(?: ${NAME}){0,2}(?:[\\/]|(?=:))|[A-Za-z]:[\\/]Users[\\/]${NAME}(?: (?=[A-Z])${NAME}){1,2}$)`;
const ROOT = String.raw`(?:/(?=[^\s/])|~[\\/]|[A-Za-z]:[\\/]|\\\\(?=\w)|\$HOME/|%\w{1,40}%\\)`;
const POSITION = String.raw`(?::\d+){0,2}`;
const QUOTED_PATH_RE = new RegExp(String.raw`(["'\x60])(${ROOT}[^"'\x60]{0,1000})\1`, "g");
const PATH_CHAR = String.raw`[^\s:"'\x60<>|()\[\],;]`;
const PATH_RE = new RegExp(
  String.raw`${PATH_START}(${HOME}(?:${PATH_CHAR}|(?<!\.[A-Za-z0-9]{1,8}) (?=${NAME}(?: ${NAME}){0,2}[\\/])){0,1000}|${ROOT}${PATH_CHAR}{0,1000})${POSITION}`,
  "g",
);
const HOME_USER_RE = /(?:\/home\/|[\\/]Users[\\/])([\w.-]{3,64})/g;
/** Account names that say nothing about a person but often appear in messages. */
const SHARED_USERS =
  /^(?:root|user|users|admin|node|app|runner|ubuntu|debian|vscode|shared|public|default|python|java|docker|git|www|www-data|test|build|postgres|mysql)$/i;

/** The part of a path worth searching for: a package, a program or a file. */
function pathName(path: string): string {
  const module = /[\\/]node_modules[\\/]((?:@[\w.-]{1,100}[\\/])?[\w.-]{1,100})[\\/]/.exec(path);
  if (module) return module[1].replace("\\", "/");
  if (/^(?:\/home|\/Users|[A-Za-z]:[\\/]Users)[\\/][^\\/]*[\\/]?$/.test(path)) return GAP;
  const name = path.split(/[\\/]/).at(-1) ?? "";
  if (/^\/(?:usr|bin|sbin|lib|etc)\//.test(path) && /^[\w.+-]+$/.test(name)) return name;
  return /^[\w.@+-]{1,80}\.[A-Za-z0-9]{1,8}$/.test(name) ? name : GAP;
}

/** A quoted value can hold anything, or be cut off. */
const QUOTED_SECRET_RE = new RegExp(
  String.raw`["']?${CREDENTIAL_NAME}\s{0,5}[:=]\s{0,5}(?:"(?:\\.|[^"\\]){1,500}(?:"|$)|'(?:\\.|[^'\\]){1,500}(?:'|$))`,
  "gi",
);

function isIPv6(s: string, bracketed: boolean): boolean {
  const colons = s.match(/:/g)?.length ?? 0;
  // "db::ef" is more likely a Rust or C++ name.
  if (colons < 2 || (!bracketed && colons < 3 && !/\d/.test(s))) return false;
  try {
    return Boolean(new URL(`http://[${s}]`));
  } catch {
    return false;
  }
}

function redact(text: string, users: string[], removed: Set<string>): string {
  let out = text;
  const drop = (label: string, next: (s: string) => string) => {
    const after = next(out);
    if (after !== out) removed.add(label);
    out = after;
  };
  // First, while the address is still whole.
  drop("web address details", (s) =>
    s.replace(
      /(?<![a-z0-9+.-])([a-z][a-z0-9+.-]{0,30}:\/\/[^\s?#"'<>()]{1,1000})[?#][^\s"'<>()]{0,2000}/gi,
      "$1",
    ),
  );
  drop("email or login names", (s) =>
    s.replace(/(?<![a-z0-9+.-])([a-z][a-z0-9+.-]{0,30}:\/\/)(?!git@)[^\s/@:]{1,100}@/gi, "$1"),
  );
  drop("passwords or keys", (s) => replaceSensitive(s.replace(QUOTED_SECRET_RE, GAP), GAP));
  drop("email or login names", (s) =>
    s.replace(
      /(?<![\w.+-])([\w.+-]{1,64})@([\w-]{1,63}(?:\.[\w-]{1,63}){0,8})(:?)/g,
      (all, name: string, host: string, colon: string) => {
        // "react@18.2.0", "vite@latest" and "git@github.com" aren't people.
        const person =
          /\.[a-z]{2,}$/i.test(host) || /^(?:\d{1,3}\.){3}\d{1,3}$/.test(host)
            ? name !== "git"
            : colon !== "" && !/^(?:\d|npm$|file$|workspace$)/.test(host);
        return person ? GAP + colon : all;
      },
    ),
  );
  out = out.replace(/\bfile:\/\/(?:\/(?=[A-Za-z]:)|(?=\/))/g, "");
  drop("times", (s) =>
    s
      .replace(
        /(?<!\d)\d{4}[-/]\d\d[-/]\d\d[T ]\d\d:\d\d(?::\d\d)?(?:[.,]\d{1,9})?(?:Z| ?[+-]\d\d:?\d\d)?/g,
        GAP,
      )
      .replace(/\b[A-Z][a-z]{2} [ \d]?\d \d\d:\d\d:\d\d\b/g, GAP)
      .replace(/(?<![\d:])\d\d:\d\d:\d\d(?:[.,]\d{1,9})?(?![\d:])/g, GAP),
  );
  drop("IP addresses", (s) =>
    s
      .replace(
        /(?:\bhttps?:\/\/)?(?<![\w.]|\bv|version[ =:]{0,2}|[=<>~]= ?|[~^])(?:\d{1,3}\.){3}\d{1,3}(?![\w.]*\.\d)(?::\d{1,5})?(?:\/[^\s"'<>():]{0,1000})?/gi,
        GAP,
      )
      .replace(/(?:\bhttps?:\/\/)?\[([0-9A-Fa-f:.]{3,45})\](?::\d{1,5})?/g, (all, ip: string) =>
        isIPv6(ip, true) ? GAP : all,
      )
      .replace(/(?<![\w:.])[0-9A-Fa-f:]{3,39}(?![\w:])/g, (ip) => (isIPv6(ip, false) ? GAP : ip)),
  );
  drop("file paths", (s) =>
    s
      .replace(QUOTED_PATH_RE, (_, quote: string, path: string) => quote + pathName(path) + quote)
      .replace(PATH_RE, (_, path: string) => pathName(path)),
  );
  drop("IDs and hashes", (s) =>
    s
      .replace(/\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b/gi, GAP)
      .replace(/\bsha\d{1,3}[-:][A-Za-z0-9+/=]{20,200}/g, GAP)
      .replace(/(?<![\w-])(?=[a-f]{0,200}\d)[0-9a-f]{12,}(?![\w-])/gi, GAP),
  );
  drop("memory addresses", (s) =>
    s
      .replace(/\b0x[0-9a-f]{9,16}\b/gi, GAP)
      // Eight digits or fewer can also be an error code, such as 0x80070005.
      .replace(/(\b(?:at|address|addr=|pc=) ?)0x[0-9a-f]{5,8}\b/gi, `$1${GAP}`),
  );
  for (const user of users) {
    const word = user.replace(/[.\\-]/g, "\\$&");
    drop("user names", (s) => s.replace(new RegExp(`(?<![\\w-])${word}(?![\\w-])`, "g"), GAP));
  }
  return tidy(out);
}

function tidy(text: string): string {
  return (
    text
      .replace(/(["'`])\0+\1|\(\0+\)|\[\0+\]|<\0+>/g, GAP)
      .replace(/: ?\0+(?=:)/g, "")
      // "open <path>: no such file" reads better as "open: no such file".
      .replace(/[ /]?\0+(?=[:,;.)])/g, "")
      .replace(/\/\0+/g, GAP)
      .replace(/\0+/g, " ")
      .replace(/\s+/g, " ")
      .replace(/^[\s:,;-]+/, "")
      .replace(/[\s:,;(-]{1,20}$/, "")
  );
}

function shorten(text: string): string {
  if (text.length <= MAX_CLEANED) return text;
  const cut = text.slice(0, MAX_CLEANED + 1);
  const space = cut.lastIndexOf(" ");
  return (space > MAX_CLEANED / 2 ? cut.slice(0, space) : cut.slice(0, MAX_CLEANED)).trim();
}

/** Text that isn't worth a suggestion and may be private, whether or not it's a known error. */
export function looksPrivate(text: string): boolean {
  return /[\r\n]/.test(text.trim()) || text.search(HOME_USER_RE) >= 0;
}

/** The part of a paste worth looking at. */
export function boundPaste(text: string): string {
  if (text.length <= 2 * MAX_END) return text;
  return `${text.slice(0, MAX_END)}\n${text.slice(-MAX_END)}`;
}

/**
 * Suggests a cleaner search for a pasted error message, or null when the text
 * doesn't look like one or has nothing worth removing. `before` and `after`
 * are what the user already had in the box around the paste.
 */
export function cleanPaste(pasted: string, before = "", after = ""): CleanedPaste | null {
  const lines = boundPaste(pasted)
    // eslint-disable-next-line no-control-regex -- terminal colours
    .replace(/\u001b\[[\d;]{0,20}[A-Za-z]|\0/g, "")
    .split(/\r\n|\r|\n/)
    .map((l) => {
      const indent = " ".repeat(Math.min(l.search(/\S|$/), 200));
      return indent + l.slice(0, MAX_LINE).replace(/\s+/g, " ").trim();
    });
  const found = findHeadline(lines);
  if (!found) return null;

  const removed = new Set<string>();
  const others = lines.filter((l, i) => l.trim() && i !== found.index).length;
  if (pasted.length > 2 * MAX_END) removed.add("the other lines");
  else if (others > 0) removed.add(others === 1 ? "1 other line" : `${others} other lines`);
  if (found.cut) removed.add(found.cut);

  const users = [...new Set([...lines.join("\n").matchAll(HOME_USER_RE)].map((m) => m[1]))]
    .filter((u) => !SHARED_USERS.test(u))
    .slice(0, 20);
  const around = (text: string) => {
    const words = text.replace(/\s+/g, " ").trim();
    if (words.length <= MAX_AROUND) return redact(words, users, removed);
    removed.add("the text around it");
    return "";
  };
  const headline = found.text
    .replace(LOG_PREFIX, () => (removed.add("times"), ""))
    .replace(WRAPPER, "")
    .replace(SOURCE_PREFIX, () => (removed.add("file paths"), ""));
  const message = redact(headline, users, removed)
    // A leading "!" would make the server treat the word as a bang.
    .replace(/(^|\s)!+(?=\S)/g, "$1");
  const short = shorten(message);
  if (short !== message) removed.add("the end of a long message");

  const query = fitQuery([around(before), short, around(after)].filter(Boolean).join(" ")).trim();
  if (!short || removed.size === 0) return null;
  return { query, removed: [...removed] };
}
