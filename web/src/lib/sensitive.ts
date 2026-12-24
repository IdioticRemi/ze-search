/**
 * Credential detection for text the user hasn't chosen to send. Mirrored by
 * internal/server/sensitive.go; both are tested against
 * internal/server/testdata/sensitive-queries.json, so change all three.
 *
 * Repeats that can start anywhere are bounded, so long pastes stay cheap.
 */
const STANDALONE_BASE64URL_KEY_RE = /^[A-Za-z0-9_-]{43}$/;
const EMBEDDED_BASE64URL_TOKEN_RE = /(?<![A-Za-z0-9_-])([A-Za-z0-9_-]{43})(?![A-Za-z0-9_-])/g;
/** Also inside a longer name, as in DB_PASSWORD, and quoted, as in JSON. */
export const CREDENTIAL_NAME = String.raw`(?:(?:\b|_)(?:password|passwd|passphrase|api[_-]?key|access[_-]?key|private[_-]?key|account[_ -]?key|recovery[_ -]?key|secret)|\b(?:invite[_ -]?token|claim[_ -]?token|token|auth_token|access_token))["']?`;
const SENSITIVE_RES = [
  // Account-key and claim-link parameters, and sign-in links.
  /(?:^|[\s/?&#])(?:k|t)=[A-Za-z0-9_-]{16,}/gi,
  /\/(?:access|claim|invite|recover|setup)#[^\s"'<>()]*/gi,
  // user:password@host
  /[a-z][a-z0-9+.-]{0,30}:\/\/[^/\s:@]+:[^/\s@]+@/gi,
  /\bbearer\s+[A-Za-z0-9._~+/=-]{16,}/gi,
  new RegExp(
    String.raw`${CREDENTIAL_NAME}\s*[:=]\s*(?:"(?:\\.|[^"\\]){4,200}"|'(?:\\.|[^'\\]){4,200}'|["']?[^\s"']{4,})`,
    "gi",
  ),
  // Code has many harmless names like pad_token, so the value has to look random.
  /_token["']?\s*[:=]\s*["']?(?:[A-Za-z_-]{1,200}[0-9]|[0-9]{1,200}[A-Za-z_-])[^\s"']*/gi,
  // Well-known key prefixes and JWTs.
  /\b(?:sk-[A-Za-z0-9_-]{16,}|(?:pk|sk|rk)_(?:live|test)_[A-Za-z0-9]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{30,}|xox[baprs]-[A-Za-z0-9-]{10,}|eyJ[A-Za-z0-9_-]{10,1000}\.[A-Za-z0-9_-]{10,4000}\.[A-Za-z0-9_-]{10,})/g,
];

function looksLikeRandomBase64UrlKey(token: string): boolean {
  let classes = 0;
  if (/[a-z]/.test(token)) classes++;
  if (/[A-Z]/.test(token)) classes++;
  if (/[0-9]/.test(token)) classes++;
  if (/[-_]/.test(token)) classes++;
  return classes >= 2;
}

/** Obvious credentials, API keys, JWTs, and auth-link tokens. */
export function looksSensitiveQuery(raw: string): boolean {
  const q = raw.replace(/\s+/g, " ").trim();
  return STANDALONE_BASE64URL_KEY_RE.test(q) || replaceSensitive(q, "") !== q;
}

/** Replaces everything looksSensitiveQuery recognises inside `text`. */
export function replaceSensitive(text: string, replacement: string): string {
  return eachSensitive(text, () => replacement);
}

/** The credentials in `text`. */
export function sensitiveParts(text: string): string[] {
  const parts: string[] = [];
  eachSensitive(text, (part) => {
    parts.push(part);
    return " ";
  });
  return parts;
}

function eachSensitive(text: string, replace: (part: string) => string): string {
  let out = text.replace(EMBEDDED_BASE64URL_TOKEN_RE, (token) =>
    looksLikeRandomBase64UrlKey(token) ? replace(token) : token,
  );
  for (const re of SENSITIVE_RES) out = out.replace(re, (part) => replace(part));
  return out;
}
