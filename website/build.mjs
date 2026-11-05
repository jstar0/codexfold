// Builds the static CodexFold site into dist/: one page per locale plus a root
// page that sends visitors to their stored or browser language.
import { createHash } from 'node:crypto'
import { copyFile, mkdir, readFile, readdir, rm, writeFile } from 'node:fs/promises'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const here = path.dirname(fileURLToPath(import.meta.url))
const src = path.join(here, 'src')
const out = path.join(here, 'dist')
const origin = 'https://codexfold.jstar.vip'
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
const terminal = renderTerminal(await readFile(path.join(src, 'terminal.txt'), 'utf8'))

for (const code of locales) {
  const t = Object.fromEntries(Object.entries(strings[code]).map(([key, value]) =>
    [key, key.startsWith('meta.') || attributeKeys.has(key) ? value : value.replace(/SHA-256|v0\.4\.0-beta\.2/g, '<span class="nb">$&</span>')]))
  const langmenu = locales.map((other) =>
    `<li><a href="/${other}/" hreflang="${strings[other].lang}" lang="${strings[other].lang}" data-lang="${other}"${other === code ? ' aria-current="page"' : ''}>${strings[other].lang_name}</a></li>`).join('')
  const html = fill(template, {
    ...t,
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
