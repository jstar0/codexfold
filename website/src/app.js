import { deck } from './deck.js'
import { glide } from './glide.js'
import { ending } from './folds.js'

const root = document.documentElement, $ = (s) => document.querySelector(s)
root.classList.add('js')
const still = matchMedia('(prefers-reduced-motion: reduce)'), dark = matchMedia('(prefers-color-scheme: dark)')
still.addEventListener('change', () => location.reload())
const pictures = root.classList.contains('live') && deck(root, dark, () => run(), () => ready())
if (pictures) document.fonts.load('600 40px Plex').catch(() => {}).then(() => {
  pictures.layout(); const page = glide(root, pictures); ending(dark); root.classList.add('ready')
  let later, size = [innerWidth, innerHeight]
  addEventListener('resize', () => { clearTimeout(later); later = setTimeout(() => { if (innerWidth === size[0] && Math.abs(innerHeight - size[1]) < 120) return; size = [innerWidth, innerHeight]; page.keep(pictures.layout) }, 120) })
  if (location.hash) page.reach(location.hash) // the way in can be a link to a place further down
})

// ---- the film plays where it stands
$('#play').addEventListener('click', (e) => {
  const b = e.currentTarget, v = document.createElement('video')
  Object.assign(v, { src: b.dataset.src, controls: true, autoplay: true, playsInline: true, poster: b.querySelector('img').src })
  const t = Object.assign(document.createElement('track'), { kind: 'captions', src: b.dataset.captions, srclang: b.dataset.lang, label: b.dataset.label })
  v.append(t)
  const box = Object.assign(document.createElement('div'), { className: 'screen' }); box.append(v); b.replaceWith(box); v.focus(); v.play().catch(() => {})
})

// ---- the App's own window: pointing at it plays the recording
const win = $('#window')
let clip
// the recording is fetched a little before it is needed, so that it starts without a stop
function ready() {
  if (!clip) { clip = document.createElement('video'); Object.assign(clip, { muted: true, playsInline: true, preload: 'auto' }); clip.setAttribute('aria-hidden', 'true'); clip.style.opacity = 0; clip.addEventListener('playing', () => { clip.style.opacity = 1 }); win.append(clip) }
  const src = dark.matches ? win.dataset.dark : win.dataset.light
  if (!clip.src.endsWith(src)) { clip.src = src; clip.load() }
}
function run() {
  if (still.matches || (pictures && !$('.stage').classList.contains('landed'))) return
  ready()
  if (clip.paused || clip.ended) { clip.currentTime = 0; clip.play().catch(() => {}) }
}
win.addEventListener('pointerenter', (e) => e.pointerType === 'mouse' && run()); win.addEventListener('click', run)
dark.addEventListener('change', () => { if (clip) { clip.remove(); clip = null } })

// ---- install
const tabs = [...document.querySelectorAll('[role=tab]')], choose = (tab, focus) => {
  tab.parentElement.style.setProperty('--at', tabs.indexOf(tab))
  for (const t of tabs) { const on = t === tab; t.setAttribute('aria-selected', on); t.tabIndex = on ? 0 : -1; document.getElementById(t.getAttribute('aria-controls')).hidden = !on }
  if (focus) tab.focus()
}
tabs.forEach((t, i) => {
  t.addEventListener('click', () => choose(t))
  t.addEventListener('keydown', (e) => { const d = { ArrowRight: 1, ArrowLeft: -1 }[e.key]; if (d) choose(tabs[(i + d + tabs.length) % tabs.length], true) })
})
const system = navigator.userAgentData?.platform || navigator.platform || ''
choose(tabs[/win/i.test(system) ? 2 : /mac|iphone|ipad/i.test(system) ? 1 : 0])
for (const b of document.querySelectorAll('.cmd button')) b.addEventListener('click', async () => {
  const label = b.textContent, status = $('#status')
  try { await navigator.clipboard.writeText(b.parentElement.querySelector('pre').textContent) } catch { return }
  b.textContent = status.textContent = status.dataset.copied; setTimeout(() => { b.textContent = label; status.textContent = '' }, 1600)
})
for (const a of document.querySelectorAll('.langs a')) a.addEventListener('click', () => { try { localStorage.setItem('cf-lang', a.dataset.lang) } catch {} })
