// Provider registry: the provider types that packages under internal/providers
// register, the search verticals each serves and the optional interfaces its
// Client implements. Asks the registry itself: a throwaway Go probe, mapped
// into the module with -overlay so nothing is written to the revision, prints
// provider.Types(). Capabilities assume each adapter's factory returns its
// package's *Client; a registered type without one fails the extraction.
import {execFileSync} from 'node:child_process'
import {mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs'
import {tmpdir} from 'node:os'
import {join} from 'node:path'
import {request, result} from '@githubnext/projections-sdk/extractor'
import {stripGo} from '../lib/go-source.mjs'

if (!request.subjectExists('internal/provider/provider.go')) {
  result({entities: {}, missingInputs: ['internal/provider/provider.go']})
  process.exit(0)
}

const root = request.root
const files = request.files().sort()
const read = (f) => readFileSync(join(root, f), 'utf8')
const goFiles = (dir) => files.filter((f) => f.startsWith(`${dir}/`) && !f.slice(dir.length + 1).includes('/') && f.endsWith('.go') && !f.endsWith('_test.go'))
const mod = read('go.mod').match(/^module\s+(\S+)/m)[1]
const contract = goFiles('internal/provider').map((f) => stripGo(read(f))).join('\n')

const packages = [...new Set(files.map((f) => f.match(/^internal\/providers\/([a-z0-9_]+)\/[^/]+\.go$/)?.[1]).filter(Boolean))].sort()

const CAPABILITIES = [
  ['suggester', 'Suggester', 'Suggester: autocomplete'],
  ['tester', 'Tester', 'Tester: Test connection'],
  ['policy', 'Policy', 'Policy: limits caching or AI'],
].filter(([, iface]) => new RegExp(`\\btype ${iface} interface\\b`).test(contract))

const probeable = new Set(
  packages.filter((p) => {
    const src = goFiles(`internal/providers/${p}`).map((f) => stripGo(read(f))).join('\n')
    return /\btype Client struct\b/.test(src) && /\bType\s*=\s*"/.test(src)
  }),
)

const imports = packages.map((p, i) => (probeable.has(p) ? `\tp${i} "${mod}/internal/providers/${p}"` : `\t_ "${mod}/internal/providers/${p}"`))
const probes = packages
  .map((p, i) =>
    probeable.has(p)
      ? `\tadd(p${i}.Type, "${p}", reflect.TypeOf((*p${i}.Client)(nil)))`
      : '',
  )
  .filter(Boolean)

const probe = `package main

import (
	"encoding/json"
	"os"
	"reflect"

	"${mod}/internal/provider"
${imports.join('\n')}
)

type caps struct {
	Pkg  string          \`json:"pkg"\`
	Caps map[string]bool \`json:"caps"\`
}

func main() {
	out := map[string]caps{}
	has := func(t reflect.Type, iface any) bool { return t.Implements(reflect.TypeOf(iface).Elem()) }
	add := func(typ, pkg string, t reflect.Type) {
		out[typ] = caps{pkg, map[string]bool{${CAPABILITIES.map(([id, iface]) => `"${id}": has(t, (*provider.${iface})(nil))`).join(', ')}}}
	}
	_ = has
	_ = add
${probes.join('\n')}
	json.NewEncoder(os.Stdout).Encode(map[string]any{"types": provider.Types(), "caps": out})
}
`

const tmp = mkdtempSync(join(tmpdir(), 'ze-provider-probe-'))
let out
try {
  const probeFile = join(tmp, 'main.go')
  writeFileSync(probeFile, probe)
  const overlay = join(tmp, 'overlay.json')
  writeFileSync(overlay, JSON.stringify({Replace: {[join(root, 'zzprojectionsprobe', 'main.go')]: probeFile}}))
  out = execFileSync('go', ['run', '-overlay', overlay, './zzprojectionsprobe'], {
    cwd: root,
    // Offline and read-only: no module or toolchain downloads, no go.mod edits.
    env: {...process.env, GOPROXY: 'off', GONOPROXY: '', GOPRIVATE: '', GONOSUMDB: '', GOFLAGS: '-mod=readonly', GOTOOLCHAIN: 'local', GOWORK: 'off'},
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'inherit'],
  })
} finally {
  rmSync(tmp, {recursive: true, force: true})
}

const {types, caps} = JSON.parse(out)
const VERTICAL_LABELS = {web: 'Web', images: 'Images', news: 'News', videos: 'Videos', maps: 'Maps'}

const entities = {}
const relationships = []
for (const t of types) {
  const c = caps[t.type]
  if (!c) throw new Error(`provider type ${t.type} is registered but no internal/providers/*/Client declares it as Type`)
  const data = {type: t.type, description: t.description}
  if (t.privacyNote) data.privacyNote = t.privacyNote
  if (t.pricingNote) data.pricingNote = t.pricingNote
  entities[`provider:${t.type}`] = {
    kind: 'provider',
    label: t.name,
    data,
    evidence: [{kind: 'file', source: `internal/providers/${c.pkg}`}],
  }
  for (const v of t.verticals ?? []) {
    entities[`vertical:${v}`] ??= {kind: 'vertical', label: VERTICAL_LABELS[v] ?? v, data: {vertical: v}}
    relationships.push({id: `serves:${t.type}->${v}`, kind: 'serves', from: `provider:${t.type}`, to: `vertical:${v}`})
  }
  for (const [id, , label] of CAPABILITIES) {
    if (!c.caps[id]) continue
    entities[`capability:${id}`] ??= {kind: 'capability', label, data: {}}
    relationships.push({id: `implements:${t.type}->${id}`, kind: 'implements', from: `provider:${t.type}`, to: `capability:${id}`})
  }
}

result({schema: 'architecture/v0', entities, relationships})
