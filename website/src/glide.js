// The page keeps its own scroll, so the scroll bar, links, search and touch work as anywhere. The wheel and the keys only
// say how far to go, and the page follows with some weight. Let go of it in the middle of a move and it finishes the move.
export function glide(root, picture) {
  const touch = matchMedia('(hover: none) and (pointer: coarse)').matches, limit = () => document.documentElement.scrollHeight - innerHeight
  let at = scrollY, goal = at, speed = 0, run = 0, last = 0, firm = 9, way = 0, held = false, later = 0, seen = scrollY, ours = 0
  picture.follow(() => (run ? at : scrollY))
  const stop = () => { cancelAnimationFrame(run); run = 0; speed = 0 }
  const step = (now) => {
    const dt = Math.min(.034, (now - last) / 1000 || .016); last = now
    for (let n = 0; n < 2; n++) { speed += ((goal - at) * firm * firm - speed * 2 * firm) * dt / 2; at += speed * dt / 2 }
    const done = Math.abs(goal - at) < .4 && Math.abs(speed) < 12; if (done) at = goal
    ours = now; scrollTo({ top: at, behavior: 'instant' }); picture.wake()
    if (done) { run = 0; speed = 0 } else run = requestAnimationFrame(step)
  }
  const to = (y, f) => { goal = Math.max(0, Math.min(limit(), y)); firm = f; if (!run) { at = scrollY; last = performance.now(); run = requestAnimationFrame(step) } }
  const settle = () => { if (held) return; const y = run ? goal : scrollY, r = picture.rest(y, way); if (Math.abs(r - y) > 2) to(r, Math.max(3.2, 5.2 - Math.abs(r - (run ? at : y)) / innerHeight * 1.7)) }
  const let_go = (ms) => { clearTimeout(later); later = setTimeout(settle, ms) }
  if (!touch) {
    addEventListener('wheel', (e) => {
      if (e.ctrlKey || Math.abs(e.deltaX) > Math.abs(e.deltaY) || !e.deltaY) return
      e.preventDefault(); const d = e.deltaY * (e.deltaMode === 1 ? 34 : e.deltaMode ? innerHeight : 1), s = Math.sign(d)
      if (!run) goal = at = scrollY
      if (s !== way && run) goal = at // turning round answers at once
      way = s; to(goal + d, 9); let_go(170)
    }, { passive: false })
    addEventListener('keydown', (e) => {
      if (e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented || e.target.closest('video, pre, input')) return
      const press = e.target.closest('button, a, summary'), H = innerHeight, d = { ArrowDown: 130, ArrowUp: -130, PageDown: H * .85, PageUp: -H * .85 }[e.key] || (e.key === ' ' && !press ? (e.shiftKey ? -1 : 1) * H * .85 : 0)
      if (e.key === 'Home' || e.key === 'End') { e.preventDefault(); jump(e.key === 'Home' ? 0 : limit()) } else if (d) { e.preventDefault(); if (!run) goal = scrollY; way = Math.sign(d); to(goal + d, 8); let_go(240) }
    })
  } else {
    addEventListener('touchstart', () => { held = true; clearTimeout(later); stop() }, { passive: true })
    for (const n of ['touchend', 'touchcancel']) addEventListener(n, () => { held = false; let_go(160) }, { passive: true })
  }
  addEventListener('scroll', () => { const y = scrollY; if (!run && performance.now() - ours > 120) { if (Math.abs(y - seen) > .5) way = Math.sign(y - seen); let_go(touch ? 130 : 320) } seen = y }, { passive: true })

  // to a place far away: this picture goes, that one comes
  function jump(y) {
    clearTimeout(later); stop()
    const move = () => { scrollTo({ top: y, behavior: 'instant' }); at = goal = seen = scrollY; ours = performance.now(); picture.settle() }
    if (document.startViewTransition) document.startViewTransition(move).ready.catch(() => {}); else move()
  }
  const film = document.querySelector('.film'), places = { '#film': () => picture.spot(7), '#install': () => picture.end() }
  const reach = (hash) => { const y = places[hash]?.(); if (y === undefined) return; jump(y); (hash === '#film' ? film.querySelector('button, video') : document.querySelector('.install [role=tab][aria-selected=true]'))?.focus({ preventScroll: true }) }
  for (const a of document.querySelectorAll('a[href^="#"]')) a.addEventListener('click', (e) => { const h = a.getAttribute('href'); if (places[h]) { e.preventDefault(); reach(h) } })
  // the keyboard brings the part it lands on
  document.addEventListener('focusin', (e) => {
    if (!e.target.matches(':focus-visible')) return
    const y = e.target.closest('.words, .nav') ? 0 : e.target.closest('.gauge') ? picture.spot(2) : e.target.closest('.film') ? picture.spot(7) : null
    if (y === null) { if (scrollY < picture.end() - 1 && e.target.closest('.install, .end')) { const box = e.target.closest('.end') ? limit() : picture.end(); jump(box) } } else if (Math.abs(scrollY - y) > innerHeight * .2) jump(y)
  })
  return { reach, jump, keep(f) { const t = picture.moment(scrollY), past = scrollY - picture.end(); stop(); f(); scrollTo({ top: past > 0 ? picture.end() + past : picture.spot(t), behavior: 'instant' }); at = goal = seen = scrollY; picture.settle() } }
}
