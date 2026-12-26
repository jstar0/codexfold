# Working on CodexFold

CodexFold stores people's original session files. A wrong byte is worse than a missing feature.

If you take on a platform, these rules set the result, the limits and the proof. The rest is yours: how to mount, how to organize the code, what to do first, whether there is an interface and how to build it, and how to test. Doing less is fine, as long as what is there works. [platform/README.md](platform/README.md) shows what is already there to build on; use it or replace it.

## The result

- Codex works as before, and every file reads back byte for byte. Opening a folded session does not feel slower.
- People do not notice CodexFold running. Folding gives way to their work, stops before the disk fills up, and can be switched off at any time.
- A crash, a restart, a full disk or a failed update loses nothing. When something is unclear, stop, keep the original and say so. Never guess.
- Installing says what it adds to the system and why it needs administrator rights, if it does. An update keeps every folded file readable.
- Removing CodexFold takes away everything it added and leaves ordinary folders with every file in them.

## The limits

- Folding, file formats, default settings and the way numbers are calculated are the same on every system.
- Every interface follows [DESIGN.md](DESIGN.md).
- A file is only bytes. Never decide from its name, format or contents, or from Codex's database.
- Leave Codex alone: never quit, restart or patch it. The only setting of Codex that CodexFold may change is Codex's own compression, only when the person says so, and turning CodexFold off puts it back.
- Everything stays on the person's computer. CodexFold makes no network calls and sends no usage data.

## The proof

- Before merging, install, fold, write, crash, restart, fill the disk, update and remove on a real machine, and put the results in the pull request.
- Say what you did not test. [Platform status](docs/platform-status.md) and the release notes say it too, and the platform stays a preview until the gaps are closed.
- Test with made-up sessions. Nothing from a real one belongs in the repository, an issue, a screenshot or a log.

## Pull requests

- One change each, small enough to read in one sitting. A new platform arrives in several.
- You can explain every line, including what an agent wrote for you.
- The README and platform status change together with what they describe.

## Who decides

- You decide everything inside your platform, and you look after it: its issues, and a run on a real machine before each release. If you have to stop, say so, so that nobody relies on it by mistake.
- The maintainer decides code that other systems use, file formats, default settings, [DESIGN.md](DESIGN.md) and releases. To change one of these, open an issue first and send it as its own pull request.
- Ask before adding a setting or feature the other systems do not have, a new dependency, or anything people must install themselves. Its license must fit Apache-2.0.

Commands for building and testing are in [CONTRIBUTING.md](CONTRIBUTING.md).
