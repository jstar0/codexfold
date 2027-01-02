# Changelog

All notable changes to CodexFold are recorded here. The project follows
[Semantic Versioning](https://semver.org/spec/v2.0.0.html) while it remains
pre-1.0, so a minor version may contain compatibility changes.

## [Unreleased]

### Added

- A first window sets CodexFold up on macOS, as on Linux and Windows. Move the App to
  the Applications folder, open it, quit Codex and click one button. The window shows
  how much space your sessions take and what is still missing, and opens the right
  page of System Settings. If something goes wrong, it undoes what it did.
- The App on macOS has a switch for Codex's own compression.
- On macOS, sessions stay usable when macOS does not start the extension of
  CodexFold or the extension does not answer, whatever the reason is. When every
  remedy has failed for a minute, or for a few minutes when nothing answers,
  CodexFold mounts them through the NFS client that is part of macOS. This needs no
  administrator, and nothing goes over the network. It is a last resort:
  the App says so once and shows it while it lasts, with the reason in its
  diagnostics and in `fs service status`, and CodexFold goes back to the extension by
  itself when that works again.

### Changed

- Before anything has been folded, the App on macOS says when folding begins instead
  of showing that 0 KB were saved.
- On macOS, the App no longer says that something needs attention while CodexFold is
  still repairing it. Only when sessions could not be opened for five minutes does it
  say so, that nothing is lost, and what helps.
- On Linux and Windows, the window and the tray do the same. Before, they said after
  ten seconds that something needs attention, although CodexFold was still repairing
  it. A full disk is still said at once, because only a person can make room. So is
  a missing `fuse3` or WinFsp: the window and the notification name it, instead of
  asking for a restart that does not help.
- A file that a program puts in the place of a folded one is folded after the same
  idle time as any other file, an hour by default. Before, it was folded within
  about ten seconds, so a program that replaces a file every minute caused a fold
  and an old copy to clear away every minute.
- While many deleted or replaced files were cleared away, the service read every
  session and every note about a deletion again for each half second of clearing.
  That took more processor time than the clearing. It now goes on from the list it
  has, and reads only the note of each one again.

### Fixed

- On macOS, the first installation by command often failed after two minutes and
  took the App away again. It put the extension on the list of allowed ones by
  itself, and macOS did not look there. Now it opens the right page of System
  Settings and goes on as soon as you have turned CodexFold on.
- On macOS, the App said that something needs attention ten seconds after it was first
  opened, although CodexFold had not been set up yet.
- On macOS, the menu bar and System Settings now call the App CodexFold, not CodexFold
  FSKit.
- On macOS, an update that did not say where the App is put a second one into
  `~/Applications` when the first was elsewhere. It now replaces the one in use.
- On macOS, the Finder showed the folder of CodexFold as a disk, on the desktop and
  in the sidebar, where somebody could eject it. It no longer does, from the next
  restart on. macOS 26 still lists it in the sidebar. When it is ejected there,
  CodexFold mounts it again within seconds.
- On Linux and Windows, the window said for the first hour that 0 KB were saved and
  that the sessions take up more than before. It now says when folding begins, until
  the first session is folded.
- A round of folding failed when a deleted session was cleared away in the moment
  in which the list of sessions was read, and nothing was folded until the next one.
- A round of folding also reported a failure, without one, when a deleted session was
  cleared away while the round removed its original or read the store. A file that is
  missing although its session was not deleted is still reported.
- While many deleted or replaced files were being cleared away, rounds of folding
  failed again and again, because a session went away while a pack was being built.
  The log then said `no such file or directory`. Clearing now waits while a pack is
  built or its superfluous pieces are removed, five minutes at most, and not at all
  when the disk is nearly full.
- On Fedora and other systems with SELinux, deleted and replaced sessions were never
  cleared away. They went on taking up space, with many of them the service kept a
  quarter of a processor core busy with trying, and CodexFold could not be turned off.
  SELinux gives every file a label, which CodexFold took for data that somebody had
  added. Those left over are now cleared away by themselves.
- On macOS, sessions could stay out of reach until somebody found the cause and
  repaired it by hand: when macOS tried to start the extension of another copy of
  the App, such as an older download or a build, when the App was no longer
  registered, and when the service or the extension hung. CodexFold now repairs
  this by itself. When one remedy does not help, it goes on to the next stronger
  one and takes longer breaks. As long as a program has a session open, it never
  takes the folder away from it.
- On Linux and Windows, a service that hung kept the sessions out of reach until
  somebody ended it, because only a service that has ended is started again. CodexFold
  now notices this by itself and ends the service after three minutes, or after ten
  while a program has a session open. That program gets an error and has to open the
  file again. A service that is only slow or busy goes on. When it does not help,
  the breaks become longer.
- On Linux and Windows, a service that could not mount its file system ended and was
  started again every few seconds, and read the whole store each time. It now stays
  and tries again, with breaks of up to ten seconds, until the cause is gone.
- On KDE with light windows and a dark panel, as on Fedora, the tray icon was dark on
  dark and hardly visible. It now goes by the colors of the panel.
- When WebKitGTK is missing, the message names the package of Fedora and Arch too.
- When WinFsp was missing and then installed, a service that was already running
  did not find it. `setup status` also took WinFsp for installed after it had been
  removed, as long as the setting was there that CodexFold had changed.
- When a program had replaced a file on a full disk, the service could not start any
  more after it had ended, and after a crash on a full disk it started without opening
  a single folded file, until there was room. Nothing was lost. It now starts and opens
  them without any room. Windows itself can still refuse the mount on a full disk after
  several crashes. CodexFold then says so, and mounts by itself when there is room.
- Turning CodexFold off failed when its file system could not be mounted, for
  example without access to `/dev/fuse` or after WinFsp was removed, and the
  session folders went on leading nowhere. `fs restore-all --apply` now writes every
  file back without the mount, whether or not the service runs, and so does
  **Uninstall** on Windows.
- On macOS, commands waited for ever when the file system was mounted and did not
  answer. Turning CodexFold off works then as well.
- On Linux and Windows, CodexFold could not be turned off while its service hung.
  `fs restore-all --apply` now ends a service that has given no sign of life for 30
  seconds, and writes every file back. This also works when the service hangs in
  the middle of it. On Linux, commands no longer wait for ever for a service that
  hangs.
- Without a mount, `fs restore-all --apply` waited up to 30 seconds for the service
  in every round. Now it does so once.
- On a full disk, a folded file could no longer be deleted after a write that did not
  fit, although deleting others worked. The program was told of an input/output error.
  After a crash, such a file could not be read either until there was room. Nothing was
  lost.
- A session that Codex had compressed (`.zst`) was emptied when its content went
  into the store, also when the file had a second name, such as a hard link in a
  backup. Under that name it then read as zeros. Such files are now left as they
  are, and those that were emptied before get their bytes back by themselves.
- On a full disk, a folded file could not be read from the moment a program tried to
  write to it until there was room again. This happened to files that had been folded
  shortly before. Nothing was lost. Reading now uses what was put in place when the
  file was folded, and needs no room any more.
- On Windows, a program that deleted a folded file on a full disk heard that it
  worked, but the file stayed. It is now told that there is no space, or the file
  is really gone.

## [0.6.0-beta.5] - 2027-01-01

### Changed

- Folding a replaced file no longer looks through the whole store three times.
  With 1,100 small files in the store, this step took 5 instead of 807
  milliseconds on Linux, and 66 milliseconds instead of 5.9 seconds on Windows.
  The size of the store is measured in the background. Free space is still looked
  up twice for every file.
- On macOS and Linux, a service with nothing to do kept looking through the whole
  store in every round once a compressed session (`.zst`) was stored. It held on
  to a replaced pack that nobody read any more. It now lets go of a pack ten
  seconds after its last use, and an old pack that is still read, or that comes
  from a very early version, no longer causes that work.
- When many folded sessions were deleted or replaced, the service cleared what was
  left of them without a break and could use a whole processor core. It now rests
  twice as long as it worked, up to ten seconds, as it does when it folds.
- Turning every file back into an ordinary one no longer looks through the whole
  store three times for each file, but once at the beginning. Free space is still
  looked up for every file.

### Fixed

- **On Windows, deleting many files at the same moment could freeze the folder
  with the sessions** until the service was ended. A filter that is part of
  Windows asks about a deleted file while the service is still reporting the
  deletion, and with every thread of the service waiting for the answer nobody
  was left to give it. For the same reason a service that was ended forcibly just
  then never went away. WinFsp now answers that question by itself. In return,
  the time of a file or folder that a program holds open may lag behind when
  another program asks for it directly. Folder listings show it at once.
- A folded file that a program replaces is folded again soon, also while the
  service is busy with the store. Before, it could wait ten minutes for another
  try. The service rests between the files, so with many of them it takes about
  a third of one processor core.
- When building a pack or repairing its manifests is refused because a session
  is not ready, the message names the session and the reason, no longer only a
  number.
- When the store is busy, the log of the service says that the round was
  postponed. Before, it looked like a failure.
- On Windows a program that closed a folded file and opened it again for writing
  could get an error, because CodexFold was still putting on the disk what had been
  written. The open now waits for that, as on Linux.
- Turning CodexFold off could fail after many changes, with "the session has an
  active writer" for files that no program had open, or with "not ready to
  deactivate" although every file was back. Background cleanup held them. It now
  makes way, as it does for programs.

## [0.6.0-beta.4] - 2026-12-31

### Added

- The macOS App runs on macOS 26, and can be built with Xcode 26. It needed macOS 27
  before.

### Changed

- On macOS, a new, renamed or deleted file makes the service look at the folder it
  is in, and no longer at every session. With 7,800 sessions that takes about 1
  instead of 70 milliseconds of processor time each time.

### Fixed

- **A session that Codex had compressed could be lost.** Once CodexFold had stored
  such a `.zst` file, automatic folding could take the emptied original for an
  ordinary file and fold it again: the session then read back as zeros, and its
  content was later removed from the store. This affects macOS and Linux with
  automatic folding on, from 0.4.0-beta.4 to 0.6.0-beta.3. Stored files are now
  left alone, and the service refuses to fold one even when asked to.
- While a file changes or cleanup retires an original, the service can see
  a new checkpoint just before the session state catches up. It now reads
  both again after one second and reports a mismatch if they still disagree.
- On a store made by an older version, a pack may lack part of a folded file.
  When turning CodexFold off, it can now use the retained original if its size
  and SHA-256 still match the folded base. It writes back later appends too.
  If restoration fails, the message no longer promises the file is readable.
- If the service stopped just after a write and the disk is full, the last
  file can be read while its checkpoint waits for space. It stays read-only
  until the service can record the change. Uncertain files stay untouched.
- Folding a replaced file just after a pack was built no longer stops cleanup
  or shows a verification warning when the whole file still reads back correctly.
  The pack alone must still give back every byte before a copy is removed.
- A file folded just as a pack was replaced could become unreadable after
  a restart. The old pack still held bytes the new one had dropped. Folding
  now keeps those bytes separately until the next pack includes them.
- On macOS, deleting a folded file always deletes it, and replacing one always
  works. Before, a file got another number when it was folded, and macOS could
  take it for two files. A program was then told that a file was gone while it was
  still there, or that a file it wanted to replace did not exist. No content was
  lost.
- On macOS, a file can be deleted or replaced while a program is just opening or
  closing it, and whoever has it open can read and write it until they close it.
  Before, deleting it failed with "resource busy" in rare cases.
- On macOS, a folder can be listed while files in it come and go. Before, any
  change in between ended the listing with "Stale NFS file handle". Codex ran into
  this at its start, when it packs old sessions.
- On macOS, a change that takes more than two seconds no longer fails with an
  input/output error while CodexFold is still making it, and one that is under way
  when CodexFold is killed is finished a few seconds later. If such a change was
  shortening the file, programs could read wrong content from it until the Mac was
  restarted.
- On macOS, a file that is deleted or replaced while CodexFold is starting again is
  really deleted or replaced. Before, a program could be told that this had worked
  while the file was still there. If CodexFold stays away, the program gets an error
  after a minute at most.
- On macOS, CodexFold starts again at once after it was killed while it looked into
  its own mount. Before, it could not end until macOS gave up waiting for it, and
  programs that used sessions waited too or got errors.
- On macOS, CodexFold notices at once that the service was started again or updated.
  Before, macOS could keep showing it the identity of the old one for minutes.
- On macOS, the service ends without an error when it is told to stop. Before, its
  log said "context canceled" each time.
- Old packed data goes away again while many deleted sessions are being cleared.
  Each cleared session stopped the removal of old data, so with hundreds of them
  waiting the store kept growing. The two now take turns.
- If a reader briefly holds up cleanup after a full automatic batch, the
  service tries cleanup once more before folding the next waiting files.
  If the store is still busy, it waits the usual interval.
- Turning CodexFold off no longer gets stuck when the original of a file is
  dropped at the same moment. The file itself was right, but its session could
  never be finished, so CodexFold could not be turned off.
- Sessions that got stuck that way with an earlier version are finished on their own.
  This happens only if the dropped original is all that changed and the ordinary file,
  archived or not, still begins with the bytes it was given. Otherwise nothing is
  touched. The log says so once, and `codexfold fs restore-all` names the session.
- When CodexFold cannot read one or more session records, the error now
  names the first affected session and gives the reason along with the count.
- Deleting many sessions slows the service down much less on Windows. Clearing one
  is faster, and the notes of all sessions deleted before are read ten times as
  fast. The service does that several times whenever something changes.
- Turning CodexFold off takes less time. Several files at once now wait for the
  service instead of one after another. They are still written one at a time, so
  each is checked against the free space that is really there.
- A disk space check during restore could report a missing file just after
  its whole session directory had moved. CodexFold now checks for the
  same directory, record and data file at the new location.
- When cleanup finds that a restore has just moved a session directory,
  it stops that pass and tries again later. It still reports a missing
  directory if it cannot verify the move.
- When some files cannot be turned back, for example because the disk is nearly full,
  `codexfold fs restore-all` lists each one with the reason instead of only how many.

## [0.6.0-beta.3] - 2026-12-28

### Added

- A first window sets CodexFold up on Linux. Unpack the download, open
  `codexfold-app`, quit Codex and click one button. The window shows how much
  space your sessions take and what is still missing. If something goes wrong, it
  undoes what it did. Without a desktop, `codexfold setup start --apply` does the
  same.
- Codex's own compression can be turned off, because the two together take up more
  space than CodexFold alone. On Linux and Windows the first window offers it and
  the window has a switch. Everywhere there is `codexfold codex-compression off`.
  Turning CodexFold off puts the setting back.
- What is written to a folded session is folded too. Until now it stayed as it
  was for good, and a session changed further up stayed a whole ordinary file.
  Once at least 1 MB and a sixteenth of the file is new and the session has been
  idle for the usual time, the file is folded again.
- The mount works on Windows 11 with WinFsp. A task in the Task Scheduler starts
  it at sign-in and keeps it running. Folding, formats, settings and numbers are
  those of the other systems. It is a preview: `docs/platform-status.md` lists
  what is untested.
- One file installs CodexFold on Windows, with WinFsp, the tray icon and the
  window, which then turns it on. Windows asks for permission once. Opening a newer
  file updates it, and removing it under Settings > Apps writes every session back
  first and takes everything away. The file is not signed yet, so Windows warns
  about it.

### Changed

- The service does almost nothing while nothing changes. With 1,000 sessions on
  Windows it takes 0.6% of one core on average instead of about 10%. A full look
  at every session without a visible change comes every 30 instead of 5 minutes.
  Reading a file still checks its bytes every time. On Linux the average with 1,000
  sessions is 0.3 to 0.4% instead of 0.8 to 1%.
- Many sessions are folded much sooner with the default settings. In a test on Linux,
  1,000 small ones took 10 minutes once the first could be folded; before, 40 were done
  after 27 minutes. Files are handed over without waiting a second for each, and while
  more are ready than fit into one round, the next one follows after a short pause
  instead of 5 minutes. With a number of sessions per round of your own, every round
  still waits.
- Sessions can be read sooner after login. On Windows it takes 5 to 7 seconds with
  3,000 folded sessions. Before, it took 13 to 15, and 31 while originals were
  being removed. On Linux with 1,000 it takes 0.7 instead of 1.8 seconds when
  nothing is in memory yet.
- Folding a file takes the same time however much is already folded. While it
  folds, the service on Linux uses 26 instead of 49% of one core on average.
- Removing many originals after a large round of folding keeps less than one core
  busy instead of 4 to 5, and takes a little longer.
- Before anything has been folded, the window on Linux and Windows says when folding
  begins instead of showing that 0 KB were saved.
- `fs doctor`, `doctor` and `pack doctor` check several files at a time, on at
  most half of the processors, and `fs doctor` no longer rebuilds every file
  twice. It takes about a quarter of the time (1.7 instead of 6.2 seconds for
  600 MB of sessions) and half of the processor time, and still reads every byte.

### Fixed

- Files can be read soon after a restart, however many folded sessions were
  deleted before. The service cleared every deleted session before it served
  anything: on Windows 30 of them kept all files away for 80 seconds, now for 3.
  They are hidden at once and cleared little by little afterwards.
- Turning off waits as long as deleted sessions become fewer, instead of giving
  up after a minute when many are waiting.
- A crash at one moment of folding a file for the first time no longer stops all
  folding and restoring until somebody removes what was left of it.
- `fs restore-all` goes on while files still come back, instead of giving up when
  a program writes to one of them. It also waits for a file that was deleted just
  before.
- `materialize` also restores a session that was folded after the last pack was
  built. It failed with "object is not packed", every time while the service was
  not running, and now and then while it was packing.
- The hour that a session has to be idle before it is folded goes on counting
  when the service starts again. With more than a few sessions it began anew at
  every login, so on a computer that is never on for much longer than an hour
  nothing was ever folded.
- A new installation folds many sessions per round, as "Automatic" in the
  settings says. Until somebody changed a setting it folded one every five
  minutes, which takes days for a few thousand sessions. On macOS the update puts
  this right. On Linux, change any setting of automatic folding once, for
  example the time between checks and back again.
- Reading a folded session right after changing it always shows the change. If
  the background work loaded the session again at that very moment, a program
  could read the content from before the change, until the next time it was
  loaded a few seconds later. Nothing was lost: the change was stored, and a
  program that wrote again in between got an input/output error.
- Changing a session a moment after it was folded no longer fails with an
  input/output error when its data has just been moved into a pack.
- Old packs are removed sooner: a program that keeps a session open for writing
  no longer holds on to the pack that was current when it opened the session.
- A crash or a full disk at the very moment a change inside a folded session is
  recorded no longer leaves the session unreadable after the next start. Its
  content was never lost, but CodexFold refused to open it.
- A crash at the very moment a change makes CodexFold write a session out in full
  no longer stands in the way of turning CodexFold off or of deleting that
  session. The unfinished copy it left is removed.
- The same is now true for a crash at any other step of changing or deleting a
  folded session. The tests kill CodexFold at every single one of them.
- A file that is changed again at the very moment CodexFold folds it no longer
  leaves part of a fold behind that later could neither be removed nor let
  CodexFold be turned off. The file itself was never touched.
- A file no longer disappears from its folder after another file has replaced it,
  was deleted, and a new one was created with the same name. The record of the
  first file's removal hid the new one. Nothing was lost: such a file was still on
  the disk, and is back in its folder once CodexFold is turned off.
- If CodexFold is killed at the moment it changes to a newly written pack, and
  another file is folded before the change is finished, folding goes on. Before,
  nothing could be folded or packed any more and CodexFold could not be turned
  off; in the worst case the folded files could not be read until it was repaired.
  Nothing was lost.
- A file that is changed twice within a few milliseconds, at the very moment it is
  being folded, can no longer be folded with the content from before the second
  change. Linux gives both changes the same time, so the second one could go
  unnoticed. A later check caught every case the tests produced.
- A file that replaced a folded one, and that is renamed away and back at the very
  moment it is folded, keeps its content. Before, a file that had its name in
  between could be folded in its place, and the right content was gone.
- Deleting a folded file at the very moment CodexFold updates its own note about
  that file works. Before, the program got an input/output error, about once in
  600,000 changes in a test, and the file stayed.
- On Linux, killing CodexFold while it looks for files to fold no longer leaves
  every program that opens a session hanging until the computer restarts.
- Turning CodexFold off works again after it was killed at the very moment the last
  changes of a replaced file were saved. Such a file also no longer keeps the other
  replaced files from being cleared away.
- `fs rollback --to` refuses a place inside `fold-store`. A file written there would
  have been deleted together with the store.
- One session that cannot be written back, for example because its folder holds
  something CodexFold does not know, no longer keeps the others from being written
  back. It is named, and everything it has stays as it is.
- An installation that was killed halfway no longer leaves a hidden copy of the
  program behind for good. The next one removes it.
- Deleting a session while CodexFold is folding no longer fails with an
  input/output error. The file is gone at once, and its data is removed when the
  background work is done.
- Creating a file with the name of a deleted session no longer fails with "no
  such file" if the background work runs at that very moment.
- The data of a session that was renamed or archived just before it was deleted
  is removed from the disk. It used to stay there for good.
- After each round of folding, the number of folded sessions is no longer shown
  as the number that this round has folded.
- A session whose folding was given up on a full disk is folded once there is
  room again, not only after the next start of the service.
- The sizes no longer go missing for up to 15 minutes when they are counted at
  the moment a file is being folded. Files that come and go meanwhile are not
  counted, and a count that fails is repeated within seconds.
- When turning CodexFold on or off is cut off and Codex has made its session
  folder again meanwhile, the next try no longer gets stuck. An empty folder
  gives way to the files; one that has files stops it, names both folders, and
  can be tried again once they are sorted out.
- `fs restore-all` lists the sessions that exist only in `fold-store` because they
  were folded by hand and their original was removed. Whoever followed the steps
  for removing CodexFold deleted them without a warning.
- `fs restore-all` and `fs rollback` wait for a service that is busy instead of
  giving up. A rollback that fails removes the file it wrote, and one that was
  cut off can be repeated, also after the session has grown. Before, the file
  left behind made every later one refuse.
- On Windows, a write no longer fails because something else reads the state of
  the same session at that moment.

## [0.6.0-beta.2] - 2026-12-26

### Added

- A tray icon and a window for Linux, with the same numbers, settings, history
  and words as the macOS App: `codexfold-app` in the Linux archive. It uses the
  desktop's own fonts, colors and dark mode, and WebKitGTK for the window. The
  same program runs on Windows and will be in that archive once Codex can read
  folded sessions there.
- The Linux service writes how much was read and written, which the window shows
  as speeds.
- Every release archive carries `THIRD_PARTY_LICENSES.txt`, the licenses of the
  libraries inside the programs.

### Changed

- The Linux mount no longer uses libfuse and only needs the `fuse3` package. One
  program runs with every version of it. In the same virtual machine, listing
  3,000 files with details takes 0.23 instead of 2.8 seconds, and opening a
  folded file and reading its beginning 0.17 instead of 0.56 milliseconds.
- On Linux a file that was deleted or replaced while a program had it open stays
  readable and writable for that program, as in any other folder.
- The Linux service counts as started once the folders are there, and systemd
  never stops trying to start it again. An existing installation gets this after
  `codexfold fs service stop --apply` and the install command from
  [Install](docs/install.md#linux).

### Fixed

- The settings now offer "5 minutes" for how often to check. That has always
  been the default, but the App showed it as 30 minutes and wrote 30 minutes when
  any other setting was changed. Times written into the settings file by hand
  are kept as well.
- A new installation shows its sizes within seconds. Until now it could say 0
  for 15 minutes.
- On macOS the time under the pointer in History stays on one line and no longer
  pushes the chart down.
- Linux no longer needs `lsof`. Without it nothing was ever folded, and only the
  log said so. The kernel now answers whether a file is being written, and it
  also counts processes that `lsof` could not look into: those of other users,
  in containers, or hiding their open files.
- `cp -a` from a session folder on Linux no longer reports "No such file or
  directory" for permissions after copying the right content.
- Folding a file keeps its modification time and its permissions, and so do
  rewriting its middle, compacting it and unfolding it. Before, a folded file
  looked as if it had been changed at the moment it was folded.
- A file is never missing while it is being folded. For less than a millisecond
  it could be in neither place, and a program that looked just then was told "No
  such file or directory".
- A file can be created again under the name of a folded session that was
  deleted. It said "No such file or directory" before. Deleting two folded
  sessions of the same name no longer keeps the service from starting.
- Folded files still open when the disk is completely full. Opening one needed
  room for a small new file, so at the worst moment every session failed to open.
  The service also starts again on a full disk now.
- A folded file that cannot be loaded, for example after a crash on a full disk,
  reports an error and stays in its folder until it can. Before, it looked
  deleted, so a program could write a new file in its place, and one such file
  kept others from being loaded.
- `fsync` through a file opened for reading, which is what `sync FILE` does, now
  also covers what another program has just written into a folded file.
- Deleting a file no longer reports an error on a full disk after the file is
  gone.
- `codexfold fs restore-all` no longer waits up to ten seconds for each file.
- Opening a folded file for writing no longer fails because the service happens
  to be checking it at that moment.
- A program that has a folded file open for reading while it becomes an ordinary
  file again sees what is written later. It kept seeing the old end of the file,
  and on Linux the next append could then overwrite the one before.

## [0.6.0-beta.1] - 2026-12-25

### Removed

- The first Windows preview: the WinFsp mount, its services, the tray and the
  setup scripts. It had its own defaults, numbers and wording, and CI never
  mounted it. Anyone using it should go back to ordinary folders with
  `v0.5.0-beta.1` before installing a newer version. The commands that work
  on ordinary files stay available on Windows.
- `fs enroll run` and `fs enroll stop`, which only the Windows preview used.

### Added

- `AGENTS.md`, the rules for contributors and their agents: the result, the
  limits and the proof every platform needs, and who decides what.
- `DESIGN.md`, the rules for every interface: what it shows, its words and its
  look.
- `platform/README.md` and a head start for new platforms: one interface for the
  filesystem service, empty Windows parts to fill in, and one install test for
  every system.
- The service writes its status files on Linux too, so an interface there can
  show the same numbers as the macOS App.
- A new installation has its sizes at once instead of after 15 minutes.
- CI installs the Linux archive on Ubuntu 22.04, 24.04 (arm64) and 26.04 and
  uses the real Codex CLI on the mount, before, during and after.

### Fixed

- The mount works on Ubuntu 26.04, Debian 13 and other systems that have
  `libfuse3.so.4` instead of `libfuse3.so.3`.
- Going back to ordinary folders no longer gets stuck after the service was
  killed while it removed an original copy. Nothing was lost, but
  `fs restore-all` failed every time.
- The original copy of a file that was shortened after folding is removed like
  any other. Until now it stayed on disk, and folding reported an error in
  every round.
- `fs repair-rollout` and `fs reconcile-rollout` work on Windows. They always
  failed with "Access is denied", which CI missed because it ran only tests
  picked by name there.

## [0.5.0-beta.1] - 2026-12-25

### Changed

- The project moved back to `github.com/jstar0/codexfold`, and so did the Go
  module. Versions 0.3.0-beta.1 to 0.4.0-beta.4 keep
  `github.com/samekind/codexfold` as their module path.
- The macOS menu bar panel and main window are redesigned. The space saved is
  drawn to scale as a folded strip; pointing at it in the main window unfolds it
  to the original size. The panel gives every state one line, with a button when
  there is something to do. The main window has two pages, one for the settings
  and one for the history.
- CodexFold has one mark, the folded strip, in the macOS menu bar, on the App,
  which had no icon, and in the Windows tray.

### Fixed

- The history charts draw at most 240 points. A month of history was over 40,000,
  drawn again every second while the window was open.
- Opening the macOS App while it runs shows its main window. It did nothing, so
  there was no way in when a full menu bar hid the icon.
- The number next to the macOS menu bar icon is readable on a light menu bar.
  It was always white.
- The App notices that its login item was allowed in System Settings without
  being started again.
- `fs service install` on macOS starts the new App. The previous one kept running
  when macOS had started it at login.
- `fs service install` on macOS no longer drops the mount for a few seconds right
  after it reports success.
- `scripts/build-macos.sh` leaves no second copy of the FSKit module registered.
- `fs service stop` on macOS no longer fails with "not currently mounted" when
  the system has already detached the mount by the time CodexFold asks for it.
- The storage report counts each session once. A session with a second copy,
  left by Codex when it compressed or archived it, was counted twice, so the
  App's "Space saved" was too high: on one Mac 113.9 GB of session content
  instead of 76.4 GB. If the copies differ in length, the longest one counts.
  The disk space figure was right.

## [0.4.0-beta.4] - 2026-12-22

### Added

- The Linux archive can mount: it is built with FUSE3 support and loads
  libfuse3 only when a mount starts. The Windows archive carries the WinFsp
  mount, the tray, the folding service and the setup scripts.
- `scripts/build-macos.sh` builds the helper and the signed App from source with
  any paid Apple developer team. Teams other than the maintainer's get their own
  identifiers, because Apple ties each one to the first team that registers it.
- `<codex-home>/.codexfold-roots.json` lists the folders to fold. Without it they
  are `sessions` and `archived_sessions`.
- Files in any format fold. A format CodexFold has never seen is stored as
  chunks of bytes; before, such a file stayed unfolded.
- A Chinese README. Platform test evidence and the commands that work without
  the mount moved to `docs/platform-status.md` and `docs/command-line.md`.

### Fixed

- Damaged records in folded sessions. macOS writes whole pages. When a folded
  file ended exactly on a 16 KiB page boundary and that page was sent again, it
  consisted of complete JSON lines starting at the last append offset. The write
  path took it for an append with a stale offset and put it at the end of the
  file, and the next record was written on top of it. Unfolded files had a guess
  of their own, which held appends in memory and dropped them at fsync when they
  were not complete JSON lines. Every write now goes to the offset it came with.
- Starting the service no longer checks session files or rewrites them. Repair
  runs only through `fs validate-native --repair`.
- The "backend is recovering" alerts on a busy or sleeping Mac. The supervisor
  ran at the lowest CPU priority with a two-second limit, and 280 of 287 reports
  in one week came while files were being served normally. Running out of time
  now counts only after ten seconds in a row, time asleep does not count, and
  the supervisor runs at normal priority.
- "Background session refresh is taking longer than usual" on an idle service. A
  check that finds nothing to refresh now counts as a completed one.
- Automatic folding can be stopped, and a full disk stops it. Turning it off
  while a pack was being written killed the work and left the partial pack on
  disk until the service restarted. Free space was only looked at before a step
  began. Now a stop takes effect at once and removes what was half written. A
  running fold or pack build checks the disk every second and gives its space
  back when less than half the reserve (2.5 GiB by default) is left. Old
  generations are still collected when there is no room for a new one.
- A cleanup that was killed while it removed an old generation left it in a
  hidden folder for good. The next start finishes the removal or undoes it.
- On Linux with an older kernel, a folded Codex `.zst` kept its last block on
  disk and counted as not fully released.
- A manifest that vanished while the store was being listed ended the list as if
  it were complete. That is now an error.

### Changed

- A folding cycle takes about a minute instead of about 25. Every
  step used to read the whole store again to check it, about 18 times per cycle.
  Now a step reads back only what is new, a record next to the store says which
  files were already checked, and older ones are reread a little per cycle so
  that all of them are checked again about monthly. `pack doctor` and `doctor`
  still read everything. Measured on a copy of a store with 13 GB of packs,
  2 million objects and 5,500 files, a whole cycle took 38 s on an idle Mac
  and 91 s on a busy one, with 20–29 s of CPU and 210 MB of memory. The first
  check after this update reads the whole store once.
- Automatic folding runs below everything else: low CPU and disk priority on
  macOS and Linux, below-normal priority on Windows, and two threads.
- CodexFold no longer keeps triggers in Codex's database. The service removes
  the two that earlier versions added. Paths Codex saved inside the mount keep
  working after deactivation, through links left in its place.
- Folded sessions open about four times faster. On real sessions of 20–200 MB an
  open went from 9.2 ms to 2.3 ms (median), and the first and last 64 KiB from
  13 and 9.7 ms to about 1 ms. Read leases no longer flush the disk, a first read
  fetches what was asked for instead of a 12 MiB block, and large reads decode
  in parallel.
- Folded files no longer hand the macOS extension a shared read window. Earlier
  extensions keep working with the new service.
- The service no longer redoes its whole store every few seconds when
  nothing changed. On a machine with 2,766 managed sessions and 1,521
  deleted ones, the daemon spent 21–28 s of CPU per minute while Codex was
  idle or lightly used, about 2 million file calls every 30 s; it now spends
  about 2.4 s and 30,000 calls. Specifically:
  - The managed reload skips its full pass while a cheap fingerprint of the
    store (directory times and the namespace version) is unchanged and the
    last pass left nothing pending; it still runs at least every 5 minutes,
    and at once on any change or wake.
  - A deletion whose purge already completed is not proven again on every
    pass while its tombstone is unchanged, and its extra rediscovery is
    skipped.
  - Session discovery looks entries up relative to the sessions directory
    and skips initial-publication lock files without a lookup.
  - Status heartbeats whose content did not change, and enrollment progress,
    are no longer fsynced each second; any real change is still durable.
  - The storage status and maintenance reports reuse what they read from
    unchanged manifests: a storage scan went from 7–11 s to about 1.4 s.
  - A folded Codex `.zst` held open is no longer re-proven (read and hashed
    in full) every 30 s, and a native replacement whose fold failed is
    retried after 10 minutes or when it changes, not every 10 s.
- A volume sync flushes only files written through the mount since their
  last sync. FSKit asks for one often while Codex works, at times about 160
  a second, and each fsynced every open writer even with nothing new to
  write. Go's fsync on macOS is `F_FULLFSYNC`, which flushes the whole drive
  cache: five open Codex rollouts made 7,188 full flushes in 9 s.
- Reads of packed sessions look objects up far more cheaply. Opening a pack
  generation validated its 2 million index records one small read at a
  time, 2.5 s on every resolver open; it now streams the index in 4 MiB
  chunks, 58 ms, and keeps every 64th digest so a lookup reads one short
  run instead of binary-searching the file (about 21 reads). Lookups made
  while reading are remembered (16,384 objects), and an object's block
  records are read together instead of one read each.
- Codex `.zst` files that do not fold are remembered across restarts until
  they change (or for 7 days), instead of being decoded again after every
  daemon start.
- The service holds about half the memory. Every managed session kept its
  whole decoded manifest to serve reads, including each part's kind, JSON
  path and hex digest string: 340 MB of the daemon's 383 MB heap for 2.5
  million parts. A session now keeps 48 bytes a part (digest and stored
  size; raw sizes come from the end offsets it already kept). On one
  machine the daemon's physical footprint went from 615 MB to 342 MB and its
  startup peak from 1.4 GB to under 1 GB.
- A service start does about a third less work (25 s to 17 s of CPU in its
  first minute on one machine):
  - Opening a session no longer re-hashes its active delta or backing file
    when the file's size matches its checkpoint and it has not changed
    since that checkpoint was written (by its inode change time). Every
    start had re-read 5.4 GB of backing files to find them unchanged.
  - The storage status report, the enrollment report and the inventory
    that prices foreground copy-on-write share one manifest cache, kept in
    `<store>/service/cache` across restarts. Each used to decode every
    manifest on its own, the pricing inventory every 2 minutes while Codex
    wrote, and every start decoded all 1.2 GB again: the first scan after a
    start went from 6.7 s to 1.3 s.
- `kill -USR1 <daemon pid>` writes heap and goroutine profiles of the
  running service to `<store>/service/logs` for `go tool pprof`,
  `kill -USR2 <daemon pid>` a CPU profile of the next 30 s, and a file
  named `startup-cpu-profile.request` in that directory makes the next
  start record a CPU profile of its first minute there.

## [0.4.0-beta.3] - 2026-12-09

### Added

- Windows WinFsp drive hosting, persistent SCM folding service, native tray with
  a WebView2 dashboard, policy controls, batch progress, measured space accounting,
  aggregate history and diagnostics. Activation and ordinary-storage recovery
  scripts retain the original namespace and verified recovery materials.
- Windows resident-frontend/storage-engine separation with paused-policy and
  open-handle checks, verified candidate images and failed-candidate rollback.
  Legacy installations need an offline upgrade before live engine replacement;
  frontend updates still require an offline operation.
- Windows CI now executes the focused adapter, service, worker, tray and shared
  integration tests in addition to compiling every package. The required check
  keeps its existing `windows-compile` name. This is not a full Desktop GUI or
  power-loss qualification.
- Codex-compressed rollouts are folded too. Codex now compresses every rollout
  idle for seven days to a sibling `rollout-*.jsonl.zst` (zstd level 3) and
  deletes the `.jsonl`, which pulled sessions out of the store one by one: on
  a real machine 1,288 managed sessions left this way, the saved figure fell
  from 69% to 38%, and 3,623 `.zst` files held 24.2 GB that CodexFold never
  touched. The service now folds each settled `.zst` in place: it proves that
  libzstd 1.5.7 (the version Codex links, built in through
  `github.com/DataDog/zstd`) re-encodes the decoded content to the file's exact
  bytes, folds the content into the store, writes a marker attribute and
  releases the file's data blocks with a hole punch. Path, inode, size, mode,
  times and other attributes stay. The mount re-encodes the original bytes on
  read, refuses writes, hides the marker, and fails with EIO rather than serve
  the empty blocks if it cannot. All 3,623 real files reproduced byte for byte.
  On the same 3,280 sessions the store needs 12.5 GB where Codex's per-file
  zstd needs 18.2 GB, because forks and subagents repeat long prefixes.
  A dry run prices every file first, and a file is folded only when that
  costs under 80% of its `.zst`: a rollout that shares nothing with the store
  folds larger than Codex's own zstd (one real 205 MB rollout: 83.5 MB folded
  against a 68.6 MB `.zst`), so it stays as it is. Folding follows the
  automatic-folding policy and never runs alongside an enrollment cycle. Manifests whose file Codex deleted are released only after
  two scans fifteen minutes apart; a file that lost its marker is found again by
  inode and re-marked instead.
- `fs native-zst status` reports folded and unfolded files. `fs native-zst
  restore --all --apply` writes the original bytes back; run it, with
  automatic folding disabled, before installing a CodexFold build without this
  support, which would otherwise serve the empty blocks.

### Changed

- The storage figures (`storage.json`, the saved percentage) now count the
  native session tree as well as the store: logical bytes are all session
  content, decoded, and physical bytes are everything on disk. Before, native
  `.jsonl` and `.zst` files were left out, which hid how much space Codex's
  sessions really used.

### Fixed

- CodexFold no longer reads Codex's thread index to decide where a folded file
  lives. Codex repoints a thread at a new rollout file when it compacts the
  context, or when a message is edited, reverted or forked, and it compresses
  idle rollouts to `.jsonl.zst`. The service used to follow that pointer. On a
  real machine it moved folded history onto Codex's new files, which hid them,
  made Codex's open writer fail with EIO and removed the original path. Codex
  then showed "thread not found", "Failed to edit message" or "Compaction
  interrupted", and wrote its next turns into the wrong file.
  - Routes now come only from CodexFold's own namespace, which records every
    create, rename and unlink made through the mount.
  - Each file is folded as its own object with a random `file-` id: originals,
    continuation rollouts, forks and subagent rollouts alike. Enrollment scans
    the native directories instead of Codex's database. The daemon folds each
    file in one transaction and never removes the native file before
    publishing its route.
  - On first start, existing folded sessions are named from the path they were
    folded from. A session whose path is now occupied by another file is left
    unmounted and listed for `fs namespace resolve`, instead of being guessed.
  - `fs rollback` works for every managed file, including ones Codex does not
    list, and refuses to overwrite a different native file.
  - New `fs restore-all` turns every folded file back into an ordinary file as
    the first step of an uninstall. `fs namespace backfill` shows the naming
    decision for each legacy session without changing anything.
  - The daemon, recovery and rollback keep working when `state_5.sqlite` is
    missing or locked.
  - On a real machine the first start named all 2,568 existing sessions in
    about a second. Two threads that Codex had continued in new files got
    their folded history back at its original path. One of them had a turn
    hidden behind the folded copy, and Codex now shows it.
- Automatic folding no longer fails every cycle on a session id that was
  deleted and then reused. An older build gave a later file the same id as a
  deleted session. That state stayed tied to the deletion record, and every
  cycle failed trying to clean up its original. Cleanup now skips deleted
  ids, as the service already does. On one machine every cycle had failed
  for 9 hours, and the status stayed in "reclaiming".
- `fs service update-daemon-live` no longer waits for a folding cycle to
  finish. It interrupts the cycle the way turning folding off does, and the
  new daemon resumes it. A failing cycle had held an update back for hours.
  The result names the interrupted phase.
- Session management no longer stays at "recovering" after a fold was
  rejected or cut off. A reload registers the prepared state of a fold in
  progress. When the fold was rejected because the file changed, or a restart
  set it aside, its name went away but its registry entry stayed, and every
  later reload reported that session as missing. The mount kept working, but
  the status never became healthy and the menu bar kept reporting it. On a
  real machine this followed a restart that interrupted a fold. The registry
  now drops an entry that has no state, is not mounted, and is neither named
  nor unresolved in a complete namespace.
- The service is usable sooner after a login or a restart. The first storage
  pass verified every packed session before it could remove an old pack
  generation, and it ran right away, on several cores, while Codex and other
  readers were loading their sessions through the mount. It now waits 15
  minutes.
- Pack builds cut off by a restart no longer leave gigabytes behind. A killed
  build left its staging generation (`packs/.generation-*`) and its reference
  index (`.pack-references-*`), and maintenance never removed them. On a real
  machine three such generations and four indexes held about 3.2 GB of their
  own. The storage pass now removes them while it holds the objects lock that
  every build takes first, so a running build keeps its directories.
- Reading a status file no longer fails when its publisher replaces it at the
  same moment. Every status write renames a complete file into place, about
  once a second per component, and a read that overlapped a rename reported
  that the status had changed. The live-update takeover check and the Windows
  tray read these files. A read now starts over, up to eight times.
- Old pack generations are removed while Codex has folded threads open. Removal
  waited until no folded session had a reader or writer. Codex keeps the
  threads it shows open, so that point rarely came. Each enrollment cycle still
  published a generation with about 0.55 GB of its own indexes and recovery
  archive. On a real machine, 26 superseded generations, 15.6 GB, built up in
  two days and filled the disk, and folding stopped for want of space.
  Removal now relies on generation leases: a session's resolver holds the
  generation it reads until it closes, and a leased generation is never
  removed. The proof that every manifest reads back from loose objects and the
  current pack still runs. It now runs once per pass while CURRENT, the
  manifests and the managed references are unchanged, instead of twice for
  every generation removed.
- Foreground session opens can ask registered background maintenance to yield
  and retry without bypassing writer locks. Copy-on-write budget checks reuse
  a shared inventory instead of scanning the store while holding file locks;
  current free space is still checked for each operation.
- A failed deletion cleanup no longer blocks unrelated managed-session reloads.
  macOS provenance-only metadata changes are accepted only when the original
  deletion proof recorded that metadata form; unknown materials remain intact.
- Transport health probes have one bounded deadline. Slow inventory refreshes
  no longer manufacture a session-access outage; actual outstanding FSKit file
  requests retain the ten-second incident threshold and bounded diagnostics.
- Failed or short appends roll back only that append, and storage budget errors
  map to ENOSPC. A verified 256 KiB read-lease reserve can be released under
  disk pressure without bypassing reader/collector coordination.
- macOS incidents use quiet, deduplicated system notifications instead of
  automatically activating a fault window. Recovery removes notifications;
  denied permission does not fall back to a modal window. Read-only disk-space
  monitoring still works when status files cannot be written.
- Daemon live updates accept a bounded `--takeover-timeout` for slower stores;
  the default remains nine seconds and failed takeovers retain rollback.
- Replacement-file background folding follows the effective external-worker
  policy on Windows, including the fresh paused-builtin acknowledgement. Native
  repair readers allow delete sharing there, and the read reserve recognizes
  Windows writable file modes while retaining identity and exact-content checks.
- Canonical managed rollouts now support same-namespace backup renames and
  native temporary-file replacement used by `jstarctl codex rebind`. Durable
  names preserve backups and old readers across replacement/reload; stable
  replacements fold in the background, respect the automatic-folding policy,
  and do not get enrolled again under their logical Codex thread ID.
- A damaged active rollout no longer keeps the mount down. After the disk
  filled, about 10 KB of binary memory was left inside one rollout; the
  startup preflight rejected the file, `fs serve` exited, and launchd restarted
  it every two seconds with no mount, so Codex hung on a dead
  `~/.codex/sessions`. The startup preflight now repairs such files: damaged
  records and an unfinished final record are moved to
  `<native-root>/.codexfold-native-quarantine/` with a manifest that records
  their offsets and SHA-256, and the rollout is rewritten through an atomic
  rename of a clone (APFS clones share unchanged blocks, so this needs little
  free space). Mode and modification time are kept. A complete final record
  that only lacks its newline gets the newline. Anything that cannot be
  repaired is logged and served unchanged instead of aborting startup.
- `fs validate-native --repair` applies the same repair by hand while the
  filesystem service is stopped. Without the flag the command stays read-only.
- Deleting sessions now shrinks the store. Maintenance only rebuilt the pack
  when a top-level manifest was newer than it, so a session Codex or the user
  deleted kept its objects in the pack indefinitely. A manifest the published
  pack still carries but the store no longer has now triggers a compacting
  build, and nested manifests count as new.
- Folding works on a nearly full disk. Every operation must leave the 5 GiB
  free-space reserve at its peak, and space it frees only counts afterwards,
  so pessimistic peaks blocked the very work that frees space:
  - A Codex `.zst` is folded straight from its decoder instead of staging its
    decoded content (up to 2.7 GB for one real rollout). When space is short a
    dry run prices the fold exactly, so a file whose content the store already
    holds costs almost nothing. Such a fold may run below the reserve, down to
    1 GiB free, when its peak is under 64 MiB and it frees at least four times
    that; files that do not fit yet are retried, not given up.
  - A pack build no longer copies the whole pack when objects were dropped.
    It rewrites only the old pack files whose dead and raw blocks make it
    worthwhile, best payoff per copied byte first and only as many as fit the
    free space, and hard-links the rest. A file with no live block is dropped
    without copying anything. Dead pack bytes trigger another build once there
    is room to make progress.
  - Session enrollment priced every rollout at three times its raw size, so
    on a tight disk a large session was never enrolled even when it was a
    fork whose content the store already held. When that price does not fit,
    the planner now asks for the exact price: a dry-run fold that writes
    nothing, cached by file identity and pack generation, charged twice (loose
    objects and the next pack). `codexfold fold --apply` measures the same way
    when space is short, and pack builds price loose objects by their
    compressed size on disk instead of their raw size.
- Loose objects are compressed at the pack builder's level through one shared
  encoder instead of a new encoder, with its own worker goroutines and
  window, per object.
- Pack builds entropy-code small blocks. `SpeedDefault` gave up on blocks whose
  only redundancy is entropy (base64 payloads, encrypted reasoning) and a 2:1
  cut-off kept other small blocks raw: 7.07 GB of a real 14.83 GB pack. Builds
  use `SpeedBetterCompression`, keep a block raw only when compression does not
  shrink it, and recompress raw blocks during compaction; about 2.1 GB of that
  pack goes away. Decoding cost is unchanged.
- Mount reads no longer fail with "Too many open files" while several folded
  `.zst` files are read at once. The FSKit extension ran at launchd's
  256-descriptor limit, and a folded file used about fourteen of them because
  it was handed a shared read window that primed nine prefetch channels on
  open. Folded files now get no shared window. The extension raises its
  descriptor limit at start (1,200 files held open through a real mount put
  1,438 descriptors on it without an error) and caps prefetch channels at 48
  across all open files. The extension change needs the App build 117 install,
  not just a daemon live update.
- A folded `.zst` from which APFS kept a few extents allocated was re-proved
  and re-punched every thirty seconds. It is now left alone until it changes,
  and only bytes actually released are counted as freed.
- A managed session's native snapshot left behind after deletion no longer
  blocks readiness. The mount hides that path on purpose, but the canonical
  readiness probe waited for it. As a result, automatic enrollment reported
  `mount-warming` for every session (1,626 on a real machine) and enrolled
  nothing, and `fs service start` failed its health gate. The probe now skips
  the routes of deletion tombstones. A failed native FSKit start also left the
  mount attached with no backend, so every read in it failed; it now reclaims
  the mount the way an explicit stop does.
- A slow daemon reply no longer leaves the mount answering "Protocol error"
  to every lookup. When a request timed out, the extension kept the
  connection, read the late reply as the answer to its next request, and
  failed that request's ID check. Recovery ignored the resulting EPROTO, so
  every later request failed the same way until the daemon restarted. Open
  files kept working through their own connections, which hid the fault until
  Codex restarted and could not resolve any rollout. Any failure between
  sending a request and consuming its reply now closes the connection, so the
  next request recovers on a fresh one. This needs App build 118.
- Codex-compressed rollouts (`rollout-*.jsonl.zst` recorded by Codex) are no
  longer picked for JSONL enrollment. Validating their zstd bytes as JSONL
  failed and aborted every enrollment cycle; the `.zst` folder handles them.

## [0.4.0-beta.2] - 2026-10-01

### Added

- `fs service update-daemon-live` replaces only the filesystem daemon. Codex,
  the supervisor and the FSKit mount all stay up, so a fix no longer costs a
  maintenance window. The candidate must answer `fs serve --help` with the
  required backend flags before the running daemon is signalled, and a
  replacement that does not take over within nine seconds is rolled back to the
  previous binary. This does not cover App or FSKit extension updates.
- A signing-team preflight on every service binary update. macOS refuses to let
  the Team-signed launcher exec a binary carrying a different team, and kills it
  with an invalid code signature about a second after launch, before it can
  write a line of its own log. An ad-hoc `go build` output passes
  `codesign --verify` and runs from a shell, so the failure was invisible until
  the mount stayed down; it is now refused with the command to sign it
  correctly.

### Fixed

- Reclamation no longer blocks itself. The writer lease is held only for
  recovery mutual exclusion rather than for the life of the daemon, so the
  cleanup that must lock every managed session can actually run. On the
  maintainer's 2,435-session store this took retained pack generations from
  four to two and the reported saving from 18.8% to 69.1%.
- Cold start recovers sessions eight at a time instead of serially, and no
  longer rewrites and fsyncs a writer lease or an unchanged mount
  acknowledgement per session. Backend readiness on a 2,435-session fixture
  went from about 45.9s to about 4.8s, and a 300-session baseline from about
  6.4s to about 2.5s.
- Enrollment planning loads the storage inventory once per round while still
  reading live free space for every budget decision. The first inventory takes
  about 6.2s and the following 200 decisions in that round total about 0.3ms.
  An idle policy heartbeat reuses the last known managed count instead of
  rescanning every managed state every two seconds.
- A cycle catches up manifests an earlier cycle left unpacked, and
  `retire-loose` repacks and retries rather than deleting an original the pack
  does not yet cover. Pack budgeting charges the actual encoded size of reused
  chunks instead of counting the old pack again.
- An old pack generation is collectible once its reader leases are released and
  the per-object deletion proof passes, rather than retaining a second complete
  compressed library indefinitely. The duplicate whole-store doctor pass before
  reclamation is gone; the full pack and manifest readback and the per-object
  proof are not.
- A managed-state inspection cache could treat a changed store as unchanged.
  It compared modification and change timestamps, which Linux quantises to the
  kernel tick, so a same-size rewrite or a directory addition inside one tick
  was indistinguishable. This cache sits on the path that proves an object is
  unreferenced before it is deleted; a stamp is now only cached once it has
  settled relative to the start of the refresh that read it.
- The native namespace watcher survives a fresh mount. It follows
  `sessions` and `archived_sessions` when activation replaces those
  directories, and re-watches by inode after a file is atomically replaced at
  the same path.
- Managed-state reload runs on a ten-second fallback instead of a full scan
  every second, with the one-second heartbeat still published independently and
  an error if a reload stalls past twenty seconds. The full storage inventory
  refreshes every ten minutes, or immediately after a fold or reclamation.
- The real-fold acceptance script no longer hardcodes the previous flow's cycle
  counts, and no longer mistakes its own command line for a leftover test
  process.

### Changed

- The menu bar distinguishes waiting for free space from data that still needs
  verification.


## [0.4.0-beta.1] - 2026-09-13

### Added

- Automatic batch sizing for periodic enrollment. A cycle rebuilds the whole
  pack whether it folds one session or two hundred, so the batch is derived
  from the rebuild and per-session costs the last cycles measured, keeping that
  fixed toll to about a quarter of the work. The Auto fold pane gains a
  "How many per pass" control for choosing a size directly; `batch_size: 0` in
  `<store>/enrollment/policy.json` is the automatic setting.
- A Darwin-only controlled host-interruption canary for the native append
  journal. It arms only with explicit environment variables, persists a
  journal and partial JSONL tail on an isolated internal-volume fixture, and
  requires a changed boot identity before product startup recovery can pass.

### Fixed

- A staged canonical snapshot that already existed is reused when it is
  byte-identical to its source. Refusing it made a migration that failed after
  staging permanently unretryable, stranding folded sessions next to the
  originals they should have replaced.
- A failed migration no longer skips reclamation. The pack build earlier in the
  same cycle has already written a new generation, so returning early left the
  store larger every cycle for as long as one session stayed stuck. Deleting a
  user's original still waits for a clean cycle.
- Enrollment planning consults the batch limit before pricing a candidate
  against the storage budget. Each price is a full store scan, so pricing every
  candidate turned a sub-second plan into one that timed out, which the Host
  reported as nothing left to fold.
- A cycle repacks once before the storage-health gate blocks it. A pack build
  refused for free space leaves manifests pointing at unpacked objects, and the
  gate then blocked every candidate without anything ever repacking.
- The Host preserves policy fields it does not model. Writing a fixed batch size
  back reset a tuned batch whenever any switch in the pane was flipped.
- A mount-table probe that exceeds its deadline is treated as inconclusive
  rather than as recovery, gated on the backend still answering. Status
  publication no longer waits on reconciliation, the steady-state probe runs
  once every five intervals, and mount-recovery polling backs off.
- A status channel that stops advancing degrades the indicator instead of
  raising an incident, and escalates only once sustained. A component reporting
  failure still alerts at ten seconds.
- Read-ahead extends its horizon only after a read advances into the adjacent
  block, so a lookup no longer pays for a scan it is not performing.

### Validation

- 205 sessions whose native originals had been retired were read back through
  the mount and compared against the SHA-256 recorded at retirement: 666 MB,
  byte-identical, every JSONL record parseable.
- A real `reboot -q` interruption ran at the durable-journal / partial-tail
  checkpoint. On the next boot, automatic recovery restored the exact base
  SHA-256, rejected partial data, cleared the journal, and the independent
  Pack-only FSKit canary returned to 11 healthy doctor components with its
  256 MiB fixture unchanged.

## [0.3.0-beta.2] - 2026-07-24

### Added

- Bounded-memory Pack V3 storage with indexed packfiles, exact object and
  manifest verification, and pack-only session reconstruction.
- Dry-run-first retirement of loose objects and retained native snapshots,
  including durable proofs, interrupted-retirement recovery, and exact native
  rollback after the original snapshot is gone.
- A native FSKit Unix-socket path preflight that rejects service definitions
  macOS cannot bind.

### Changed

- Filesystem and enrollment health checks now verify manifests through the
  authoritative current pack after loose objects are retired. A present but
  unreadable `packs/CURRENT` fails closed instead of being masked by loose
  objects.
- The isolated current-client Canary now covers Pack-only CLI and Desktop
  resume, a real repository test run, official Desktop fork, parent/child
  isolation, service restart, process recovery, and canonical native rollback.

### Validation Boundary

- Current PATH CLI `0.144.3` and Desktop `26.721.31836+5828` completed real
  model turns against an isolated Pack-only parent. The parent and native child
  then continued independently with valid JSONL and passing `go test ./...`.
- The 256 MiB managed FSKit sample passed after loose retirement with cold and
  warm mounted/native ratios of `3.009` and `1.024`; aggregate service RSS was
  `169,088 KiB`, below the `256 MiB` gate.
- Go daemon, supervisor, Host wrapper, and FSKit extension termination each
  recovered automatically with unchanged complete SHA-256 values.
- Full production promotion still requires the incident-free observation
  period and a deliberately controlled in-flight host power-interruption test.

## [0.3.0-beta.1] - 2026-07-23

### Added

- Apple-native macOS FSKit frontend backed by a versioned Unix-domain-socket
  protocol and the Go CodexFold daemon.
- Transparent packed-session reads, append deltas, copy-on-write fallback,
  generation journals, namespace refresh, crash recovery, and compatibility
  quarantine.
- Transactional FSKit App, helper, service-definition, and rollback updates.
- Real isolated Codex CLI and Desktop validation for resume, append, tool use,
  fork, archive/unarchive, daemon restart, and host restart.
- Linux FUSE3 service and mount lifecycle validation, plus Windows WinFsp and
  Windows Service compile coverage.
- Release archives and checksums for macOS, Linux, and Windows CLI builds.

### Changed

- The canonical Go module moved from `github.com/jstar0/codexfold` to
  `github.com/samekind/codexfold`. Existing imports must use the new path.
- The filesystem engine remains opt-in and reports `fs-engine-preview`; the
  default CLI build remains safe for storage analysis and recovery workflows.

### Validation Boundary

- macOS build 102 passed the isolated native mount matrix, exact-byte checks,
  five independently restarted performance rounds, bounded-RSS checks, and
  real current-client acceptance.
- This release does not claim production readiness. Native-source retention,
  actual in-flight power-loss testing, the incident-free observation period,
  and remaining platform-specific client gates are still required.
- The FSKit App is source-distributed in this release. The validated local App
  uses an Apple Development identity and is not a generally distributable,
  notarized binary.

## [0.2.1] - 2026-07-18

- Added proof-first removal of archived sessions that are exact contiguous
  subsets of another session, with transactional Codex state updates and
  retained recovery evidence.

## [0.2.0] - 2026-07-18

- Added guarded session-state maintenance and Windows durability follow-up.

## [0.1.0] - 2026-07-18

- Initial local-first scan, fold, exact restore, and object-store release.

[Unreleased]: https://github.com/jstar0/codexfold/compare/v0.6.0-beta.5...HEAD
[0.6.0-beta.5]: https://github.com/jstar0/codexfold/compare/v0.6.0-beta.4...v0.6.0-beta.5
[0.6.0-beta.4]: https://github.com/jstar0/codexfold/compare/v0.6.0-beta.3...v0.6.0-beta.4
[0.6.0-beta.3]: https://github.com/jstar0/codexfold/compare/v0.6.0-beta.2...v0.6.0-beta.3
[0.6.0-beta.2]: https://github.com/jstar0/codexfold/compare/v0.6.0-beta.1...v0.6.0-beta.2
[0.6.0-beta.1]: https://github.com/jstar0/codexfold/compare/v0.5.0-beta.1...v0.6.0-beta.1
[0.5.0-beta.1]: https://github.com/jstar0/codexfold/compare/v0.4.0-beta.4...v0.5.0-beta.1
[0.4.0-beta.4]: https://github.com/jstar0/codexfold/compare/v0.4.0-beta.3...v0.4.0-beta.4
[0.4.0-beta.3]: https://github.com/jstar0/codexfold/compare/v0.4.0-beta.2...v0.4.0-beta.3
[0.4.0-beta.2]: https://github.com/jstar0/codexfold/compare/v0.4.0-beta.1...v0.4.0-beta.2
[0.4.0-beta.1]: https://github.com/jstar0/codexfold/compare/v0.3.0-beta.2...v0.4.0-beta.1
[0.3.0-beta.2]: https://github.com/jstar0/codexfold/compare/v0.3.0-beta.1...v0.3.0-beta.2
[0.3.0-beta.1]: https://github.com/jstar0/codexfold/compare/v0.2.1...v0.3.0-beta.1
[0.2.1]: https://github.com/jstar0/codexfold/releases/tag/v0.2.1
[0.2.0]: https://github.com/jstar0/codexfold/releases/tag/v0.2.0
[0.1.0]: https://github.com/jstar0/codexfold/releases/tag/v0.1.0


