# Design

These rules hold for every CodexFold interface on any system: panel, tray, window or installer. They set what a person sees and reads. The toolkit, layout, navigation and motion belong to whoever builds it.

## What it is for

Most people open it for a second to learn two things: how much space was saved, and whether anything needs them. Everything else waits until they ask.

The macOS panel shows how little that takes:

```text
Space saved
46.26 GB
[■■■■■■■■■■■////- - - - - - - - -]
Was 76.36 GB, now 30.1 GB on disk
----------------------------------
Auto fold                     ( o)
Open CodexFold                 ...
```

## What to show

- The space saved comes first and is the largest thing there. The original size and the size on disk explain it.
- When all is well, say nothing about it: no green light, no "protected", no cheerful message.
- When something is wrong, one line says what. If the person can fix it, the button is on that line. If they cannot, do not ask them to do anything.
- A quick look, such as a tray panel, holds the space saved, the auto-fold switch, whatever needs attention, and a way to the rest. Settings, history and details go in the window.
- Offer the same settings as the macOS App. Leave out what your platform cannot do instead of showing it greyed out.
- Show what is true now. A switch that was not saved goes back and says so. Folding takes time, so never show it as instant or as finished early.
- Numbers come from the service. An interface never works out its own, and shows none when the service gives none.
- Before anything is folded, say when folding begins instead of showing zeros.
- The first window sets everything up. It shows how much space the person's sessions take, what is still missing, and one button. It promises no saving, and says what it changes in Codex's settings before it does.
- Send a notification only for a failure that lasts, and only once. Folding, finishing and recovering need none.

## Words

- One short line for each state. The longer explanation goes in the tooltip or the window.
  - Before: "Not enough free space. Originals are kept; folding will resume when space is available."
  - After: "Waiting for space"
- Use the macOS App's words for the same thing. They are in [Localization.swift](platform/darwin/fskit/Host/Localization.swift) in English, Simplified Chinese and Traditional Chinese; an interface has all three.
- Say what it means for the person. Packs, manifests, daemons and error codes belong in the exported diagnostics.
- Before anything that cannot be undone, say what will happen and name the button after it: "Remove", not "OK".
- 1 GB is 1,000 MB in every interface, also on Windows, so the same store shows the same number everywhere.

## Look

- It looks like it belongs to the system: its controls, its fonts, its light and dark mode.
- One element is ours, the folded strip. It is a chart drawn to scale: the flat part is what is on disk, the pleats are what was folded away, and the empty outline is the space saved. Its blue is `#2B48DC` on light and `#4A66F5` on dark. The icon is the same strip. In the first window, before there is anything to draw, the icon opens into one flat strip with the size of the person's sessions on it.
- Nothing else is decorated: no paper textures, 3D objects, gradients or illustrations.
- Any other color means something: orange for recovering, red for needs attention. An icon and a word always say it too.
- Everything works with the keyboard, a screen reader, large text and motion turned off.

## Before merging

Put screenshots in the pull request: the first window, all is well, folding, needs attention, and service not running, in light and dark, in English and Chinese. Use made-up data.
