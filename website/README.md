# codexfold.jstar0.com

Static landing page in four locales (`en`, `zh-cn`, `zh-tw`, `fr`). The root page sends visitors to their stored or browser language.

```bash
node website/build.mjs        # writes website/dist
wrangler pages deploy website/dist --project-name codexfold --branch <name>
```

Strings live in `src/locales/*.json`; every locale must define every key in `en.json`. The terminal block in `src/terminal.txt` is a real run on a synthetic sample corpus, with the home directory shortened to `~`.
