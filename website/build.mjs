// Builds the site into dist/: one page per language, and a root page that sends visitors to theirs.
import { createHash } from 'node:crypto'
import { cp, mkdir, readFile, readdir, rm, writeFile } from 'node:fs/promises'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const here = path.dirname(fileURLToPath(import.meta.url)), src = path.join(here, 'src'), out = path.join(here, 'dist'), assets = path.join(out, 'assets')
const origin = 'https://codexfold.jstar0.com', locales = ['zh-cn', 'zh-tw', 'en']
const read = (name) => readFile(path.join(src, name), 'utf8')
const escapeHtml = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')

await rm(out, { recursive: true, force: true })
await mkdir(assets, { recursive: true })
// Every file that may change carries a hash of what is in it, because assets are cached for good.
async function publish(name, body) {
  const ext = path.extname(name), file = `${path.basename(name, ext)}.${createHash('sha256').update(body).digest('hex').slice(0, 10)}${ext}`
  await writeFile(path.join(assets, file), body)
  return file
}
await cp(path.join(src, 'fonts'), assets, { recursive: true })
await cp(path.join(src, 'mark.svg'), path.join(assets, 'mark.svg'))
const media = {}
for (const name of await readdir(path.join(src, 'media'))) if (!name.startsWith('.')) media[name] = await publish(name, await readFile(path.join(src, 'media', name)))
const css = await publish('style.css', await read('style.css'))
const sizes = await publish('sizes.js', await read('sizes.js'))
const link = async (name, uses) => { let body = await read(name); for (const [a, b] of Object.entries(uses)) body = body.replace(`./${a}`, `./${b}`); return publish(name, body) }
const field = await link('field.js', { 'sizes.js': sizes }), stripJs = await link('strip.js', { 'field.js': field })
const both = { 'field.js': field, 'strip.js': stripJs }, js = await link('app.js', { 'deck.js': await link('deck.js', both), 'glide.js': await publish('glide.js', await read('glide.js')), 'folds.js': await link('folds.js', both) })

// ---- the strip, drawn to scale as in the App: flat is what is on disk, pleats are what was folded away
const FLAT = 15.3 / 53.5, n = (v) => +v.toFixed(2)
function pleats(x, width, y, h, depth, count) {
  let s = ''
  const w = width / count / 2
  for (let i = 0; i < count * 2; i++) {
    const a = x + i * w, b = a + w + .3, front = i % 2 === 0, l = front ? 0 : depth, r = front ? depth : 0
    s += `<path class="${front ? 'front' : 'back'}" d="M${n(a)} ${n(y + l)}L${n(b)} ${n(y + r)}V${n(y + r + h)}L${n(a)} ${n(y + l + h)}Z"/>`
  }
  return s
}
const flat = (x, w, y, h, r) => `<path class="flat" d="M${n(x + w + .3)} ${y}H${n(x + r)}A${r} ${r} 0 0 0 ${n(x)} ${n(y + r)}V${n(y + h - r)}A${r} ${r} 0 0 0 ${n(x + r)} ${n(y + h)}H${n(x + w + .3)}Z"/>`
const strip = `<svg class="strip" viewBox="0 0 1000 135" preserveAspectRatio="none" aria-hidden="true">${flat(0, FLAT * 1000, 0, 135, 9)}${pleats(FLAT * 1000, (1 - FLAT) * 250, 0, 135, 10, 11)}</svg>`
const glyph = `<svg viewBox="0 0 18 11" aria-hidden="true"><path fill="currentColor" d="M6.02 0H1.6A1.6 1.6 0 0 0 0 1.6V7.4A1.6 1.6 0 0 0 1.6 9H6.02Z"/>${[0, 1, 2, 3, 4, 5].map((i) => `<path fill="currentColor" opacity="${i % 2 ? 1 : .5}" d="M${6 + i * 2} ${i % 2 ? 2 : 0}l2 ${i % 2 ? -2 : 2}v9l-2 ${i % 2 ? 2 : -2}z"/>`).join('')}</svg>`
const end = `<svg class="end-strip" viewBox="0 0 1000 500" preserveAspectRatio="none" aria-hidden="true"><path class="flat" d="M0 0H780.5V476H0Z"/>${pleats(780, 220, 0, 476, 24, 6)}</svg>`

// ---- three small drawings out of the same lines
const bar = (x, y, h, cells) => { let s = ''; for (const [c, w] of cells) { s += `<rect class="c${c}" x="${n(x)}" y="${y}" width="${n(w + .3)}" height="${h}"/>`; x += w } return [s, x] }
const session = [[1, 62], [0, 38], [2, 74], [0, 24], [5, 46], [0, 52], [2, 74], [0, 18], [3, 56], [5, 46], [0, 30], [1, 62]]
const cut = (cells, k) => cells.map(([c, w]) => [c, w * k])
function draws(t) {
  const label = (x, y, s, anchor = 'start') => `<text x="${x}" y="${y}" text-anchor="${anchor}">${t[s]}</text>`, H = 54, all = session.reduce((s, c) => s + c[1], 0)
  const folded = (y, k = 1) => flat(0, all * .3 * k, y, H, 6) + pleats(all * .3 * k, all * .175 * k, y, H, 5, 8)
  const [writing, x1] = bar(0, 30, H, cut(session, .86))
  const [a] = bar(0, 30, H, session), [b] = bar(0, 160, H, session)
  let x = 0; const ticks = session.map(([, w]) => { x += w; return `<path class="match" d="M${x} ${30 + H + 6}V${160 - 6}"/>` }).join('')
  const k = .475 * all
  const svg = (h, body, name) => `<svg class="draw" viewBox="0 0 600 ${h}" role="img" aria-label="${name}">${body}</svg>`
  return {
    'draw.1': svg(222, `${label(0, 16, 'draw.writing')}${writing}<rect class="caret" x="${n(x1 + 5)}" y="30" width="4" height="${H}"/>${label(0, 146, 'draw.idle')}<path class="room" d="M${n(k)} 160.8H${all - 8}a7 7 0 0 1 7 7v38.4a7 7 0 0 1 -7 7H${n(k)}"/>${folded(160)}`, t['how.1t']),
    'draw.2': svg(244, `${label(0, 16, 'draw.old')}${a}${ticks}${b}${label(0, 238, 'draw.new')}`, t['how.2t']),
    'draw.3': svg(100, `${label(n(k + 6), 16, 'draw.more')}${folded(30)}${bar(k, 30, H, [[1, 54], [0, 38], [3, 60], [0, 28], [2, 48]])[0]}<rect class="caret" x="${n(k + 233)}" y="30" width="4" height="${H}"/>`, t['how.3t']),
  }
}

const strings = Object.fromEntries(await Promise.all(locales.map(async (code) => [code, JSON.parse(await read(`locales/${code}.json`))])))
for (const code of locales) for (const key of Object.keys(strings.en)) if (!(key in strings[code])) throw new Error(`${code} is missing ${key}`)
const alternates = [...locales.map((code) => `<link rel="alternate" hreflang="${strings[code].lang}" href="${origin}/${code}/">`), `<link rel="alternate" hreflang="x-default" href="${origin}/">`].join('\n')
const fill = (template, values) => template.replace(/\{\{([\w.]+)\}\}/g, (m, key) => { if (!(key in values)) throw new Error(`missing value for ${m}`); return values[key] })
const page = await read('page.html')

for (const code of locales) {
  const t = strings[code], file = (name) => { if (!media[name]) throw new Error(`missing media ${name}`); return media[name] }
  const html = fill(page.replace(/\{\{cmd:([^}]+)\}\}/g, (m, c) => `<div class="cmd"><pre>${escapeHtml(c.replaceAll('|', '\n'))}</pre><button type="button">${t['copy.label']}</button></div>`), {
    ...t, ...draws(t), code, origin, alternates, css, js, glyph, strip, pleats: end, canonical: `${origin}/${code}/`, og: file(`og-${code}.jpg`),
    langs: locales.map((l) => `<a href="/${l}/" hreflang="${strings[l].lang}" lang="${strings[l].lang}" data-lang="${l}"${l === code ? ' aria-current="page"' : ''}>${strings[l].lang_name}</a>`).join(''),
    'film.file': file(`film-${code}.mp4`), 'film.poster': file(`film-${code}.webp`), 'film.captions': file(`film-${code}.vtt`),
    'app.light': file(`app-${code}-light.webp`), 'app.dark': file(`app-${code}-dark.webp`), 'app.light.clip': file(`app-${code}-light.mp4`), 'app.dark.clip': file(`app-${code}-dark.mp4`),
  })
  await mkdir(path.join(out, code), { recursive: true })
  await writeFile(path.join(out, code, 'index.html'), html)
}
const langlinks = locales.map((code) => `<a href="/${code}/" lang="${strings[code].lang}" hreflang="${strings[code].lang}">${strings[code].lang_name}</a>`).join('')
await writeFile(path.join(out, 'index.html'), fill(await read('root.html'), { alternates, langlinks }))
await writeFile(path.join(out, '_redirects'), '/fr/* /en/ 301\n')
await writeFile(path.join(out, '_headers'), ['/assets/*', '  Cache-Control: public, max-age=31536000, immutable', '/*', '  X-Content-Type-Options: nosniff', '  Referrer-Policy: strict-origin-when-cross-origin', ''].join('\n'))
console.log(`built ${locales.length} languages`)
