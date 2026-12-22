// Builds the static CodexFold site into dist/: one page per locale plus a root
// page that sends visitors to their stored or browser language.
import { createHash } from 'node:crypto'
import { copyFile, mkdir, readFile, readdir, rm, writeFile } from 'node:fs/promises'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const here = path.dirname(fileURLToPath(import.meta.url))
const src = path.join(here, 'src')
const out = path.join(here, 'dist')
// The site always names the version in the repository's VERSION file.
const version = `v${(await readFile(path.join(here, '..', 'VERSION'), 'utf8')).trim()}`
const origin = 'https://codexfold.jstar0.com'
const locales = ['en', 'zh-cn', 'zh-tw', 'fr']

// Illustration rows: [kind, width]. "u" is content unique to that session;
// o1-o4 are pieces repeated across sessions and kept once in the store.
const rows = [
  [['o1', 6], ['u', 8], ['o2', 10], ['u', 5], ['o3', 7], ['u', 6], ['o2', 10], ['u', 4]],
  [['o1', 6], ['u', 7], ['o3', 7], ['u', 9], ['o2', 10], ['u', 5], ['o4', 8]],
  [['o1', 6], ['u', 6], ['o4', 8], ['u', 7], ['o2', 10], ['u', 8], ['o3', 7], ['u', 5], ['o2', 10]],
]
const store = [['o1', 6], ['o2', 10], ['o3', 7], ['o4', 8]]
const ref = 0.9
// Strings placed inside HTML attributes stay plain text.
const attributeKeys = new Set(['nav.lang', 'hero.copied', 'viz.label', 'viz.fold', 'viz.unfold', 'viz.before', 'viz.after'])

// Endpoint readings from the maintainer's Mac. The curves drawn on the page
// show steady operation and end exactly at these values.
const reading = JSON.parse(await readFile(path.join(src, 'data', 'mac-reading.json'), 'utf8'))
const savedBytes = reading.logicalBytes - reading.physicalBytes
const gb = (bytes) => `${(bytes / 1e9).toFixed(1)} GB`

function seeded(seed) {
  return () => {
    seed = (seed * 1664525 + 1013904223) % 4294967296
    return seed / 4294967296
  }
}

// Growth weight for a bucket starting at a local (UTC+8) hour: busy while people work.
const busy = (hour, day) => (day === 0 || day === 6 ? 0.35 : 1) * (hour >= 9 && hour < 23 ? 1 : 0.12)

function steadyHistory() {
  const n = 120, step = 6 * 3600e3, end = Date.parse(reading.capturedAt)
  const random = seeded(7)
  const weights = Array.from({ length: n }, (_, i) => {
    const local = new Date(end - (n - 1 - i) * step + 8 * 3600e3)
    return busy(local.getUTCHours(), local.getUTCDay()) * (0.6 + random())
  })
  const total = weights.reduce((sum, w) => sum + w, 0)
  const startLogical = reading.logicalBytes * 0.58
  const endRatio = reading.physicalBytes / reading.logicalBytes
  let logical = startLogical
  return weights.map((w, i) => {
    logical += (reading.logicalBytes - startLogical) * w / total
    const progress = i / (n - 1)
    const ratio = 0.275 + (endRatio - 0.275) * (1 - (1 - progress) ** 2)
    return { l: i === n - 1 ? reading.logicalBytes : logical, p: i === n - 1 ? reading.physicalBytes : logical * ratio }
  })
}

function steadySaved() {
  const n = 24, end = Date.parse(reading.capturedAt)
  const random = seeded(11)
  const weights = Array.from({ length: n }, (_, i) => {
    const local = new Date(end - (n - 1 - i) * 3600e3 + 8 * 3600e3)
    return busy(local.getUTCHours(), 1) * (0.5 + random())
  })
  const total = weights.reduce((sum, w) => sum + w, 0)
  let saved = savedBytes - 0.62e9
  return weights.map((w, i) => (i === n - 1 ? savedBytes : (saved += 0.62e9 * w / total)))
}

// Same domain rule as the menu-bar app's compact chart.
function sparkPaths(values, width, height) {
  const min = Math.min(...values), max = Math.max(...values)
  const pad = Math.max((max - min) * 0.35, max * 0.02, 1)
  const low = Math.max(0, min - pad), high = max + pad
  const points = values.map((v, i) => [i / (values.length - 1) * width, height - (v - low) / (high - low) * height])
  const line = 'M' + points.map(([x, y]) => `${x.toFixed(1)},${y.toFixed(1)}`).join('L')
  return { line, area: `${line}L${width},${height}L0,${height}Z` }
}

function historyPaths(points, width, height) {
  const top = reading.logicalBytes * 1.08
  const xy = (key) => points.map((point, i) => [i / (points.length - 1) * width, height - point[key] / top * height])
  const path = (pairs) => pairs.map(([x, y], i) => `${i ? 'L' : 'M'}${x.toFixed(1)},${y.toFixed(1)}`).join('')
  const logical = xy('l'), physical = xy('p')
  return { logical: path(logical), physical: path(physical), area: `${path(logical)}L${path(physical.toReversed()).slice(1)}Z` }
}

// Decorative session-log backdrop. Spans marked as repeats fold into ticks.
function renderLogs() {
  const pieces = {
    o1: '# AGENTS.md\\n- Keep changes focused. Follow existing conventions. Run the tests before you finish.',
    o2: 'package pack\\n\\n// Build writes one verified generation of packed objects.\\nfunc Build(ctx context.Context, store *Store) error {',
    o3: 'ok  \\tgithub.com/samekind/codexfold/internal/pack\\t1.84s\\nok  \\tgithub.com/samekind/codexfold/internal/fold\\t0.92s',
    o4: '09:14:22 WARN restore: retrying after transient EAGAIN on manifest read',
  }
  const asks = ['Why does pack doctor report one stale generation?', 'Make the restore path verify size before hashing.', 'Add a dry run to gc and show what it would remove.', 'Explain the fold manifest format in the README.', 'The Windows tray shows an old build. Check the version handshake.', 'Run the storage tests again with -race.']
  const seen = new Set()
  const mark = (kind) => {
    const cls = seen.has(kind) ? `m ${kind} dup` : `m ${kind}`
    seen.add(kind)
    return `<span class="${cls}">${escapeHtml(pieces[kind])}</span>`
  }
  const lines = []
  for (let turn = 0; turn < 7; turn++) {
    const id = (n) => `call_${(turn * n + 811).toString(36)}`
    lines.push(`"instructions":"${mark('o1')}","type":"turn_context","cwd":"/work/codexfold"}`)
    lines.push(`{"type":"message","role":"user","text":"${escapeHtml(asks[turn % asks.length])}"}`)
    lines.push(`"output":"${mark(turn % 3 === 2 ? 'o4' : 'o2')}","type":"function_call_output","call_id":"${id(7919)}"}`)
    lines.push(`{"type":"function_call","name":"shell","arguments":"{\\"command\\":[\\"go\\",\\"test\\",\\"./...\\"]}"}`)
    lines.push(`"output":"${mark('o3')}","type":"function_call_output","call_id":"${id(6151)}"}`)
  }
  return lines.map((line) => `<div>${line}</div>`).join('')
}

const escapeHtml = (text) => text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
const hashed = (name, body) => {
  const digest = createHash('sha256').update(body).digest('hex').slice(0, 10)
  const ext = path.extname(name)
  return `${path.basename(name, ext)}.${digest}${ext}`
}

function renderViz(t) {
  const sum = (blocks, folded) => blocks.reduce((total, [kind, w]) => total + (folded && kind !== 'u' ? ref : w), 0)
  const max = Math.max(...rows.map((blocks) => sum(blocks, false)))
  const strip = (blocks, before, after, dupes) => {
    const cells = blocks.map(([kind, w]) => {
      const cls = kind === 'u' ? 'b' : `b ${kind}${dupes ? ' dup' : ''}`
      return `<span class="${cls}" style="--w:${w}"></span>`
    }).join('')
    return `<span class="strip" style="--before:${before};--after:${after};--max:${max};--ref:${ref}">${cells}</span>`
  }
  const sessionRows = rows.map((blocks, i) =>
    `<div class="row"><span class="row-label">${t['viz.session']} ${i + 1}</span>${strip(blocks, sum(blocks, false), sum(blocks, true), true)}</div>`)
  const storeRow = `<div class="row store"><span class="row-label">${t['viz.store']}</span>${strip(store, 0, sum(store, false), false)}</div>`
  return `<div class="rows" aria-hidden="true">${sessionRows.join('')}${storeRow}</div>`
}

function renderTerminal(raw) {
  return raw.trimEnd().split('\n').map((line) => {
    if (line.startsWith('$ ')) return `<span class="p">$ </span><span class="c">${escapeHtml(line.slice(2))}</span>`
    if (line.startsWith('LAYER')) return `<span class="h">${escapeHtml(line)}</span>`
    return escapeHtml(line).replace(/\b(verified=true|issues=0)\b/g, '<span class="ok">$1</span>')
  }).join('\n')
}

function fill(template, values) {
  return template.replace(/\{\{([\w.]+)\}\}/g, (match, key) => {
    if (!(key in values)) throw new Error(`missing value for ${match}`)
    return values[key]
  })
}

await rm(out, { recursive: true, force: true })
await mkdir(path.join(out, 'assets'), { recursive: true })

const css = await readFile(path.join(src, 'style.css'))
const js = await readFile(path.join(src, 'app.js'))
const cssName = hashed('style.css', css)
const jsName = hashed('app.js', js)
await writeFile(path.join(out, 'assets', cssName), css)
await writeFile(path.join(out, 'assets', jsName), js)
for (const font of await readdir(path.join(src, 'fonts'))) {
  await copyFile(path.join(src, 'fonts', font), path.join(out, 'assets', font))
}
await copyFile(path.join(src, 'mark.svg'), path.join(out, 'assets', 'mark.svg'))

const strings = Object.fromEntries(await Promise.all(locales.map(async (code) =>
  [code, JSON.parse(await readFile(path.join(src, 'locales', `${code}.json`), 'utf8'))])))
const keys = Object.keys(strings.en)
for (const code of locales) {
  const missing = keys.filter((key) => !(key in strings[code]))
  if (missing.length) throw new Error(`${code} is missing ${missing.join(', ')}`)
}

const alternates = [
  ...locales.map((code) => `<link rel="alternate" hreflang="${strings[code].lang}" href="${origin}/${code}/">`),
  `<link rel="alternate" hreflang="x-default" href="${origin}/">`,
].join('\n')
const template = await readFile(path.join(src, 'page.html'), 'utf8')
const logs = renderLogs()
const terminal = renderTerminal(await readFile(path.join(src, 'terminal.txt'), 'utf8'))

for (const code of locales) {
  const t = Object.fromEntries(Object.entries(strings[code]).map(([key, value]) =>
    [key, key.startsWith('meta.') || attributeKeys.has(key) ? value : value.replaceAll('{{version}}', version).replace(/SHA-256|v\d+\.\d+\.\d+(-[\w.]+)?/g, '<span class="nb">$&</span>')]))
  const langmenu = locales.map((other) =>
    `<li><a href="/${other}/" hreflang="${strings[other].lang}" lang="${strings[other].lang}" data-lang="${other}"${other === code ? ' aria-current="page"' : ''}>${strings[other].lang_name}</a></li>`).join('')
  const spark = sparkPaths(steadySaved(), 300, 40)
  const history = historyPaths(steadyHistory(), 600, 150)
  const pct = Math.round(savedBytes / reading.logicalBytes * 100)
  const summary = `${t['app.saved']} ${gb(savedBytes)} (${pct}%), ${t['app.original']} ${gb(reading.logicalBytes)}, ${t['app.usage']} ${gb(reading.physicalBytes)}`
  const html = fill(template, {
    ...t,
    logs,
    'mac.pct': String(pct),
    'mac.saved': gb(savedBytes),
    'mac.logical': gb(reading.logicalBytes),
    'mac.physical': gb(reading.physicalBytes),
    'mac.line': spark.line,
    'mac.area': spark.area,
    'mac.a11y': `CodexFold, macOS: ${summary}`,
    'win.ratio': `${(savedBytes / reading.logicalBytes * 100).toFixed(1)}%`,
    'win.logical': history.logical,
    'win.physical': history.physical,
    'win.area': history.area,
    'win.a11y': `CodexFold, Windows: ${summary}`,
    version,
    readme: code.startsWith('zh') ? 'README.zh-CN.md' : 'README.md',
    canonical: `${origin}/${code}/`,
    home: `/${code}/`,
    alternates,
    langmenu,
    css: cssName,
    js: jsName,
    viz: renderViz(t),
    terminal,
  })
  await mkdir(path.join(out, code), { recursive: true })
  await writeFile(path.join(out, code, 'index.html'), html)
}

const langlinks = locales.map((code) => `<a href="/${code}/" lang="${strings[code].lang}" hreflang="${strings[code].lang}">${strings[code].lang_name}</a>`).join('')
await writeFile(path.join(out, 'index.html'), fill(await readFile(path.join(src, 'root.html'), 'utf8'), { alternates, langlinks }))

await writeFile(path.join(out, '_headers'), [
  '/assets/*',
  '  Cache-Control: public, max-age=31536000, immutable',
  '/*',
  '  X-Content-Type-Options: nosniff',
  '  Referrer-Policy: strict-origin-when-cross-origin',
  '',
].join('\n'))

console.log(`built ${locales.length} locales into ${path.relative(process.cwd(), out) || out}`)
