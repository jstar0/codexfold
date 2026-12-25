# Speed and overhead

[简体中文](performance.zh-CN.md) · [All documents](README.md)

You will not notice CodexFold running: a session opens in about 1 ms, and anything read once is as fast as an ordinary file. The price is about 420 MB of memory and a slower first read of a whole file.

## Reading

| | Folded session | Ordinary file |
|---|---|---|
| Open | 0.8 ms | 0.1 ms |
| Read the first 64 KB | 1.6 ms | 0.3 ms |
| Read all 100 MB for the first time | 0.1–0.2 s | 0.02 s |
| Read the 100 MB again | 0.007 s | 0.007 s |

Only the part that Codex asks for is unpacked, never the whole file. What has been read stays in the system's cache, so it does not have to be unpacked again. Jumping around in a large file usually takes 2 ms, and now and then up to 30 ms.

## Writing

New turns go straight behind the folded part, which does not change. CodexFold takes about 0.03 ms for an 8 KB record.

A program that forces every single record onto the disk waits about 40 ms each time, against about 5 ms for an ordinary file. Codex does not do that in normal use.

Changing something inside the folded part writes the whole file back first. Codex only adds to the end when you continue a session, so this does not happen then.

## Memory and CPU

| | |
|---|---|
| Background service | 420 MB |
| App, extension and helpers on macOS | 110 MB |
| CPU when not folding | 5% of one core |

## While it folds

It folds only sessions that have been idle for an hour, at low priority, on two cores at most. With less than 5 GB of disk free it does not start. If free space drops to 2.5 GB during a fold, it stops and removes what it has written so far, and the original stays as it was.

## How it was measured

On December 25, 2026, on an M4 Pro (12 cores, 48 GB of memory) with macOS 27 and CodexFold v0.6.0-beta.1, managing 2,765 sessions. Reads used 16 sessions of 20–200 MB, and the table shows medians. Writes were measured in the storage engine itself, 200 of each, without the time the system takes to pass them on. Memory and CPU were read while nothing was being folded.
