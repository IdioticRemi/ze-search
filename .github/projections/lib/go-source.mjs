// Small Go source helpers shared by the extractors: blank out comments (and,
// optionally, string contents) without moving any line or column, and parse
// import specs. Not a Go parser; enough for registration and import scans.

export function stripGo(src, {strings = false} = {}) {
  let out = ''
  let i = 0
  const blank = (s) => s.replace(/[^\n]/g, ' ')
  while (i < src.length) {
    const c = src[i]
    const next = src[i + 1]
    if (c === '/' && next === '/') {
      const end = src.indexOf('\n', i)
      const stop = end === -1 ? src.length : end
      out += blank(src.slice(i, stop))
      i = stop
    } else if (c === '/' && next === '*') {
      const end = src.indexOf('*/', i + 2)
      const stop = end === -1 ? src.length : end + 2
      out += blank(src.slice(i, stop))
      i = stop
    } else if (c === '"' || c === "'" || c === '`') {
      let j = i + 1
      while (j < src.length && src[j] !== c) {
        if (c !== '`' && src[j] === '\\') j++
        if (c !== '`' && src[j] === '\n') break
        j++
      }
      const lit = src.slice(i, j + 1)
      out += strings ? c + blank(lit.slice(1, -1)) + (lit.length > 1 ? c : '') : lit
      i = j + 1
    } else {
      out += c
      i++
    }
  }
  return out
}

// Returns [{path, name}] for each import spec; name is the alias, or '' when
// the package is imported under its own name.
export function goImports(src) {
  const code = stripGo(src)
  const specs = []
  const spec = /(?:^|\s)([A-Za-z_]\w*|\.|_)?\s*"([^"]+)"/g
  for (const m of code.matchAll(/^import\s*\(([\s\S]*?)\)/gm)) {
    for (const s of m[1].matchAll(spec)) specs.push({path: s[2], name: s[1] ?? ''})
  }
  for (const m of code.matchAll(/^import\s+([A-Za-z_]\w*|\.|_)?\s*"([^"]+)"/gm)) {
    specs.push({path: m[2], name: m[1] ?? ''})
  }
  return specs
}

// The identifier a file uses for an imported package, or null if it doesn't
// import it (or imports it blank or dot).
export function localName(src, path) {
  const imp = goImports(src).find((s) => s.path === path)
  if (!imp || imp.name === '_' || imp.name === '.') return null
  return imp.name || path.slice(path.lastIndexOf('/') + 1)
}
