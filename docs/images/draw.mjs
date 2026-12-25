// Draws every picture in the README and the documents: node docs/images/draw.mjs
// Lengths are to scale. A color stands for the same content wherever it appears,
// grey for content only one session has, and blue for what CodexFold keeps on
// disk. The pictures hold numbers but no words, so every language shares them.
import {writeFileSync} from 'node:fs';

// 3,111 folded sessions on December 23, 2026.
const was = 53.5, now = 15.3;
// The same 3,280 sessions on November 2, 2026: original, Codex's own
// compression, CodexFold.
const original = 52.1, codex = 18.2, folded = 12.5;

const palettes = {
  light: {ink: '#0a1140', soft: '#59636e', disk: '#2b48dc', front: '#8fa2f6', back: '#5f78ec', room: '#b9c2de', packed: '#aab3cf', own: '#cdd2e3', same: ['#f3c01c', '#4aa3f3', '#57c890']},
  dark: {ink: '#eceefa', soft: '#9198a1', disk: '#4a66f5', front: '#3a4db4', back: '#2c3b8c', room: '#3b456f', packed: '#59639a', own: '#343c66', same: ['#e3b32a', '#4496e2', '#48b480']},
};
const n = v => +v.toFixed(2);
const text = (x, y, size, fill, words, more = '') => `<text x="${x}" y="${y}" font-family="-apple-system,BlinkMacSystemFont,Segoe UI,Helvetica,Arial,sans-serif" font-size="${size}" font-weight="600" fill="${fill}"${more}>${words}</text>`;
const rect = (x, y, w, h, fill, more = '') => `<rect x="${n(x)}" y="${n(y)}" width="${n(w)}" height="${h}" fill="${fill}"${more}/>`;

for (const [theme, c] of Object.entries(palettes)) {
  const color = kind => kind ? c.same[kind - 1] : c.own;
  const save = (name, w, h, body) => writeFileSync(new URL(`${name}-${theme}.svg`, import.meta.url), `<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}">${body}</svg>\n`);
  // A file as a row of pieces: [kind, length].
  const row = (x, y, h, pieces, width, more = () => '') => {
    const sum = pieces.reduce((s, p) => s + p[1], 0);
    let at = x;
    return pieces.map(([kind, length], i) => {
      const w = length / sum * width, r = rect(at, y, w + .3, h, color(kind), more(i));
      at += w;
      return r;
    }).join('');
  };
  // The folded strip: flat is on disk, pleats are folded away.
  const flat = (x, y, w, h, r) => `<path fill="${c.disk}" d="M${n(x + w + .3)} ${y}H${x + r}a${r} ${r} 0 0 0-${r} ${r}v${h - 2 * r}a${r} ${r} 0 0 0 ${r} ${r}H${n(x + w + .3)}Z"/>`;
  const pleats = (x, y, width, h, depth, count) => {
    const w = width / count / 2;
    return Array.from({length: count * 2}, (_, i) => {
      const a = x + i * w, up = i % 2 === 0, l = up ? 0 : depth, r = depth - l;
      return `<path fill="${up ? c.front : c.back}" d="M${n(a)} ${n(y + l)}L${n(a + w + .3)} ${n(y + r)}v${h}L${n(a)} ${n(y + l + h)}Z"/>`;
    }).join('');
  };
  const caret = (x, y, h) => rect(x, y, 2.5, h, c.ink, ' rx="1"');
  const number = (x, i) => text(x, 14, 15, c.soft, i);

  save('mark', 72, 44, `<g transform="scale(4)"><path fill="${c.disk}" d="M6.02 0H1.6A1.6 1.6 0 0 0 0 1.6v5.8A1.6 1.6 0 0 0 1.6 9h4.42Z"/>${[0, 1, 2, 3, 4, 5].map(i => `<path fill="${i % 2 ? c.back : c.front}" d="M${6 + i * 2} ${i % 2 * 2}l2.03 ${i % 2 ? -2 : 2}v9l-2.03 ${i % 2 ? 2 : -2}Z"/>`).join('')}</g>`);

  // Before and now, on one scale.
  const W = 880, disk = W * now / was, fold = (W - disk) * .24, top = 66, tall = 124;
  const sessions = [[0, 168], [1, 74], [0, 40], [2, 96], [0, 58], [3, 62], [0, 34], [1, 74], [0, 72], [2, 96], [0, 30], [3, 62], [0, 14]];
  save('saved', W, 204,
    `<defs><clipPath id="round"><rect width="${W}" height="42" rx="7"/></clipPath></defs><g clip-path="url(#round)">${row(0, 0, 42, sessions, W)}</g>`
    + text(18, 28, 19, c.ink, `${was} GB`)
    + `<path d="M${n(disk + fold)} ${top}H${W - 8}a7 7 0 0 1 7 7v${tall - 14}a7 7 0 0 1-7 7H${n(disk + fold)}" fill="none" stroke="${c.room}" stroke-width="1.5" stroke-dasharray="5 5"/>`
    + flat(0, top, disk, tall, 9) + pleats(disk, top, fold, tall, 9, 9)
    + text(18, top + tall - 22, 38, '#fff', `${now} GB`, ' letter-spacing="-.6"')
    + text(W - 22, top + tall - 22, 64, c.ink, `−${Math.round((1 - now / was) * 100)}%`, ' text-anchor="end" letter-spacing="-1.5"'));

  // Left alone, then continued: Codex's archive and a folded session.
  const full = 300, kept = full * folded / original;
  const strip = flat(0, 5, kept, 28, 4) + pleats(kept, 5, 28, 28, 3, 4);
  save('idle-codex', 312, 38, rect(0, 5, full * codex / original, 28, c.packed, ' rx="4"'));
  save('idle-codexfold', 312, 38, strip);
  save('continued-codex', 312, 38, rect(0, 5, full, 28, c.own, ' rx="4"') + caret(full + 5, 1, 36));
  save('continued-codexfold', 312, 38, strip + caret(kept + 33, 1, 36));

  // 1 the same pieces in every session, 2 each piece once, 3 a whole file again
  // with a new turn behind it.
  const one = [[0, 30], [1, 56], [2, 70], [0, 40], [3, 50]], two = [[1, 56], [0, 26], [3, 50], [2, 70], [0, 22]], three = [[0, 18], [2, 70], [1, 56], [0, 34], [3, 50]];
  const y = [30, 70, 110], H = 28;
  save('how', W, 140, number(0, 1) + number(322, 2) + number(612, 3)
    + [one, two, three].map((s, i) => row(0, y[i], H, s, 246)).join('')
    + [56, 70, 50].map((w, i) => rect(322, y[i], w, H, c.same[i])).join('')
    + [[30, 40], [26, 22], [18, 34]].map(([a, b], i) => rect(408, y[i], a, H, c.own) + rect(413 + a, y[i], b, H, c.own)).join('')
    + row(612, 70, H, one, 214) + rect(830, 70, 38, H, c.disk) + caret(875, 66, 36));

  // Reading unpacks only the pieces that are asked for.
  const asked = 3, before = sessions.slice(0, asked).reduce((s, p) => s + p[1], 0), all = sessions.reduce((s, p) => s + p[1], 0);
  const from = before / all * W, to = from + sessions[asked][1] / all * W;
  save('read', W, 52, row(0, 12, 28, sessions, W, i => i === asked ? '' : ' opacity=".3"') + caret(from - 1.25, 4, 44) + caret(to - 1.25, 4, 44));

  // The old copy goes last: 1 the original, 2 the stored pieces and a file
  // rebuilt from them, 3 the pieces alone.
  const small = flat(0, 0, 60, H, 4) + pleats(60, 0, 28, H, 3, 4), at = (x, y, body) => `<g transform="translate(${x} ${y})">${body}</g>`;
  save('safe', W, 140, number(0, 1) + number(322, 2) + number(684, 3)
    + row(0, y[0], H, one, 246)
    + row(322, y[0], H, one, 246) + text(436, 92, 26, c.ink, '=') + row(322, y[2], H, one, 246) + at(590, y[2], small)
    + at(684, y[0], small));
}
