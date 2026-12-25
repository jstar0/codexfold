# codexfold.jstar0.com

Static page in English, Simplified Chinese and Traditional Chinese. The root page sends visitors to the language they chose last, or to their browser's. Old `/fr/` links go to English.

```bash
node website/build.mjs        # writes website/dist
wrangler pages deploy website/dist --project-name codexfold --branch <name>
```

- `src/locales/*.json` holds the words, written separately for each language. Every locale defines every key in `en.json`, and names things as the App does.
- From the first line to the film the page is one shot in a window that stays where it is (`src/deck.js`): the scroll says which moment it is, from 0 to 8, and the picture follows. `src/glide.js` gives the wheel and the keys some weight and finishes a move that was left half-way; touch, the scroll bar and links use the browser's own scroll. `src/field.js` draws the lines and the first fold with WebGL, `src/strip.js` every strip after that, `src/folds.js` the end of the page. `src/app.js` is the rest: film, App window, install tabs.
- `src/sizes.js` is the size of each of the 3,111 sessions measured on December 23, 2026, shuffled, with nothing else about them. The colors are illustrative; the footer says so and where the 71% comes from.
- `src/media/` has, per language, the film, its first picture and its captions, the App's own window in light and dark with a recording of the strip opening, and the picture shown when the page is shared. The strip follows `FoldGauge.swift`; the look follows [DESIGN.md](../DESIGN.md).
