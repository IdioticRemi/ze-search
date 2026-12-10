// Route surfaces: every route internal/server registers, grouped under the
// require* wrapper that guards it at registration. Handler-level checks are
// not modelled; internal/server/route_matrix_test.go is the runtime truth.
// Anything this can't classify (multi-line registrations, unknown wrappers,
// conditions it doesn't know) fails the extraction instead of guessing.
import {readFileSync} from 'node:fs'
import {join} from 'node:path'
import {request, result} from '@githubnext/projections-sdk/extractor'
import {stripGo} from '../lib/go-source.mjs'

const files = request
  .files()
  .filter((f) => /^internal\/server\/[^/]+\.go$/.test(f) && !f.endsWith('_test.go'))
  .sort()
const read = (f) => readFileSync(join(request.root, f), 'utf8')
const sources = files.map((f) => [f, read(f)]).filter(([, src]) => /\bmux\.HandleFunc\(/.test(stripGo(src)))
if (!sources.length) {
  result({entities: {}, missingInputs: ['internal/server']})
  process.exit(0)
}

const consts = {}
// A plain file check: subjectExists would make imgproxy an anchor of this projection.
if (request.files().includes('internal/imgproxy/imgproxy.go')) {
  const m = stripGo(read('internal/imgproxy/imgproxy.go')).match(/\bPath\s*=\s*"([^"]+)"/)
  if (m) consts['imgproxy.Path'] = m[1]
}

const SURFACES = {
  public: {label: 'Public (no session)', description: 'No require* wrapper: pages, shells and discovery (may read a session if present)'},
  bootstrap: {label: 'Session bootstrap', description: 'No require* wrapper; reads, creates or ends a session (the handler checks its own cookie)'},
  legacy: {label: 'ZE_AUTH=none only', description: 'Installation config without a session; 404 in key mode'},
  profile: {label: 'Profile session', description: 'requireProfile: profile cookie in ZE_AUTH=key, open in none mode'},
  management: {label: 'Management session', description: 'requireManagement: Path=/manage cookie'},
  setup: {label: 'Setup session', description: 'requireSetup: only while first-run setup is pending'},
}
const GUARDS = {requireProfile: 'profile', requireManagement: 'management', requireSetup: 'setup'}
const BOOTSTRAP = /^\/(api\/auth\/(session|login|logout|access|claim\/preview|claim\/redeem)|manage\/api\/(session|login|logout)|setup\/api\/session)$/

// Conditions we know, and what their else branch means.
const CONDITIONS = [
  [/^\s*if\s+!s\.keyMode\(\)\s*\{\s*$/, 'ZE_AUTH=none', 'ZE_AUTH=key'],
  [/^\s*if\s+s\.keyMode\(\)\s*\{\s*$/, 'ZE_AUTH=key', 'ZE_AUTH=none'],
  [/^\s*if\s+s\.store\s*!=\s*nil\s*\{\s*$/, 'after the database exists', 'before the database exists'],
]

const entities = {}
const relationships = []
for (const [id, s] of Object.entries(SURFACES)) {
  entities[`surface:${id}`] = {kind: 'surface', label: s.label, data: {description: s.description}}
}

function fail(source, line, why) {
  throw new Error(`${source}:${line}: ${why}`)
}

// Parses what follows the pattern: s.requireA(s.requireB(s.handler)) etc.
function parseHandler(rest, source, line) {
  const guards = []
  let r = rest.trim()
  for (;;) {
    const g = r.match(/^s\.(require\w+)\((.*)$/)
    if (!g) break
    if (!GUARDS[g[1]]) fail(source, line, `unknown guard ${g[1]}`)
    guards.push(g[1])
    r = g[2].trim()
  }
  if (/^s\.\w+\)+\s*$/.test(r)) {
    const closing = (r.match(/\)/g) ?? []).length
    if (closing !== guards.length + 1) fail(source, line, 'unbalanced registration; split across lines?')
    return {guards, handler: r.match(/^s\.(\w+)/)[1]}
  }
  if (/^func\s*\(/.test(r)) return {guards, handler: 'inline'}
  fail(source, line, `can't classify handler \`${rest.trim()}\`; keep registrations on one line as s.requireX(s.handler)`)
}

function addRoute(pattern, {guards, handler}, condition, source, line) {
  const [method, path] = pattern.includes(' ') ? pattern.split(/\s+/, 2) : ['ANY', pattern]
  if (method === 'ANY' && path.endsWith('/')) return // catch-all 404s and the SPA fallback
  let surface = guards.length ? GUARDS[guards[0]] : 'public'
  if (!guards.length && condition === 'ZE_AUTH=none') surface = 'legacy'
  else if (!guards.length && BOOTSTRAP.test(path)) surface = 'bootstrap'
  const id = `route:${method} ${path}`
  const data = {method, path, handler, surface}
  if (guards.length > 1) data.guards = guards
  if (condition) data.only = condition
  const prev = entities[id]
  if (prev) {
    // /healthz is registered identically on the full and the setup-only mux.
    if (prev.data.surface !== surface || prev.data.only !== data.only) fail(source, line, `${id} registered twice with different access`)
    return
  }
  entities[id] = {kind: 'route', label: `${method} ${path}`, data, evidence: [{kind: 'file', source, location: {line}}]}
  relationships.push({id: `guards:${surface}->${method} ${path}`, kind: 'guards', from: `surface:${surface}`, to: id})
}

for (const [source, src] of sources) {
  const lines = src.split('\n')
  const code = stripGo(src).split('\n') // comments blanked
  const bare = stripGo(src, {strings: true}).split('\n') // strings blanked too, for braces
  const stack = [] // one frame per open brace: {kind: 'cond'|'loop'|'unknown'|'other', label, alt, paths}
  code.forEach((text, i) => {
    const line = i + 1
    const opens = (bare[i].match(/\{/g) ?? []).length
    const closes = (bare[i].match(/\}/g) ?? []).length

    if (/^\s*\}\s*else\s*\{\s*$/.test(text)) {
      const top = stack[stack.length - 1]
      if (top?.kind === 'cond') [top.label, top.alt] = [top.alt, top.label]
      else if (top) top.kind = 'unknown'
      return
    }

    const reg = text.match(/\bmux\.HandleFunc\(\s*("[^"]*"(?:\s*\+\s*[\w.]+)?|[\w.]+)\s*,(.*)$/)
    if (/\bmux\.HandleFunc\(/.test(text) && !reg) fail(source, line, `can't parse registration \`${lines[i].trim()}\``)
    if (reg) {
      if (stack.some((f) => f.kind === 'unknown')) fail(source, line, 'route registered inside a condition or loop this extractor does not know')
      const pattern = reg[1].trim()
      const concat = pattern.match(/^"([A-Z]+ )"\s*\+\s*([\w.]+)$/)
      const loop = [...stack].reverse().find((f) => f.kind === 'loop')
      let patterns
      if (concat && concat[2] === 'p' && loop) patterns = loop.paths.map((p) => concat[1] + p)
      else if (concat && consts[concat[2]]) patterns = [concat[1] + consts[concat[2]]]
      else if (/^"[^"]*"$/.test(pattern)) patterns = [pattern.slice(1, -1)]
      else fail(source, line, `can't resolve route pattern ${pattern}`)
      const handler = parseHandler(reg[2], source, line)
      const cond = [...stack].reverse().find((f) => f.kind === 'cond')
      for (const p of patterns) addRoute(p, handler, cond?.label, source, line)
    }

    for (let n = 0; n < closes - opens; n++) stack.pop()
    if (opens > closes) {
      const known = CONDITIONS.find(([re]) => re.test(text))
      const loop = text.match(/^\s*for\s+_,\s*p\s*:=\s*range\s*\[\]string\{([^}]*)\}\s*\{\s*$/)
      let frame
      if (known) frame = {kind: 'cond', label: known[1], alt: known[2]}
      else if (loop) frame = {kind: 'loop', paths: [...loop[1].matchAll(/"([^"]+)"/g)].map((m) => m[1])}
      else if (/^\s*(if|for|switch|select|case|default)\b/.test(text)) frame = {kind: 'unknown'}
      else frame = {kind: 'other'}
      for (let n = 0; n < opens - closes; n++) stack.push(n === 0 ? frame : {kind: 'other'})
    }
  })
}

result({schema: 'architecture/v0', entities, relationships})
