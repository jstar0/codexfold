# Speed and overhead

[简体中文](performance.zh-CN.md) · [All documentation](README.md)

Opening a folded session file takes about 1 ms, and once read, it is as fast as an ordinary file. The price is about 420 MB of memory (530 MB in all on macOS) and a slower first read of a whole file. These numbers are for reading and writing files. The time Codex itself needs to parse and show a session comes on top.

## Reading

| | Folded session | Ordinary file |
|---|---|---|
| Open | 0.8 ms | 0.1 ms |
| Read the first 64 KB | 1.6 ms | 0.3 ms |
| Read all 100 MB for the first time | 0.1–0.2 s | 0.02 s |
| Read the 100 MB again | 0.007 s | 0.007 s |

Only the part that Codex asks for is unpacked, never the whole file. What has been read stays in the system's cache, so it does not have to be unpacked again. Jumping around in a large file usually takes 2 ms, and now and then up to 30 ms.

## Writing

New messages go straight behind the folded part, which does not change. CodexFold takes about 0.03 ms for an 8 KB record.

A program that forces every single record onto the disk waits about 40 ms each time, against about 5 ms for an ordinary file. Codex does not do that in normal use.

Changing something inside the folded part writes the whole file back first. Codex only adds to the end when you continue a session, so this does not happen then.

## Memory and CPU

| | |
|---|---|
| Background service | 420 MB |
| App, extension and helpers on macOS | 110 MB |
| CPU when not folding | 5% of one core |

## While it folds

It folds only sessions that have been idle for an hour, at low priority, on two cores at most. With less than 5 GB of disk free it does not start. If free space drops below 2.5 GB during a fold, it stops, discards the partial fold and keeps the original file.

## How it was measured

On December 25, 2026, on an M4 Pro (12 cores, 48 GB of memory) with macOS 27 and CodexFold v0.6.0-beta.1, managing 2,765 sessions. Reads used 16 sessions of 20–200 MB, and the table shows medians. Writes were measured in the storage engine itself, 200 of each, without the time the system takes to pass them on. How memory changes with the number of sessions has not been measured. Memory and CPU were read while nothing was being folded.
