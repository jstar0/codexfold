# Working on CodexFold

CodexFold stores people's original session files. A wrong byte is worse than a missing feature.

If you take on a platform, these rules set the result, the limits and the proof. The rest is yours: how to mount, how to organize the code, what to do first, whether there is an interface and what it looks like, and how to test.

## The result

- Codex works as before, and every file reads back byte for byte.
- CodexFold can be installed, and removed again completely. Removing it leaves ordinary folders.
- A crash or a restart loses nothing.

## The limits

- Folding, file formats, default settings and the way numbers are calculated are the same on every system.
- An interface may look different, but it never gives a different number or a different explanation for the same thing.
- A file is only bytes. Never decide from its name, format or contents, or from Codex's database.
- To change code that other systems use, open an issue first and send it as its own pull request.

## The proof

- Before merging, install, fold, write, crash and restore on a real machine, and put the results in the pull request.
- Say what you did not test. [Platform status](docs/platform-status.md) and the release notes say it too.

Commands for building and testing are in [CONTRIBUTING.md](CONTRIBUTING.md).
