# Command line

[简体中文](command-line.zh-CN.md) · [All documentation](README.md)

These commands analyze, fold and restore ordinary files on Linux, macOS and Windows, without the filesystem service.

Folding this way keeps the original, so it saves no space by itself. Removing the original does, but then Codex cannot open the session until you restore it. To keep folded sessions usable in Codex, [install the service](install.md) on Linux or macOS.

A command that changes files only shows what it would do until you add `--apply`.

Download it from [Releases](https://github.com/jstar0/codexfold/releases), or install it with Go:

```bash
go install github.com/jstar0/codexfold/cmd/codexfold@main
```

## See how much repeats

```bash
codexfold scan --all
codexfold scan --all --limit 20      # only the 20 largest
```

This changes nothing and takes several minutes with many sessions. With `--index ~/codexfold-scan.sqlite --incremental`, the next run only looks at files that have changed.

## Fold and restore one session

```bash
codexfold fold <session-id>             # show what it would save
codexfold fold <session-id> --apply     # store it in ~/.codex/fold-store
codexfold unfold <session-id> --to restored.jsonl
```

Folding leaves the original alone. To delete the original as well, add `--remove-source`, and `--allow-active` for a session that is not archived. The whole file is rebuilt and compared before anything is deleted. Codex cannot read the session after that; `codexfold materialize <session-id>` puts it back. Do that before you delete `fold-store`, which holds the only copy.

## Compare and archive

```bash
codexfold contains <a> <b>                # is all of A inside B?
codexfold fork-family show <session-id>   # which sessions were forked from it?
codexfold fork-family compare <a> <b>     # how much do two sessions share?
codexfold archive <session-id> --apply    # archive a session
codexfold remove-contained <a> <b> --apply # delete archived A when all of it is inside B
```

`remove-contained` needs A to be archived and folded after that, with `fold <a> --apply --overwrite`. It keeps the folded copy, so A can still be restored. If `archive` or `remove-contained` is interrupted, its `recover` subcommand completes or undoes it.

## Check and clean up

```bash
codexfold doctor          # rebuild and compare every folded file
codexfold gc --apply      # delete content that no file uses any more
```

`codexfold <command> --help` lists every option.
