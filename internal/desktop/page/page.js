'use strict';
// The page draws what the program sends and sends back what a person does. It
// knows no numbers, no words and no files of its own.
const send = (action, more) => {
  const text = JSON.stringify({ do: action, ...more });
  if (window.webkit?.messageHandlers) webkit.messageHandlers.codexfold.postMessage(text);
  else window.chrome?.webview?.postMessage(text);
};
const root = document.documentElement;
const $ = id => document.getElementById(id);
const esc = text => String(text).replace(/[&<>"]/g, c => `&#${c.charCodeAt()};`);
const still = matchMedia('(prefers-reduced-motion: reduce)');
let view, past, page = 'overview', range = 'day', menu = false, parts = false, why = false, hover = -1, unfolded = 0;

const signs = {
  failed: '<svg class="sign failed" viewBox="0 0 17 17" aria-hidden="true"><path d="M8.5 2 15.6 14.5H1.4zM8.5 6.6v3.6M8.5 12.3v.1"/></svg>',
  recovering: '<svg class="sign recovering" viewBox="0 0 17 17" aria-hidden="true"><path d="M14.5 7A6.2 6.2 0 0 0 3 5.6M2.5 10A6.2 6.2 0 0 0 14 11.4M3 2.3v3.4h3.4M14 14.7v-3.4h-3.4"/></svg>',
};
const arrow = '<svg class="arrow" viewBox="0 0 14 14" aria-hidden="true"><path d="m5 3 4 4-4 4"/></svg>';

// patch makes `now` look like `next` and keeps every element that is already
// there, so focus, an open list and the pointer survive an update.
function patch(now, next) {
  for (const { name } of [...now.attributes]) if (!next.hasAttribute(name) && name !== 'open') now.removeAttribute(name);
  for (const { name, value } of next.attributes) if (now.getAttribute(name) !== value) now.setAttribute(name, value);
  if (now.dataset.own !== undefined) return;
  const old = [...now.childNodes], fresh = [...next.childNodes];
  fresh.forEach((node, i) => {
    const was = old[i];
    if (!was) now.append(node);
    else if (was.nodeName !== node.nodeName || was.id !== node.id) was.replaceWith(node);
    else if (node.nodeType === 3) { if (was.data !== node.data) was.data = node.data; }
    else patch(was, node);
  });
  old.slice(fresh.length).forEach(node => node.remove());
}
function show(id, html) {
  const next = $(id).cloneNode(false);
  next.innerHTML = html;
  patch($(id), next);
}

/* The folded strip, drawn to scale: the same shape as FoldStrip in the macOS App. */
function strip(width, height, share, open) {
  const lift = height > 40 ? 7 : 4, pleat = height > 40 ? 34 : 18, flat = width * share, saved = width - flat;
  const count = Math.max(1, Math.round(saved / pleat)), full = saved / count, shut = Math.min(saved, count * pleat / 4) / count;
  const angle = full > 0 ? Math.acos(Math.min(1, shut / full)) * (1 - open) : 0, half = full * Math.cos(angle) / 2, drop = lift * Math.sin(angle), end = flat + half * count * 2;
  let panels = '';
  if (saved > 0.5) for (let i = 0; i < count * 2; i++) {
    const x = flat + i * half, left = i % 2 ? drop : 0, right = i % 2 ? 0 : drop;
    const shape = `M${x} ${left}L${x + half + .4} ${right}V${right + height}L${x} ${left + height}Z`;
    panels += `<path d="${shape}" fill="var(--${i % 2 ? 'front' : 'back'})"/><path d="${shape}" fill="var(--original)" opacity="${open}"/>`;
  }
  const r = Math.min(height > 40 ? 8 : 4, flat), c = Math.max(0, Math.min(8, width - end - 1));
  return { flat, end, svg:
    `<path d="M${end} .5H${width - .5 - c}a${c} ${c} 0 0 1 ${c} ${c}V${height - .5 - c}a${c} ${c} 0 0 1 ${-c} ${c}H${end}" fill="none" stroke="var(--track)" stroke-dasharray="3 3" opacity="${1 - open}"/>${panels}` +
    `<path d="M${r} 0H${flat}V${height}H${r}A${r} ${r} 0 0 1 0 ${height - r}V${r}A${r} ${r} 0 0 1 ${r} 0Z" fill="var(--disk)"/>` };
}
function drawHero() {
  const hero = $('hero');
  if (!hero) return;
  const width = hero.clientWidth, shut = strip(width, 96, view.sizes.share, 0);
  const stacked = shut.flat < 116 || width - shut.end < 196;
  hero.classList.toggle('stacked', stacked);
  hero.querySelector('svg').innerHTML = strip(width, stacked ? 30 : 96, view.sizes.share, unfolded).svg;
  hero.querySelector('.saved').style.left = shut.end + 18 + 'px';
}
let moving;
function unfold(to) {
  cancelAnimationFrame(moving);
  if (still.matches) { unfolded = to; drawHero(); return; }
  const from = unfolded, began = performance.now();
  (function step(now) {
    const t = Math.min(1, (now - began) / 420);
    unfolded = from + (to - from) * (1 - (1 - t) ** 3);
    drawHero();
    if (t < 1) moving = requestAnimationFrame(step);
  })(began);
}

/* The strip of the first page: one sheet with creases, as SetupStrip in the
   macOS App. Every crease has a depth and hangs on its own spring, and what is
   printed on the sheet folds with it. */
const panels = 15, steep = .866, sheetHeight = 156, deepest = 20;
const flat = Array(panels + 1).fill(0), mark = [0, 0, 0, ...Array.from({ length: 13 }, (_, i) => [0, 1, 2, 1][i % 4] * steep)];
const sheet = { creases: mark.slice(), speed: flat.slice(), clock: 0, opening: true, waited: false, slow: false, pointer: null, last: 0 };
setTimeout(() => { sheet.slow = true; if (view?.setup) drawSheet(); }, 1500);
function stepSheet(dt) {
  sheet.clock += dt;
  for (let i = 0; i <= panels; i++) {
    let target = 0;
    // The mark is held long enough to be recognized, then opens from its loose end.
    if (sheet.opening) target = sheet.clock < .18 + (panels - i) * .018 ? mark[i] : 0;
    else if (sheet.pointer !== null && i % 2 && i < panels) target = .74 * Math.exp(-(((i - sheet.pointer * panels) / 2) ** 2));
    const stiffness = sheet.opening ? 62 : 480;
    sheet.speed[i] += ((target - sheet.creases[i]) * stiffness - sheet.speed[i] * 2 * Math.sqrt(stiffness)) * dt;
    sheet.creases[i] += sheet.speed[i] * dt;
  }
  if (sheet.opening && sheet.clock > .6 && sheet.creases.every(c => Math.abs(c) < .05)) sheet.opening = false;
}
function moveSheet() {
  if (sheet.last || !view.setup?.strip || still.matches) return;
  sheet.last = performance.now();
  requestAnimationFrame(function next(now) {
    if (!view.setup) { sheet.last = 0; return; }
    for (let left = Math.min(Math.max(now - sheet.last, 0) / 1000, .1); left > 0; left -= 1 / 240) stepSheet(Math.min(left, 1 / 240));
    const rests = !sheet.opening && sheet.pointer === null && sheet.creases.every((c, i) => Math.abs(c) < .001 && Math.abs(sheet.speed[i]) < .01);
    sheet.last = rests ? 0 : now;
    if (rests) sheet.creases = flat.slice();
    drawSheet();
    if (!rests) requestAnimationFrame(next);
  });
}
function drawSheet() {
  const box = $('sheet');
  if (!box) return;
  const { strip: text, seen } = view.setup, svg = box.firstElementChild, width = box.clientWidth, a = width / panels;
  if (!text) sheet.waited = true;
  if (seen && sheet.clock === 0) sheet.opening = false;
  if (text && (still.matches || !sheet.opening && sheet.clock === 0 && sheet.pointer === null)) sheet.creases = flat.slice();
  if (!svg.firstChild) svg.innerHTML = Array.from({ length: panels }, (_, i) =>
    `<g><clipPath id="panel${i}"><path/></clipPath><path/><g clip-path="url(#panel${i})" fill="#fff" class="print"><text x="22" y="33"/><text x="19" y="130"/><text y="130" text-anchor="end"/></g></g>`).join('');
  const creases = sheet.creases, widths = flat.slice(1).map((_, i) => Math.sqrt(Math.max(.02, 1 - (creases[i + 1] - creases[i]) ** 2)));
  // Counting is usually over before anyone notices. Only a long wait is put into words.
  const words = text ? [text.label, text.amount, text.count] : [sheet.slow ? view.words.setupCounting : '', '', ''];
  const ink = !text || still.matches || !sheet.waited ? 1 : Math.min(1, sheet.clock / .18), lift = deepest / (2 * steep);
  const whole = creases.every(c => c === 0); // then one panel is all of it, without a seam
  let x = (width - widths.reduce((sum, w) => sum + w) * a) / 2;
  [...svg.children].forEach((panel, i) => {
    const fall = creases[i + 1] - creases[i], from = i * a, end = whole || i === panels - 1, to = whole ? width : from + a + (end ? 0 : 1.2);
    panel.style.display = whole && i ? 'none' : '';
    const left = i ? 0 : 14, right = end ? 14 * Math.max(0, 1 - Math.abs(fall) * 2) : 0, h = sheetHeight;
    const shape = `M${from + left} 0H${to - right}A${right} ${right} 0 0 1 ${to} ${right}V${h - right}A${right} ${right} 0 0 1 ${to - right} ${h}H${from + left}A${left} ${left} 0 0 1 ${from} ${h - left}V${left}A${left} ${left} 0 0 1 ${from + left} 0Z`;
    const [clip, face, print] = panel.children;
    panel.setAttribute('transform', `matrix(${widths[i]} ${fall * lift / a} 0 1 ${x} ${creases[i] * lift}) translate(${-from} 0)`);
    for (const path of [clip.firstChild, face]) path.setAttribute('d', shape);
    face.style.fill = `color-mix(in srgb, var(--${fall > 0 ? 'back' : 'front'}) ${Math.min(100, Math.abs(fall) / steep * 100)}%, var(--disk))`;
    print.setAttribute('opacity', ink);
    print.lastChild.setAttribute('x', width - 22);
    words.forEach((word, k) => { if (print.children[k].textContent !== word) print.children[k].textContent = word; });
    x += a * widths[i];
  });
  if (text && (sheet.opening || sheet.pointer !== null)) moveSheet();
}

/* The first page: a person's own sessions on the strip, what is still missing,
   two choices, one button. It ends in the same place, with the way back to work. */
const tick = '<svg class="arrow" viewBox="0 0 14 14" aria-hidden="true"><path d="m2.5 7.5 3 3 6-7"/></svg>';
const small = `<svg class="logo" viewBox="0 0 18 11" role="img" aria-label="CodexFold"><path d="M6 0V9H1.6A1.6 1.6 0 0 1 0 7.4V1.6A1.6 1.6 0 0 1 1.6 0Z"/>${
  Array.from({ length: 6 }, (_, i) => `<path d="M${6 + 2 * i} ${i % 2 ? 2 : 0}l2 ${i % 2 ? -2 : 2}v9l-2 ${i % 2 ? 2 : -2}z"${i % 2 ? '' : ' opacity=".5"'}/>`).join('')}</svg>`;
function setup() {
  const { words: w, setup: s } = view, text = s.strip, busy = s.phase === 'working', failed = s.phase === 'failed';
  let html = `<div id="setup"><div class="sheet num" id="sheet" role="img" aria-label="${esc(text ? [text.label, text.amount, text.count].filter(Boolean).join(', ') : w.setupCounting)}"><svg data-own aria-hidden="true"></svg></div>`;
  if (s.phase === 'done') return html + `<div class="finish" id="finished"><div id="news"><h1>${esc(w.setupDoneTitle)}</h1><p>${esc(s.hint).replace('%s', small)}</p></div>
    <button class="primary" id="finish" data-do="close" aria-describedby="news">${esc(w.setupClose)}</button></div></div>`;
  html += `<h1>${esc(w.setupTitle)}</h1><p>${esc(w.setupDetail)}</p><div class="card" id="steps">${s.steps.map(step => `<div class="row step" id="step-${step.id}"><span>${esc(step.label)}</span><span class="value" aria-live="polite">${
    step.done ? tick + esc(step.text) : step.command ? `<code>${esc(step.command)}</code>` : step.text ? esc(step.text) : '<i class="busy"></i>'}</span></div>`).join('')}</div>`;
  html += `<div class="card" id="choices"><div class="row tall"><span id="autolabel">${esc(w.autoFold)}<small id="autodetail">${esc(w.setupAutoFoldDetail)}</small></span>
    <button class="switch" role="switch" id="auto" data-choose="fold" aria-checked="${s.fold}" aria-labelledby="autolabel"${busy ? ' disabled' : ''}></button></div>`;
  if (s.compression !== undefined) html += `<label class="row tall" id="compress"><input type="checkbox" data-choose="compression" data-on="${s.compression}"${busy ? ' disabled' : ''}><span>${esc(w.codexCompressionOff)}<small>${esc(w.codexCompressionOffDetail)}</small></span></label>`;
  return html + `</div><div class="foot"><div id="${failed ? 'failure' : 'backup'}"${failed ? ` class="fail" role="alert" title="${esc(s.detail ?? '')}"` : ''}>${failed ? signs.failed : ''}<span>${esc(failed ? s.problem : w.setupBackup)}</span></div>${busy ? '<i class="busy"></i>' : ''}
    <button class="primary" id="go" data-do="start" aria-disabled="${!s.canStart}">${esc(busy ? w.setupWorking : w.setupStart)}</button></div></div>`;
}
// The window is as high as the page, and only grows until the last page, so
// nothing moves away from under the pointer.
let shownPhase, asked = 0;
function afterSetup() {
  const { phase } = view.setup, ended = phase === 'done', main = $('body'), space = getComputedStyle(main);
  for (const box of document.querySelectorAll('input[data-choose]')) box.checked = box.dataset.on === 'true';
  drawSheet();
  const wanted = Math.ceil($('setup').offsetHeight + parseFloat(space.paddingTop) + parseFloat(space.paddingBottom));
  if (wanted > asked || ended && shownPhase !== 'done') send('height', { value: String(asked = wanted) });
  if (ended && shownPhase && shownPhase !== 'done') $('finish').focus();
  shownPhase = phase;
}

function overview() {
  const { words: w, sizes, trouble, empty, fold, status } = view;
  let html = '';
  if (empty) html += `<div class="card empty" id="empty"><b>${esc(empty.title)}</b>${empty.detail ? `<p>${esc(empty.detail)}</p>` : ''}</div>`;
  if (sizes) html += `<div class="hero num" id="hero" role="img" aria-label="${esc(`${w.spaceSaved} ${sizes.saved}. ${sizes.usage}`)}">
    <div class="saved"><small>${esc(w.spaceSaved)}</small><b>${esc(sizes.saved)}</b></div><svg data-own aria-hidden="true"></svg>
    <div class="on"><small>${esc(w.onDiskNow)}</small><b>${esc(sizes.onDisk)}</b></div><div class="ruler"><i></i>${esc(w.originalNow)} ${esc(sizes.original)}<i></i></div></div>`;
  if (trouble) html += `<div class="card trouble" id="trouble" role="alert"><div class="line">${signs[trouble.health]}<span>${esc(trouble.line)}</span>${trouble.export ? `<button class="action" data-do="export">${esc(w.exportDiagnostics)}</button>` : ''}</div><p>${esc(trouble.advice)}</p>${trouble.more ? `<p>${esc(trouble.more)}</p>` : ''}${
    trouble.details ? `<details id="why"${why ? ' open' : ''}><summary>${esc(w.technicalDetails)}</summary><p>${esc(trouble.details)}</p></details>` : ''}</div>`;
  if (!status) return html;
  html += `<div class="card" id="fold"><div class="row" title="${esc(w.autoFoldDetail)}"><span id="foldlabel">${esc(w.autoFold)}</span><span class="value num" id="foldstate">${esc(fold.state)}</span>
    <button class="switch" role="switch" id="switch" aria-checked="${fold.on}" aria-labelledby="foldlabel" aria-describedby="foldstate"></button></div>`;
  if (fold.folded) html += `<div class="row" id="folded"><span>${esc(w.foldedSessions)}</span><span class="value num">${esc(fold.folded)}</span></div>`;
  for (const choice of fold.choices) html += `<label class="row" id="row-${choice.id}"><span>${esc(choice.label)}</span><select data-choice="${choice.id}" data-value="${choice.value}">${
    choice.options.map(o => `<option value="${o.value}">${esc(o.label)}</option>`).join('')}</select></label>`;
  if (fold.compression) html += `<div class="row" id="compression" title="${esc(w.codexCompressionOffDetail)}"><span id="compressionlabel">${esc(w.codexCompressionOff)}${fold.compression.note ? `<small role="status">${esc(fold.compression.note)}</small>` : ''}</span>
    <button class="switch" role="switch" id="compressionswitch" aria-checked="${fold.compression.off}" aria-labelledby="compressionlabel"></button></div>`;
  if (fold.problem) html += `<div class="note" id="problem">${esc(fold.problem)}</div>`;
  html += '</div>';
  const well = status.health === 'healthy', open = parts || !well;
  html += `<div class="card" id="status"><button class="row" id="parts" aria-expanded="${open}"${well ? '' : ' aria-disabled="true"'}><span>${esc(w.components)}</span><span class="value">${esc(status.text)}${well ? arrow : ''}</span></button>`;
  if (open) html += status.parts.map(p => `<div class="row part" title="${esc(p.detail)}"><span>${esc(p.name)}</span><span class="value${p.health === 'healthy' ? '' : ' bad'}">${esc(p.text)}</span></div>`).join('');
  return html + '</div>';
}

/* Times are the only thing the page writes itself: it knows the person's clock. */
const time = (at, options) => new Intl.DateTimeFormat(view.locale, options).format(at);
const clock = { hour: 'numeric', minute: '2-digit' }, day = { month: 'short', day: 'numeric' };
const near = () => range === 'hour' || range === 'day';
function ticks(from, to) {
  const minute = 6e4, hour = 36e5, steps = [1, 2, 5, 10, 15, 30].map(n => n * minute).concat([1, 2, 3, 6, 12, 24, 48, 120, 168].map(n => n * hour));
  const step = steps.find(s => (to - from) / s <= 5) ?? 240 * hour, first = new Date(from), list = [];
  first.setHours(0, 0, 0, 0);
  for (let at = first.getTime(); at <= to; at += step) if (at >= from) list.push(at);
  return list;
}
function chart(points, marks, height, name, draw) {
  const from = points[0].at, span = Math.max(1, points.at(-1).at - from), x = p => ((p.at - from) / span * 1000).toFixed(1), y = v => ((1 - v) * height).toFixed(1);
  const line = key => points.map((p, i) => `${i ? 'L' : 'M'}${x(p)} ${y(p[key])}`).join('');
  const shown = points[hover];
  return `<div class="plot" data-plot><svg viewBox="0 0 1000 ${height}" height="${height}" preserveAspectRatio="none" role="img" aria-label="${esc(name)}">${
    marks.map(m => `<path d="M0 ${y(m.height)}H1000" stroke="var(--hair)" vector-effect="non-scaling-stroke"/>`).join('')}${draw(line, x)}${
    shown ? `<path d="M${x(shown)} 0V${height}" stroke="var(--soft)" vector-effect="non-scaling-stroke"/>` : ''}</svg>${
    marks.map(m => `<span class="mark num" style="top:${y(m.height)}px">${esc(m.label)}</span>`).join('')}${
    ticks(from, from + span).filter(at => (at - from) / span > .02 && (at - from) / span < .98).map(at => `<span class="when num" style="left:calc((100% - 62px) * ${((at - from) / span).toFixed(4)})">${esc(time(at, near() ? clock : day))}</span>`).join('')}</div>`;
}
const key = (color, word, value) => `<div class="num"><i style="background:var(--${color})"></i><span>${esc(word)}</span>${esc(value)}</div>`;
function history() {
  const w = view.words;
  let html = `<div class="tabs ranges" role="tablist">${[['hour', w.rangeOneHour], ['day', w.rangeOneDay], ['week', w.rangeSevenDays], ['month', w.rangeThirtyDays]]
    .map(([id, word]) => `<button role="tab" data-range="${id}" aria-selected="${range === id}">${esc(word)}</button>`).join('')}</div>`;
  if (!past || past.range !== range) return html;
  const points = past.points, last = points[hover] ?? points.at(-1), when = last ? `<div class="soft num"${points[hover] ? '' : ' style="visibility:hidden"'}>${esc(time(last.at, near() ? clock : { ...day, ...clock }))}</div>` : '';
  html += `<h2>${esc(w.storageHistory)}</h2><div class="card">`;
  html += last ? `<div class="keys">${key('original', w.originalNow, last.original)}${key('disk', w.onDiskNow, last.onDisk)}${when}</div>` +
    chart(points, past.sizeMarks, 112, w.storageHistory, line => ['o', 'd'].map(k => `<path d="${line(k)}L1000 112L0 112Z" fill="var(--${k === 'o' ? 'original' : 'disk'})"/>`).join('')) :
    `<div class="note">${esc(w.noStorageHistory)}</div>`;
  const rates = points.filter(p => p.r !== undefined), rate = points[hover] ?? rates.at(-1);
  html += `</div><h2>${esc(w.ioActivity)}</h2><div class="card">`;
  html += rates.length ? `<div class="keys">${key('read', w.readRate, points[hover] ? rate.read : view.read || rate.read)}${key('write', w.writeRate, points[hover] ? rate.written : view.written || rate.written)}${when}</div>` +
    chart(points, past.rateMarks, 84, w.ioActivity, (_, x) => ['r', 'w'].map(k => {
      let path = '', pen = false;
      for (const p of points) { if (p[k] === undefined) { pen = false; continue; } path += `${pen ? 'L' : 'M'}${x(p)} ${((1 - p[k]) * 84).toFixed(1)}`; pen = true; }
      return `<path d="${path}" fill="none" stroke="var(--${k === 'r' ? 'read' : 'write'})" stroke-width="1.6" stroke-linejoin="round" vector-effect="non-scaling-stroke"/>`;
    }).join('')) : `<div class="note">${esc(w.noActivityHistory)}</div>`;
  html += `</div><div class="card"><div class="row"><span>${esc(w.recentIncidents)}</span><span class="value">${past.incidents.length ? '' : esc(w.none)}</span></div>${
    past.incidents.map(i => `<div class="row part"><span class="num">${esc(time(i.since, { dateStyle: 'medium', timeStyle: 'short' }))}</span><span class="value num">${i.lasts ? esc(i.lasts) : signs.failed + esc(w.incidentOngoing)}</span></div>`).join('')}</div>`;
  return html;
}

function render() {
  if (!view) return;
  const w = view.words;
  root.lang = view.lang;
  root.toggleAttribute('data-setup', !!view.setup);
  if (view.setup) {
    show('head', '');
    show('body', setup());
    afterSetup();
    return;
  }
  show('head', `<div class="tabs" role="tablist">${[['overview', w.pageOverview], ['history', w.pageRecords]].map(([id, word]) => `<button role="tab" data-page="${id}" aria-selected="${page === id}">${esc(word)}</button>`).join('')}</div>
    <div class="more"><button class="icon" id="more" aria-haspopup="menu" aria-expanded="${menu}" aria-label="${esc(w.more)}"><svg class="arrow" viewBox="0 0 16 16" style="width:16px;height:16px;transform:none" aria-hidden="true"><path d="M3 4.5h10M3 8h10M3 11.5h10"/></svg></button>${
    menu ? `<div class="menu" role="menu">${[['check', w.checkStatus], null, ['export', w.exportDiagnostics], ['copy', w.copyDiagnostics], ['reveal', w.revealStatusFiles]].map(item => item ? `<button role="menuitem" data-do="${item[0]}">${esc(item[1])}</button>` : '<hr>').join('')}</div>` : ''}</div>`);
  show('body', page === 'overview' ? overview() : history());
  for (const choice of document.querySelectorAll('select')) if (document.activeElement !== choice || choice.dataset.shown !== choice.dataset.value) choice.value = choice.dataset.shown = choice.dataset.value;
  drawHero();
}
function toggleMenu(open, back) {
  menu = open;
  render();
  if (open) document.querySelector('.menu button').focus(); else if (back) $('more').focus();
}

let gone;
window.receive = message => {
  if (message.theme) {
    root.toggleAttribute('data-dark', message.theme.dark);
    root.dataset.system = message.theme.system;
    for (const [name, value] of Object.entries(message.theme.colors)) root.style.setProperty(`--${name}`, value);
  }
  if (message.view) view = message.view;
  if (message.history) past = message.history;
  if (message.notice) {
    $('notice').textContent = message.notice;
    clearTimeout(gone);
    gone = setTimeout(() => $('notice').textContent = '', 5000);
  }
  render();
};

document.addEventListener('click', event => {
  const button = event.target.closest('button');
  if (button?.id === 'more') return toggleMenu(!menu);
  if (menu) toggleMenu(false);
  if (!button) return;
  const { page: to, range: span, do: action, choose } = button.dataset;
  if (button.ariaDisabled === 'true') return;
  if (to) { page = to; hover = -1; if (to === 'history') send('history', { range }); render(); }
  else if (span) { range = span; hover = -1; send('history', { range }); render(); }
  else if (action) send(action);
  else if (choose) send('choose', { name: choose, value: String(button.ariaChecked !== 'true') });
  else if (button.id === 'compressionswitch') send('compression', { value: String(!view.fold.compression.off) });
  else if (button.id === 'switch') send('set', { name: 'enabled', value: String(!view.fold.on) });
  else if (button.id === 'parts' && view.status.health === 'healthy') { parts = !parts; render(); }
});
document.addEventListener('change', event => {
  const { choice, choose } = event.target.dataset;
  if (choice) send('set', { name: choice, value: event.target.value });
  else if (choose) send('choose', { name: choose, value: String(event.target.checked) });
});
document.addEventListener('toggle', event => { if (event.target.id === 'why') why = event.target.open; }, true);
document.addEventListener('keydown', event => {
  if (event.key === 'Escape' && menu) toggleMenu(false, true);
  else if ((event.ctrlKey || event.metaKey) && 'wq'.includes(event.key.toLowerCase()) && event.key.length === 1) send('close');
  if (event.key === 'Enter' && view?.setup && !event.target.closest('button')) document.querySelector('.primary').click();
  const list = event.target.closest('[role=menu], [role=tablist]'), step = { ArrowDown: 1, ArrowRight: 1, ArrowUp: -1, ArrowLeft: -1 }[event.key];
  if (list && step) {
    const all = [...list.querySelectorAll('button')];
    const next = all[(all.indexOf(event.target) + step + all.length) % all.length];
    next.focus();
    if (list.getAttribute('role') === 'tablist') next.click();
    event.preventDefault();
  }
});
document.addEventListener('pointermove', event => {
  if (view?.setup) {
    // A pointer that happens to rest here must not spoil the opening.
    const over = event.target.closest('#sheet')?.getBoundingClientRect(), before = sheet.pointer;
    sheet.pointer = over && view.setup.strip && !sheet.opening && !still.matches ? (event.clientX - over.left) / over.width : null;
    if (sheet.pointer !== null || before !== null) moveSheet();
    return;
  }
  const hero = !!event.target.closest('#hero');
  if (hero !== (unfold.over ?? false)) unfold(+(unfold.over = hero));
  const plot = event.target.closest('[data-plot]')?.querySelector('svg').getBoundingClientRect();
  let next = -1;
  if (plot && past?.points.length > 1) {
    const from = past.points[0].at, at = from + (event.clientX - plot.left) / plot.width * (past.points.at(-1).at - from);
    past.points.forEach((p, i) => { if (next < 0 || Math.abs(p.at - at) < Math.abs(past.points[next].at - at)) next = i; });
  }
  if (next !== hover) { hover = next; if (page === 'history') render(); }
});
document.addEventListener('pointerleave', () => { sheet.pointer = null; if (unfold.over) unfold(+(unfold.over = false)); hover = -1; if (page === 'history') render(); });
for (const name of ['contextmenu', 'dragover', 'drop']) document.addEventListener(name, event => event.preventDefault());
addEventListener('resize', () => view?.setup ? drawSheet() : drawHero());
// Codex or the person may have changed its setting in the meantime.
addEventListener('focus', () => send('look'));
send('ready');
