# Platform status

[简体中文](platform-status.zh-CN.md) · [All documentation](README.md)

Every platform is still a preview. This page says what has been tested on each system and what has not. Back up `~/.codex` before you start.

| | What works | How to install |
|---|---|---|
| **Linux** | Folded sessions are read and written in place. Tray icon and window | Download |
| **macOS 26 and later** | Folded sessions are read and written in place. Menu bar and window | [Signed and notarized ZIP](install.md#macos). Install from Terminal |
| **Windows 11** | Folded sessions are read and written in place. Tray icon and window | Download, one file. It is not signed yet, so Windows warns |

**The last write on a full disk in v0.6.0-beta.4**. On December 29, [tests on ext4, NTFS and HFS+](https://github.com/jstar0/codexfold/actions/runs/52519563150) appended 8,200 bytes to a folded file and to a file already unfolded for writing. The disk filled up and the writer was killed before it could record the change. All 106,504 bytes could be read with no space left. Truncating, renaming and removing the file were refused.

[Through FUSE on Linux and WinFsp on Windows](https://github.com/jstar0/codexfold/actions/runs/52520293777), the service was killed with the file open. After a restart, the whole file could be read with zero bytes free. The service allowed writes again on its own once there was room. The tests used generated files on GitHub's machines. The macOS test exercised the code behind the mount. It did not run the App. None of these tests cut the power.

## Linux

**Compressed sessions.** On Ubuntu 26.04, a test on FUSE folded an ordinary file and added the same content compressed with the project's Codex-compatible encoder. Both runs waited over ten minutes and verified that the frame was in the store. [Before the fix](https://github.com/jstar0/codexfold/actions/runs/52786529647/job/163388619904), the second ordinary round removed its marker. After a kill and restart all 269,459 bytes read as zeros. [With the fix](https://github.com/jstar0/codexfold/actions/runs/52786529647/job/163388619275), the marker survived four rounds. The mounted and restored files matched byte for byte. This test did not use Codex itself to compress the file.

**Updates from the previous release.** On December 30, 2026, the [upgrade test](https://github.com/jstar0/codexfold/actions/runs/52691437295) installed the published v0.6.0-beta.3 archive on Ubuntu 22.04, 24.04 arm64 and 26.04. It changed folded files, updated the service to a development build, restarted it after a kill and removed it. The ordinary files matched. This run did not cover a stored Codex-compressed file.

**The release tests, on January 1, 2027**, with the code of v0.6.0-beta.5: [on Ubuntu 26.04](https://github.com/jstar0/codexfold/actions/runs/53095693992), four programs changed 200 generated files for ten minutes while the service was killed 30 times, 20,089 operations in all. Every file was right before and after CodexFold was turned off, and all 189 files that had to be written back at the end came back. On Ubuntu 22.04, 24.04 (arm64) and 26.04 the same tests updated from the published v0.6.0-beta.4.

**Tested on every change**: CI installs the program that a release would ship on Ubuntu 22.04, 24.04 (arm64) and 26.04. It folds files, appends to them, overwrites and truncates them, kills the service and turns CodexFold off, and compares whole files after every step. The real Codex CLI continues its session throughout, with a local program standing in for the model.

**A whole machine, on December 28, 2026**: v0.6.0-beta.3 with generated files in virtual machines with Ubuntu 26.04 (x86-64), once each on ext4, Btrfs and XFS. Whole files were compared after every step, and the real Codex CLI continued its session, with a local program standing in for the model. v0.6.0-beta.2 went through most of the same steps on arm64.

| | Result |
|---|---|
| Updating from v0.6.0-beta.2, with folded files and changes in them | Works, files unchanged, and the changes are folded too |
| Killing the service five times while a program writes | Files can be used again after about 2 seconds. Every write that was confirmed is there |
| Power cut while writing and folding, three times | Every write that was confirmed is there, and no line is broken. The service comes back by itself |
| Less than 5 GB free | Folding does not start, and continues by itself once there is room |
| A completely full disk | Every folded file can be read. A write fails, and what was there is unchanged |
| Killing the service on the full disk | Folded files can still be read. A file whose last writes could not be recorded yet reports an error until there is room, then it is complete |
| Stopping the service, copying `~/.codex` and putting it back | Files unchanged |
| Turning off and removing | Every file is an ordinary file again, unchanged |
| A first setup with the default settings and 103 small files | The first files were folded after 65 minutes, because CodexFold itself has to see a file unchanged for an hour. All were folded one and a half minutes later. Files unchanged |

**The first setup, by hand on December 27, 2026**: an early build of v0.6.0-beta.3, in the same kind of virtual machine, with generated files. The window was clicked through from the download to the finished setup in English, Simplified and Traditional Chinese, in light and dark, with large text, and with and without a tray.

| | Result |
|---|---|
| FUSE3 is missing, or Codex is open | The window says so, and nothing is installed |
| Opening Codex while it is being set up | Everything is undone, files unchanged |
| Killing the setup at 14 different moments | Trying again always completes it, files unchanged |
| The service cannot start, a file is in the way, or the disk is full | Nothing is left behind, files unchanged |
| Turning off afterwards | Ordinary folders, and Codex's settings are as before |

**Killed again and again on December 28, 2026**: v0.6.0-beta.3 on GitHub's machines with Ubuntu 24.04, 11 times on x86-64 and twice on arm64, 8 minutes each. While programs wrote, overwrote, renamed, replaced and deleted generated files, and CodexFold folded them, the service was killed 561 times. Every confirmed write was there, no program hung, and turning off at the end left every file complete. Builds of the day before found several rare faults, which are fixed and listed in the [changelog](../CHANGELOG.md).

**Broken on purpose, on January 2, 2027**, after v0.6.0-beta.5: on GitHub's machines with Ubuntu 22.04, 24.04 (arm64) and 26.04, with the installed service and 300 generated files, CodexFold by itself had to repair a service that hangs. CI does all but the last two again on every change, and keeps the processors busy for a minute. Each was measured once on each system [before](https://github.com/jstar0/codexfold/actions/runs/53258377745) and [after the change](https://github.com/jstar0/codexfold/actions/runs/53262603906).

| | Before | Now |
|---|---|---|
| The service is killed, or the mount is taken away | Back after 2.4 to 2.6 seconds | The same |
| The service hangs: at work, while it starts, or while it folds | Gone for good | Back after 25 to 33 seconds |
| The mount is taken away and the service hangs, both at once | Ubuntu 22.04: gone for good. The others: back after 2.5 seconds | Back after 3 to 29 seconds |
| The service waits for ever while it starts, and the rest of it goes on | | Back after about 33 seconds, and [after 5 minutes with the times of everyday use](https://github.com/jstar0/codexfold/actions/runs/53268331752) |
| The service hangs three times in a row, twice as soon as it starts | | Ended each time, with a longer break after each |
| The service hangs while a program writes to an open file | | Ended later, after 68 to 70 seconds. Every confirmed write is there. The write that waited got an error, and nothing of it is there |
| Every processor is busy for ten minutes | | The service goes on. The slowest answer took 0.2 seconds |
| A disk where everything takes 0.1 seconds longer, and which stands still for 90 seconds again and again, for ten minutes | | The service goes on. The slowest answer took 93 seconds. It also [starts on such a disk](https://github.com/jstar0/codexfold/actions/runs/53268331752), in 46 to 52 seconds |

"Gone for good" means that nothing had changed after a minute. In this test, a service that hangs was noticed after 18 seconds, except in the last two lines. In everyday use that takes three minutes, and ten while a program has a file open. That [was measured as well](https://github.com/jstar0/codexfold/actions/runs/53262603906): with a file open, the service was ended after 11 minutes, with the same result. The hangs were made by stopping the process from outside, and where the service waits for ever, by a pipe that nobody writes to. One that hangs by itself was not tested. Linux may pass on a long write in pieces. What a program was told is right, but the beginning of such a write can be there although the rest failed.

**A mount that does not come up, on January 2, 2027**, on the same systems, once [before and after the change](https://github.com/jstar0/codexfold/actions/runs/53265666452). The service now stays and tries again. Before, it ended and was started again every two seconds, and read the whole store each time. CI does this on every change.

| | Before | Now |
|---|---|---|
| Nobody may mount for a minute | 27 or 28 services one after the other. Back 0.7 to 1.1 seconds after the cause is gone | 2 services. Back after 2.5 to 2.6 seconds |
| A file is where the mount belongs, for 12 seconds | 6 services. Back after 1.1 to 1.7 seconds | 1 service. Back after 3.1 to 3.3 seconds |
| The mount is taken away | Back after 2.3 to 2.5 seconds | Back after 1.3 seconds |

`fuse3` was also [removed for about a minute](https://github.com/jstar0/codexfold/actions/runs/53290172635) and installed again, on Ubuntu 22.04 and 26.04. The mount was back as soon as the package was. The window says after ten seconds that the package is missing; that was tested with made-up answers of the service.

**Fedora 45 and Arch Linux, on January 2, 2027**, after v0.6.0-beta.5: each in a virtual machine of its own with Btrfs, four times ([1](https://github.com/jstar0/codexfold/actions/runs/53291379899), [2](https://github.com/jstar0/codexfold/actions/runs/53294125635), [3](https://github.com/jstar0/codexfold/actions/runs/53295961966), [4](https://github.com/jstar0/codexfold/actions/runs/53301721456)), with 300 generated files. Fedora had SELinux on, as it comes. One thing had to be changed for Fedora: deleted and replaced sessions were never cleared away, because CodexFold took the label that SELinux gives to every file for data that somebody had added. With many of them, it could not be turned off either.

| | Result |
|---|---|
| Installing, and the real Codex CLI going on with its session, with a local program standing in for the model | Works |
| Turning on and folding everything | Works, files unchanged |
| Restarting right after writing to folded files | The service starts by itself at sign-in, files unchanged |
| Updating from v0.6.0-beta.5 | Works, files unchanged |
| Killing the service, 12 times on each | Files can be used again after 2.4 to 3.0 seconds |
| Power cut while writing, 12 times on each | Every write that was confirmed is there, and no file is damaged |
| [Ten minutes](https://github.com/jstar0/codexfold/actions/runs/53306837794) in which four programs write, replace and delete, with 30 kills on Fedora and 29 on Arch | Files unchanged, also after turning off. Clearing away replaced and deleted sessions was not done after 15 minutes: one or two every two seconds, with nearly half of a processor core |
| Turning off and removing, then restarting | Every file is an ordinary file again, unchanged. Nothing of CodexFold runs |
| What SELinux on Fedora refused | Nothing. Resetting the labels of the files with `restorecon` changes nothing either |

Arch does not come with `fuse3`; `setup status` says so. Somebody whom an administrator has confined with SELinux (`staff_u` or `user_u`, which is not how Fedora comes) may not start services of their own, so CodexFold cannot be turned on there. The setup says so, and every file stays as it was.

**A disk that is really full, on January 2, 2027**, after v0.6.0-beta.5: [on GitHub's machines](https://github.com/jstar0/codexfold/actions/runs/53297816238) with Ubuntu 22.04 and 26.04, twice each, on a volume of its own with 200 generated files. Another program took every byte that became free, while four programs went on appending, overwriting, replacing, truncating and deleting. Times in which CodexFold waits before it folds were shortened.

| | Result |
|---|---|
| Three minutes without any room | What did not fit was refused. Everything that programs were told is written was there, and every file could be read |
| Killing the service 13 or 14 times and stopping it once, still without room | Back after 0.2 to 2.3 seconds. Every file opens at once and is complete. [Before](https://github.com/jstar0/codexfold/actions/runs/53294011569), no folded file could be opened after the 7th kill |
| Room again | Everything is folded after 10 to 12 seconds, by itself |
| One more minute of changes with kills, then checking the store and turning off | Files unchanged |

**The tray icon and window**: CI opens the real window on Ubuntu 22.04 and 26.04, and installs and removes the app. It was also used by hand on Ubuntu 26.04 with GNOME, in light and dark, with large text, in English and Chinese.

**KDE, on January 2, 2027**, after v0.6.0-beta.5: on Fedora 45 with KDE Plasma 6.8 on Wayland, in a virtual machine with 300 generated files, by [a program that presses the keys, moves the mouse and takes pictures](https://github.com/jstar0/codexfold/actions/runs/53302355121). The window opens and turns CodexFold on. The tray icon appears, a click opens the window, and the right button opens the menu. It can be seen on light and dark panels and [changes with them](https://github.com/jstar0/codexfold/actions/runs/53300323213). After a restart it is there again by itself. Removing the app leaves nothing of it. Without WebKitGTK, which Fedora with KDE does not have, a notification says what to install. Until CodexFold is turned on, the window has the general icon of Wayland in its title bar.

**Not tested**: everyday use over a long time, desktops other than GNOME and KDE, KDE on X11, a power cut on a physical machine, the Codex desktop app and editor extensions, and distributions other than Ubuntu, Debian, Fedora and Arch.

## macOS

**The signed Mac download (build 127)**. On January 1, 2027, [four fresh GitHub runners](https://github.com/jstar0/codexfold/actions/runs/53157124327) installed the published ZIP on macOS 26.7.3 and 27.0.1. Each checked the checksum, signature and notarization ticket, installed the app and service, activated the mount, read and appended to a generated file, then quit the menu bar app, restored the folder and compared the bytes. One run per OS used the defaults. The other shortened the idle time and checked that the file had folded before the append. All four passed. These were Apple silicon runners with System Integrity Protection disabled.

[One earlier install on macOS 26](https://github.com/jstar0/codexfold/actions/runs/53156791650/job/164608094880) timed out waiting for the mount. On January 2, 2027 the same happened [on two more new machines](https://github.com/jstar0/codexfold/actions/runs/53281252575). macOS refused the extension as not allowed: v0.6.0-beta.5 wrote it into the list of macOS itself, and the running system does not read that list again. Later versions ask you to turn it on and wait. With v0.6.0-beta.5, open the App once and turn the extension on before you install. If installation fails, leave the session folders as they are and [check the service](troubleshooting.md) before activating. To stop the service, [quit the menu bar app first](turn-off.md#turn-it-off). Otherwise macOS may relaunch it during shutdown.

**Tested**: the maintainer uses CodexFold every day on a Mac with 2,765 sessions in it, with both the Codex desktop app and the CLI. It has been through restarts, crashes and many updates. For the speed, see [Speed and overhead](performance.md). That Mac runs macOS 27.

**Tested on every change, on macOS 26 and 27**: CI builds the App without the signature of a paid developer, mounts it and writes, overwrites, truncates, renames, deletes and lists files through it, also while another program has them open.

**Killed again and again on December 28, 2026**, on GitHub's machines with macOS 26 and 27 and an App without a paid signature: in six rounds of 8 minutes the service was killed 243 times while programs wrote, overwrote, renamed, replaced and deleted generated files and CodexFold folded them, most often within milliseconds of a change being asked for. Every confirmed change was there, no program hung, and turning off left every file complete. The service was also kept away for 15 seconds in the middle of 22 operations on each system. Deleting, replacing and shortening a file waited for it and were then made. All others ended with an error after ten seconds and changed nothing.

**The release tests, on January 1, 2027**, with the code of v0.6.0-beta.5 and an App without a paid signature: [on macOS 26 and 27](https://github.com/jstar0/codexfold/actions/runs/53095693992), four programs changed 200 generated files for ten minutes while the service was killed 29 times on each system, 23,431 operations in all. After that the service still had about 600 old copies of replaced files to clear, with folding every two seconds instead of every five minutes. It used about half a processor core for it and had cleared about half of them when the measurement ended after 15 minutes. Every file was right before and after CodexFold was turned off. Installing, updating and removing the App were not part of it.

**Broken on purpose, on January 1, 2027**, after v0.6.0-beta.5: on GitHub's machines with macOS 26 and 27 and an App without a paid signature, CodexFold had to repair a mount by itself. CI does this again on every change. Each time was measured [once on each system before](https://github.com/jstar0/codexfold/actions/runs/53155598798) and [once after the change](https://github.com/jstar0/codexfold/actions/runs/53157077526).

| | Before | Now |
|---|---|---|
| The mount is taken away, or its extension is killed | Back after 0.4 to 6.2 seconds | The same |
| macOS has another copy of the App whose extension it cannot start | macOS 27: gone for good. macOS 26: back after 4.2 seconds | Back after 2.4 and 2.9 seconds |
| The App is no longer registered | Gone for good | Back after 11.3 seconds |
| The service hangs | Gone for good | Back after 35 seconds |
| The extension hangs | Gone for good | Back after 50 and 55 seconds |
| The service hangs, a copy is there, the App is not registered and the mount is taken away, all at once | Gone for good | Back after 24 and 28 seconds |
| The extension hangs while a program has a file open | | The mount stays as it is, and everything written is there when the extension goes on |

"Gone for good" means that nothing had changed after a minute. In this test, a part that hangs was noticed after 18 seconds. In everyday use that takes three minutes, and a hanging extension about six.

**The way out on macOS, on January 1, 2027**, on the same machines, with 145 generated files that had been folded and partly changed. `fs restore-all --apply` had to write all of them back without the mount, and every file was the same afterwards. The App [had lost its extension, so that nothing could be mounted](https://github.com/jstar0/codexfold/actions/runs/53161468934): 105 and 116 seconds while the service was running, 17 and 21 seconds after it was stopped. Killed 4 and 5 times, it went on where it was. [The mount was there, but its extension hung](https://github.com/jstar0/codexfold/actions/runs/53164618635): 104 and 107 seconds. Not tested: an App with a paid signature, and updating CodexFold while the mount hangs.

**Without the extension, on January 2, 2027**, on the same kind of machines with macOS 26 and 27. macOS could not start the extension, and CodexFold mounted the sessions through the NFS client of macOS instead, which it only does when nothing else helped:

- **There and back** ([run](https://github.com/jstar0/codexfold/actions/runs/53258813612)): sessions could be used again after 70 seconds on macOS 26, of which 60 are for trying everything else first. Once the extension worked again, it was noticed on the next try, and CodexFold went back to it when no program had a file open.
- **An extension that starts but never answers again** ([run](https://github.com/jstar0/codexfold/actions/runs/53286057289)): the test froze every new one, and a mount counted as silent after 18 seconds. In everyday use that takes three minutes, and everything longer. Sessions could be used again after 94 seconds on macOS 27 and 215 on macOS 26, and about a minute after the freezing ended CodexFold was back with the extension.
- **In daily use** ([same run](https://github.com/jstar0/codexfold/actions/runs/53258813612)): a killed service was replaced within 40 seconds, an update took 0.5 to 3.1 seconds without a new mount, and turning off left all 146 generated files complete.
- **A full disk** ([run](https://github.com/jstar0/codexfold/actions/runs/53262543546)): programs were told at once, what was confirmed was there, and everything could still be read.
- **No service comes back** ([run](https://github.com/jstar0/codexfold/actions/runs/53258461934)): programs got an error instead of waiting for ever.
- **Killed 27 times in ten minutes on each system** ([run](https://github.com/jstar0/codexfold/actions/runs/53266364063)) while four programs made 12,588 and 12,660 changes to generated files: no program hung.
- **The real Codex CLI 0.177.3** went on with sessions, also with compressed ones. It cannot compress old sessions during that time, and leaves them as they are.

Not tested: a question or message that macOS itself may show about a network volume, sleep and waking up, switching the Mac off while the service is gone, and an App with a paid signature.

**Compressed sessions, on December 30, 2026**, on the same kind of machines: the real Codex CLI 0.177.3 compressed a session itself, with a local program standing in for the model, and CodexFold stored the file about ten minutes later. Folding ran every two seconds instead of every five minutes. [Before the fix](https://github.com/jstar0/codexfold/actions/runs/52784406390), the stored file was folded a second time within seconds and its content was gone. [With the fix](https://github.com/jstar0/codexfold/actions/runs/52784367543), the file was still the same 90 seconds later, and Codex went on with the session. The service was not killed or restarted in this test.

**Known limit**: if CodexFold is killed while a program makes a file or a folder, the program can be told that it exists already although its own request made it. The new file stays, empty. CodexFold cannot tell the two cases apart then, and does not touch a file that may be somebody else's.

**Listed in the sidebar on macOS 26**: the Finder shows CodexFold among the locations, with a button to eject it, because macOS 26 ignores the option against that. When it is ejected, CodexFold mounts it again within seconds. There is no disk on the desktop, and on macOS 27 none in the sidebar either.

**Known limit on macOS 26**: do not change files in `fold-native` by hand. macOS 26 cannot be told about it, so programs may go on seeing the old content, at the latest until the Mac is restarted. Everything that goes through CodexFold is not affected. macOS 27 notices such changes, if the App has the signature of a paid Apple developer account.

**Not tested**: everyday use on macOS 26, a clean install with System Integrity Protection enabled, an upgrade to this signed ZIP, the complete set of failure tests with the latest version, turning off and removing the whole App, and Macs with Intel chips.

## Windows

**Updates and restoration during development of v0.6.0-beta.4.** On Windows Server, [an upgrade test](https://github.com/jstar0/codexfold/actions/runs/52789376501/job/163398339194) installed the published v0.6.0-beta.3 setup, folded four files, appended to one and overwrote part of an archive. The files matched after updating to a v0.6.0-beta.4 candidate and again after removal. In a separate [1,000-file test](https://github.com/jstar0/codexfold/actions/runs/52685683245/job/163050114472), one restore took about 45 minutes. All 1,000 ordinary files and their directory listings matched. Seven temporary differences between a file record and its checkpoint were observed between the two writes. All seven agreed on a second read.

**The release tests, on January 1, 2027**, with the code of v0.6.0-beta.5: [on Windows Server](https://github.com/jstar0/codexfold/actions/runs/53095693992), four programs changed 200 generated files for ten minutes while the service was killed 29 times, 17,451 operations in all. Every file was right before and after CodexFold was turned off, and all 192 files that were folded at the end came back. The same tests updated from the published v0.6.0-beta.4.

**Tested by hand from December 25 to 28, 2026**: one x86-64 machine with Windows 11 Pro, NTFS, WinFsp 2.2 and Codex CLI 0.179, with generated files. A local program stood in for the model. Whole files were compared after every step.

| | Result |
|---|---|
| Installing, folding, appending, overwriting, truncating, killing the service and turning off, with the real Codex CLI | Works, files unchanged |
| Installing while the WinFsp setting is off, allowing it when Windows asks, and turning off | The setting is on in between and is put back, files unchanged |
| The setup of v0.6.0-beta.3 on December 28, built before the last two changes: installing and turning on in the window, folding, appending, overwriting, truncating, a full disk, and removing | Works, files unchanged, nothing is left |
| Updating that setup to one built before the last change, with folded files, killing the service, and removing | Works, files unchanged, nothing is left |
| Killing the service 6 times in a few minutes, while all files are read without a break and new ones are folded | It comes back by itself every time, files unchanged. Each time in a row it waits longer before it starts again, up to a minute |
| Updating a setup from before the last changes to the start of the service, with folded files | Works, files unchanged |
| The setup: installing, folding, writing, killing the service, updating and removing, with WinFsp there before | Works, files unchanged. Nothing is left except `fold-fs`, which holds two links, and WinFsp and Codex's settings are as before |
| Going by hand from the setup to the window and turning CodexFold on there | Works, files unchanged |
| Saying no when Windows asks for permission, while installing and while removing | Nothing changes, and the setup offers to try again. Saying yes then works |
| A full disk with the setup: writing, killing the service, and trying to remove | Files unchanged. Removing is refused, CodexFold stays on, and everything works once there is room |
| Installing with the setup and restarting the computer right after writing, twice | The service starts by itself at sign-in, files unchanged. Removing afterwards leaves nothing |
| Removing with the setup while Codex is open | Refused, files unchanged, and CodexFold goes on working |
| Removing by hand while a session is only in the store or its record is damaged | The setup names them and asks. Cancel changes nothing. After agreeing they are deleted, CodexFold is removed, and all other files are unchanged. A removal without a window refuses |
| Installing again right after removing, 4 times | The installation waits until the removal is done, files unchanged |
| Archiving, unarchiving, forking, renaming, continuing and deleting folded sessions through the app server of Codex, which the desktop app and editor extensions use | Works as with an ordinary file |
| Continuing sessions that Codex had compressed itself, before and after CodexFold was turned on | Works, everything from before is unchanged |
| Writing, reading, renaming and deleting at random without a break, while the service is killed or stopped 206 times at random moments, 9 hours in five runs, the last hour with v0.6.0-beta.3 as built before its last two changes | Every file is the same as its copy. Two kills left something behind that later kept CodexFold from being turned off; both were fixed before the last two runs |
| Killing the service while many deleted sessions wait to be cleared | Before the last change, files stayed away for more than 4 minutes at worst. Now they can be read again after 2.7 to 8.7 seconds with 30 waiting, files unchanged, and no deleted one comes back |
| Turning off when nothing can be mounted | On Ubuntu 22.04, Ubuntu 26.04 and Windows Server 2025, with the installed service: no access to `/dev/fuse`, or WinFsp removed. With the service killed or stopped, `restore-all` killed again and again, and too little room on the disk, all 294 files were ordinary and the same afterwards. A write-back that is itself killed can leave a `.materialize-*.tmp` next to the file |
| Turning off while the service hangs | [On the same systems](https://github.com/jstar0/codexfold/actions/runs/53249971603), with the service suspended before `restore-all`, in the middle of it, while a program had a file open, and on Linux also without a mount: all 294 files were ordinary and the same afterwards, including what the program had written before. The program got an error. Uninstalling on Windows works as well |
| Killing the program that keeps the mount running | The mount comes back by itself, within a minute |
| Killing the service while it reads its own mount, 36 times | The mount is gone each time |
| Updating with `fs service update-binary` and with `fs service install --binary-source` | Works, both programs are replaced, files unchanged |
| Updating while Codex runs | Refused, nothing changed |
| Updating to a program that does not work | The old one is put back, files unchanged |
| Less than 5 GB free | Folding does not start, and continues by itself once there is room |
| A completely full disk | Every folded file can be read. A write fails, and what was there is unchanged. Turning off is refused, and nothing changes |
| Deleting folded files on a completely full disk, with four programs that go on writing, for three minutes, on January 2, 2027 | [Before](https://github.com/jstar0/codexfold/actions/runs/53290076579), the first deletion seemed to work and the file stayed. [Now](https://github.com/jstar0/codexfold/actions/runs/53291966070), 980 deletions were refused for want of space, and the 165 files that programs were told are deleted were gone |
| Killing the service 11 or 12 times and stopping it once on that disk, twice on Windows Server 2025, on January 2, 2027 | [Before](https://github.com/jstar0/codexfold/actions/runs/53291966070), the service did not start any more. [Now](https://github.com/jstar0/codexfold/actions/runs/53297816238) every file opens and is complete, and once there is room everything is folded after 33 to 40 seconds. In both runs Windows once refused the mount until 1 MB was free, see the known limits |
| Killing or restarting the service on the full disk | Folded files can still be read. A file whose last writes could not be recorded yet is listed and reports an error, for a few seconds or until there is room, then it is complete |
| Restarting the computer right after writing to folded files, once | The service starts by itself at sign-in, files unchanged. Turning off afterwards works |
| Turning off right after folding, in 22 new homes | Works at the first try, files unchanged |
| The service hangs | `fs service status` says so after 4 seconds. Stopping it, or ending its task, takes the mount away too |
| Signing in after turning off, simulated by running the task, with `fold-store` already deleted | The task and `.codexfold` are gone |

Opening a folded session and reading its first 4 KB took about 0.5 ms, against 0.03 ms for an ordinary file. Reading all of a 50 MB one took 350 ms the first time and 36 ms after that, against 17 ms. On the Windows Server of the CI, opening a folded session took 5.3 ms, and 12.9 ms with the real-time protection of Microsoft Defender on. An ordinary file took 0.6 ms both times. Folding a file took about a second, with 100 folded files as with 3,000, and writing one back 0.9 seconds.

| Folded sessions | After sign-in, readable after | Idle, share of one core | Memory |
|---|---|---|---|
| 1,000 | 3.2 s | 0.15% median, 0.6% on average | 46 to 62 MB |
| 3,000 | 4.7 to 5.4 s, 7 s next to another test | 2.5% median, 5.9% on average | 80 to 113 MB |

Idle means the default settings and 40 minutes in which nothing changed, while another test ran on the computer. The average leaves out one check that runs only once, 15 minutes after each start, and takes about 15 seconds of processor time with 1,000 sessions. With it, the first 40 minutes average 1.3%. The numbers for 3,000 sessions include it. After 1,500 sessions had been folded in one go, removing the originals took 6 to 7 minutes at about 80% of one core.

**Killed again and again on December 28, 2026**: the final code of v0.6.0-beta.3 on GitHub's machines with Windows Server, three runs of 25 minutes and one of 3. While programs wrote, overwrote, replaced and deleted generated files, and CodexFold folded them, the service was killed 168 times. Files could be read again after 5.1 seconds at most, every confirmed write was there, no program hung, and turning off at the end left every file complete.

**Killed while files are deleted, on December 31, 2026**: the code for v0.6.0-beta.5 on [nine of GitHub's machines with Windows Server](https://github.com/jstar0/codexfold/actions/runs/53029727366), 45 minutes each. Sixteen threads created and deleted files while the service was killed 5,287 times, every 2 to 6 seconds. It ended every time, after 5 seconds at most, and all 200 files on each machine were right at the end. Without the change it stayed behind at the 107th stop.

**Broken on purpose, on January 2, 2027**, after v0.6.0-beta.5: on GitHub's machines with Windows Server 2025, the installed service with 300 generated files went through nearly the same test as on [Linux](#linux), [before](https://github.com/jstar0/codexfold/actions/runs/53263574012) and [after the change](https://github.com/jstar0/codexfold/actions/runs/53268659174). CI does all but the last two again on every change, and keeps the processors busy for a minute.

| | Before | Now |
|---|---|---|
| The service is killed | Back after 3.5 seconds | The same |
| The service hangs: at work, while it starts, or while it folds | Gone for good | Back after 27 to 34 seconds |
| The service waits for ever while it starts, and the rest of it goes on | | Back after about 34 seconds, and [after 5 minutes with the times of everyday use](https://github.com/jstar0/codexfold/actions/runs/53269675560) |
| The program that keeps the mount running is killed | Back within a minute, when the Task Scheduler looks | The same |
| The service hangs three times in a row, twice as soon as it starts | | Ended each time, with a longer break after each |
| The service hangs while a program writes to an open file | | Ended later, after about 70 seconds. Every confirmed write is there. The write that waited got an error, and nothing of it is there. In [another run](https://github.com/jstar0/codexfold/actions/runs/53261349991) one of 870 KB was there in full, although the program got an error |
| Every processor is busy for ten minutes | | The service goes on. The slowest answer took 9.7 seconds |
| Sixteen programs write as much as the disk takes, for ten minutes | | The service goes on. The slowest answer took 7.9 seconds |

A service that hangs was noticed after 18 seconds in this test, except in the last two lines. In everyday use that takes three minutes, and ten while a program has a file open. With a file open and the times of everyday use, the service was ended after 11 minutes, with the same result. The hangs were made by stopping the process from outside, and where the service waits for ever, by a pipe that nobody writes to. One that hangs by itself was not tested. A disk that stands still was only tested on Linux.

The service also stays when the mount does not come up. With a file where the mount belongs, [for 12 seconds](https://github.com/jstar0/codexfold/actions/runs/53265666452), there was 1 service instead of 3, and the mount was back 3.7 seconds after the file was gone instead of 4.6. When a mount that was up is taken away, the service ends and the next one mounts: [back after 3.6 seconds](https://github.com/jstar0/codexfold/actions/runs/53284051480).

When WinFsp is removed and [installed again](https://github.com/jstar0/codexfold/actions/runs/53290172635) while the service goes on trying, the mount is back after 7 seconds. Before, it took 251.

**Tested on every change**: CI installs CodexFold with the setup on a Windows Server that has no WinFsp, turns it on by command, folds, updates and removes it, and does it again on one that has WinFsp and next to a made-up task of another user. It also runs the real Codex CLI through the same steps as on Linux, and opens the tray program on Windows 11 and Windows Server 2025.

On Windows Server, a [test with a missing object](https://github.com/jstar0/codexfold/actions/runs/52568120411/job/162652727619) used a generated file folded by the service. A development build of v0.6.0-beta.4 restored the verified original and later writes, including after a retry. A short, changed or missing original stopped restoration. A file already at the same path before the mount was left in place along with the managed copy.

**The tray icon and window**: the pages, buttons and menus were used on the same machine, in light and dark, at 100, 125 and 150%, in English, Simplified and Traditional Chinese. A notification about a failure has not been seen there yet.

**Known limits**

- In v0.6.0-beta.3, if the service is killed on a completely full disk right after a write, the file that was written last may not open until there is room. It stays in the list and nothing can take its place. From v0.6.0-beta.4 the service can open it read-only while it waits to record the write. If the service cannot verify the file or a removal is in progress, it still stops.
- Windows keeps a list of the mounts on each disk and only takes one out when the service ends in an orderly way. If the service was killed several times and the disk is completely full, the list cannot grow, and Windows refuses the next mount. The sessions then cannot be opened until there is a little room; CodexFold mounts by itself again at that moment. Nothing is lost.
- If the service is killed within the few milliseconds in which it deletes a file, the program that deleted it hears that it worked, but the whole file is there again afterwards. Windows gives a filesystem no way to report that. Nothing is lost.
- Up to v0.6.0-beta.4, the folder with the sessions can freeze when another program deletes many files in it at the same moment. With up to four processors, four files are enough. It stays silent until the service is ended. For [the same reason](https://github.com/jstar0/codexfold/issues/78#issuecomment-8262381728) a service that was ended by force could stay behind and keep the next one from starting. Installed normally, it was gone within a second in the tests. From v0.6.0-beta.5 neither happens any more.
- From v0.6.0-beta.5, the time of a file or folder that a program holds open may be older than its last change when another program asks for it by path. Sizes and folder listings are right at once, and the time is right after closing.
- Sessions that Codex has already compressed itself stay as they are. On Linux and macOS they are folded too.
- Some antivirus programs ask before they let an unsigned program run. The setup cannot do anything about it.

**Two accounts on one computer**. On December 29, 2026, [two runs on Windows Server 2025](https://github.com/jstar0/codexfold/actions/runs/52527818703) installed the published v0.6.0-beta.3 setup in two accounts. WinFsp was already installed. Each account folded four generated files with the same names and different contents. Both wrote with both mounts active. In either order of removal the remaining account could still append and read. After both removals all eight ordinary files and both configurations matched. WinFsp stayed installed.

The first account used the normal service. The second had a separate Windows profile but no second desktop sign-in. [Its sign-in task did not start](https://github.com/jstar0/codexfold/actions/runs/52527400518/job/162511857667), so the test started its mount directly and restored its files before uninstalling.

**Still untested** are two signed-in desktops with both services starting at sign-in, removing a shared WinFsp installed by the setup with two real accounts, a power cut, everyday use over a long time, the Codex desktop app and editor extensions themselves, Windows 10, and arm64 beyond opening the window. The numbers above, except those of the CI, were measured with another antivirus program running. The race detector has not run on Windows.

The first preview with a mount ended with v0.5.0-beta.1 and has been removed. This one shares its folding, formats and settings with the other systems. How it differs is in [The mount on Windows](dev/windows.md).

Would you like to close one of these gaps? Start [here](../platform/README.md).
