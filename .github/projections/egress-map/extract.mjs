// Egress map: which Go packages make the server talk to the outside world, and
// through what. Untrusted URLs must go through internal/fetch (SSRF-hardened);
// only providers, ai and fetch itself may build their own HTTP clients
// (internal/archtest enforces this, and this uses the same client set). Reads
// import specs and identifiers with comments stripped; tests are ignored.
import {readFileSync} from 'node:fs'
import {join} from 'node:path'
import {request, result} from '@githubnext/projections-sdk/extractor'
import {goImports, localName, stripGo} from '../lib/go-source.mjs'

if (!request.subjectExists('go.mod')) {
  result({entities: {}, missingInputs: ['go.mod']})
  process.exit(0)
}

const read = (f) => readFileSync(join(request.root, f), 'utf8')
const mod = read('go.mod').match(/^module\s+(\S+)/m)[1]
const FETCH = 'internal/fetch'
const esc = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

const pkgs = new Map() // dir -> {imports:Set, ownClient:[], fetchFiles:[]}
const files = request
  .files()
  .filter((f) => /^(internal|cmd)\/.+\.go$/.test(f) && !f.endsWith('_test.go') && !f.startsWith('internal/archtest/'))
  .sort()
for (const f of files) {
  const dir = f.slice(0, f.lastIndexOf('/'))
  const src = read(f)
  const code = stripGo(src, {strings: true})
  const p = pkgs.get(dir) ?? {imports: new Set(), ownClient: [], fetchFiles: []}
  for (const imp of goImports(src)) {
    if (imp.path.startsWith(`${mod}/`)) p.imports.add(imp.path.slice(mod.length + 1))
  }
  const http = localName(src, 'net/http')
  if (http && new RegExp(`\\b${esc(http)}\\.(Client|Transport|DefaultClient|DefaultTransport|Get|Post|PostForm|Head)\\b`).test(code)) {
    p.ownClient.push(f)
  }
  // fetch.New / fetch.Client is egress; the ZE_FETCH_STUB hooks and validators are not.
  const fetch = localName(src, `${mod}/${FETCH}`)
  if (fetch && new RegExp(`\\b${esc(fetch)}\\.(New|Client)\\b`).test(code)) p.fetchFiles.push(f)
  pkgs.set(dir, p)
}

const entities = {}
const relationships = []
const pkgId = (dir) => `package:${dir}`
const addPkg = (dir, kind) => {
  entities[pkgId(dir)] ??= {kind, label: dir, data: {path: dir}}
}
const addEvidence = (dir, sources) => {
  const e = entities[pkgId(dir)]
  const all = new Set([...(e.evidence ?? []).map((x) => x.source), ...sources])
  e.evidence = [...all].sort().map((source) => ({kind: 'file', source}))
}

entities['destination:untrusted'] = {
  kind: 'destination',
  label: 'Untrusted public URLs',
  data: {description: 'https:443, public unicast IPs, checked at dial time'},
}
entities['destination:known'] = {
  kind: 'destination',
  label: 'Provider, AI and local endpoints',
  data: {description: 'Hosted provider APIs, operator-configured SearXNG and AI endpoints, the local healthcheck'},
}

const egress = new Set()
if (pkgs.has(FETCH)) {
  addPkg(FETCH, 'gateway')
  egress.add(FETCH)
  relationships.push({id: `dials:${FETCH}->untrusted`, kind: 'dials', from: pkgId(FETCH), to: 'destination:untrusted'})
}
for (const [dir, p] of pkgs) {
  if (dir === FETCH) continue
  if (p.fetchFiles.length && pkgs.has(FETCH)) {
    addPkg(dir, 'package')
    egress.add(dir)
    addEvidence(dir, p.fetchFiles)
    relationships.push({id: `via-fetch:${dir}`, kind: 'fetches via', from: pkgId(dir), to: pkgId(FETCH)})
  }
  if (p.ownClient.length) {
    addPkg(dir, 'package')
    egress.add(dir)
    entities[pkgId(dir)].data.ownClient = true
    addEvidence(dir, p.ownClient)
    relationships.push({id: `own-client:${dir}`, kind: 'own client', from: pkgId(dir), to: 'destination:known'})
  }
}

// One hop up: who wires each egress package in.
for (const [dir, p] of pkgs) {
  for (const imp of p.imports) {
    if (!egress.has(imp) || imp === dir || imp === FETCH) continue
    addPkg(dir, 'caller')
    relationships.push({id: `uses:${dir}->${imp}`, kind: 'uses', from: pkgId(dir), to: pkgId(imp)})
  }
}

result({schema: 'architecture/v0', entities, relationships})
