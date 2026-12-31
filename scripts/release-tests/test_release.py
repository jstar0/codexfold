"""Fast tests of the checks that decide whether a release run can pass."""
from contextlib import redirect_stdout
from io import StringIO
from pathlib import Path
import subprocess
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import Mock, patch

import files
import pressure
import report


class Checks(unittest.TestCase):
    def test_sources(self):
        with patch("files.api") as api:
            for bad in ("", "0", "v1/../../other", "main", "34\nother=5", "123; echo"):
                with self.assertRaises(ValueError):
                    files.resolve(bad)
            api.assert_not_called()
            revision = "a" * 40
            api.side_effect = [{"draft": False, "tag_name": "v1.0.1", "published_at": "2026-12-28"}, {"sha": revision}]
            self.assertEqual(files.resolve("1.0.1"), ("v1.0.1", revision, "2026-12-28"))

    def test_require_own_successful_ci(self):
        run = dict(path=".github/workflows/ci.yml", conclusion="success", created_at="2026-12-30",
                   head_repository={"full_name": "owner/project"}, head_sha="b" * 40)
        with patch.dict(files.os.environ, GITHUB_REPOSITORY="owner/project"), patch("files.api") as api:
            api.return_value = run
            self.assertEqual(files.resolve("123"), ("123", run["head_sha"], run["created_at"]))
            for change in (dict(conclusion="failure"), dict(path="another"), dict(head_repository=None),
                           dict(head_repository={"full_name": "other/project"})):
                api.return_value = run | change
                with self.assertRaises(ValueError):
                    files.resolve("123")

    def test_previous_published_release_including_prereleases(self):
        setup = {"name": "codexfold_0.6.0-beta.3_windows_x86_64_setup.exe"}
        old = dict(tag_name="v0.6.0-beta.2", draft=False, published_at="2026-12-26", assets=[])
        current = dict(old, tag_name="v0.6.0-beta.3", prerelease=True, published_at="2026-12-28", assets=[setup])
        with patch("files.api") as api:
            api.return_value = [old, dict(old, draft=True, published_at="2026-12-29"), current,
                                dict(old, tag_name="v1.0.0", published_at="2026-12-31")]
            self.assertEqual(files.previous_release("123", "2026-12-30"), (current["tag_name"], current["tag_name"]))
            self.assertEqual(files.previous_release(current["tag_name"], "2026-12-28"), (old["tag_name"], ""))
            with self.assertRaises(ValueError):
                files.previous_release("123", "2026-12-26")
            with self.assertRaisesRegex(ValueError, "lacks a Windows setup"):
                files.previous_release("123", "2026-12-28")
            api.return_value = [dict(old, tag_name="bad\nsource=tag")]
            with self.assertRaises(ValueError):
                files.previous_release("123", "2026-12-30")

    def test_changed_archive(self):
        with TemporaryDirectory() as tmp:
            package = Path(tmp) / "archive.zip"
            package.write_bytes(b"changed")
            with self.assertRaises(ValueError):
                files.verify(package, "sha256:" + "a" * 64)

    def test_old_setup_needs_one_matching_checksum(self):
        suffix = "windows_x86_64_setup.exe"
        tag = files.FIRST_WINDOWS_SETUP
        name = f"codexfold_{tag[1:]}_{suffix}"
        with TemporaryDirectory() as tmp, patch.dict(files.os.environ, GITHUB_REPOSITORY="owner/project"), \
                patch("files.subprocess.run"):
            directory = Path(tmp)
            (directory / name).write_bytes(b"old setup")
            line = files.hashlib.sha256(b"old setup").hexdigest() + "  " + name + "\n"
            checks = directory / "checksums.txt"
            for text in ("", line * 2, line.replace(name, "other.exe"), "0" * 64 + "  " + name):
                checks.write_text(text)
                with self.assertRaises(ValueError):
                    files.published(tag, suffix, directory)
            checks.write_text(line)
            self.assertEqual(files.published(tag, suffix, directory), directory / name)

    def test_even_a_successful_job_needs_a_complete_result(self):
        data = dict(outcome="success", install="success", previous="v0.6.0-beta.3", kills=1, operations=2, verified=True,
                    cpu=[0] * 5, counts=[8, 0, 0], retained=0, deferred=2)
        self.assertEqual(report.outcome("windows", data, "123"), "success")
        for field in data:
            partial = data.copy()
            del partial[field]
            self.assertNotEqual(report.outcome("windows", partial, "123"), "success")
        self.assertNotEqual(report.outcome("windows", data | {"outcome": "cancelled"}, "123"), "success")
        first = data | {"previous": ""}
        self.assertEqual(report.outcome("windows", first, files.FIRST_WINDOWS_SETUP), "success")
        self.assertNotEqual(report.outcome("windows", first, "123"), "success")
        self.assertNotEqual(report.outcome("ubuntu-22", first, files.FIRST_WINDOWS_SETUP), "success")
        self.assertNotEqual(report.outcome("ubuntu-22", data, data["previous"]), "success")
        for job in report.PRESSURE:
            complete = data | {"previous": ""} if job.startswith("macos-") else data
            self.assertEqual(report.outcome(job, complete, "123"), "success")
            self.assertNotEqual(report.outcome(job, dict(outcome="success", install="success", previous=complete["previous"]), "123"), "success")
        self.assertNotEqual(report.outcome("macos-26", data, "123"), "success")

    def test_only_an_unfinished_session_gets_a_second_pack(self):
        refusal = ("error: verify candidate recovery manifests: refusing pack recovery: managed session discovery "
                   'found {} isolated state issue(s) ({}, session "file-a"): a reason')
        unfinished = refusal.format(1, "incomplete-initial-publication")
        for errors, passes in (([], True), ([unfinished], True), ([unfinished] * 2, False),
                               ([refusal.format(2, "incomplete-initial-publication")], False),
                               ([refusal.format(1, "invalid-state")], False), (["error: another"], False)):
            with self.subTest(errors=errors), redirect_stdout(StringIO()):
                service = pressure.Service(Path("codexfold"), Path("home"))
                service.start, service.stop, service.quiet = Mock(), Mock(), Mock()
                builds = [subprocess.CompletedProcess("pack", 1, "", error) for error in errors]
                builds.append(subprocess.CompletedProcess("pack", 0, "", ""))
                with patch("pressure.subprocess.run", side_effect=builds) as run, \
                        patch("pressure.run", return_value="issues=0"):
                    if passes:
                        service.check_store()
                        self.assertEqual(run.call_count, len(errors) + 1)
                    else:
                        with self.assertRaises(subprocess.CalledProcessError):
                            service.check_store()
                        self.assertEqual(run.call_count, len(errors))
                self.assertEqual(service.quiet.call_count, errors[:1] == [unfinished])

    def test_missing_empty_deleted_and_unexpected_files(self):
        with TemporaryDirectory() as tmp:
            empty, gone = Path(tmp) / "empty.bin", Path(tmp) / "gone.bin"
            expected = {empty: b"", gone: None}
            with self.assertRaises(AssertionError):
                pressure.compare(expected)
            empty.write_bytes(b"")
            pressure.compare(expected)
            gone.write_bytes(b"")
            with self.assertRaises(AssertionError):
                pressure.compare(expected)
            with self.assertRaises(AssertionError):
                pressure.compare({empty: b""})

    def test_synced_append_survives_a_failed_close(self):
        path, old, extra = Path("file"), b"abcd", b"x" * 80
        service = pressure.Service("unused", Path("."))

        def interrupted(data, sync_error=None):
            rng = Mock()
            rng.choice.side_effect = ["append", len(extra)]
            rng.randbytes.return_value = extra
            rng.random.return_value = 0.1
            with patch.object(Path, "open") as stream, patch("pressure.os.fsync", side_effect=sync_error), \
                    patch("pressure.recover_read", return_value=data):
                stream.return_value.__exit__.side_effect = OSError("close failed")
                return pressure.change(rng, service, path, old, {})

        for found in (old, old + extra[:1], old + extra[:-1], None):
            with self.subTest(found=found), self.assertRaisesRegex(AssertionError, "fsync_ns"):
                interrupted(found)
        self.assertEqual(interrupted(old + extra), (old + extra, 1, 0))
        partial = old + extra[:1]
        self.assertEqual(interrupted(partial, OSError("sync failed")), (partial, 1, 0))

    def test_service_warnings_survive_restarts(self):
        service = pressure.Service("unused", Path("."))
        line = "managed session reload deferred; last-known-good sessions remain mounted"
        with redirect_stdout(StringIO()):
            service.show_errors(Mock(stderr=StringIO("10:11:12 managed session retained session=a issue=invalid-state\n"
                                                    + line + "\n")))
            service.show_errors(Mock(stderr=StringIO(line + "\nmanaged session reload recovered\n"
                                                    "native_deferred=9\n")))
        self.assertEqual((service.retained, service.deferred), (1, 2))

    def test_macos_waits_until_the_new_service_answers(self):
        service = pressure.Service("unused", Path("mount"))
        service.mounted = True
        process = Mock(stderr=StringIO(), pid=1)
        process.poll.return_value = None
        away, there = OSError(35, "away"), FileNotFoundError()
        with patch("pressure.MACOS", True), patch("pressure.subprocess.Popen", return_value=process), \
                patch("pressure.sleep"), patch("pressure.os.stat", side_effect=[away, away, there]) as stat, \
                redirect_stdout(StringIO()):
            service.start()
        self.assertEqual(len({call.args[0] for call in stat.call_args_list}), 3)
        self.assertTrue(service.ready.is_set())

    def test_interrupted_truncate(self):
        with TemporaryDirectory() as tmp:
            path = Path(tmp) / "file"
            path.write_bytes(b"abcd")
            service = pressure.Service("unused", Path(tmp))
            service.ready.set()
            rng = Mock()
            rng.choice.return_value, rng.randrange.return_value = "truncate", 2
            with patch("pressure.os.ftruncate", side_effect=PermissionError(13, "cut")):
                self.assertEqual(pressure.change(rng, service, path, b"abcd", {}), (b"abcd", 1, 0))
            with patch("pressure.os.ftruncate"), patch("pressure.WINDOWS", True):
                with self.assertRaisesRegex(AssertionError, "after successful truncate"):
                    pressure.change(rng, service, path, b"abcd", {})
            self.assertEqual(pressure.change(rng, service, path, b"abcd", {}), (b"ab", 0, 0))
            self.assertEqual(path.read_bytes(), b"ab")

    def test_returned_deletion_needs_exact_overlap_and_all_bytes(self):
        path = Path("file")
        rng = Mock()
        rng.choice.return_value = "delete"
        service = pressure.Service("unused", Path("."))

        def returned(kill, data, windows=True):
            service.kill_times = [kill]
            with patch.object(Path, "unlink"), patch("pressure.WINDOWS", windows), \
                    patch("pressure.recover_read", return_value=data), \
                    patch("pressure.perf_counter_ns", side_effect=[10, 20, 30]):
                return pressure.change(rng, service, path, b"abc", {})

        self.assertEqual(returned(15, b"abc"), (b"abc", 0, 1))
        for args in [(10, b"abc"), (20, b"abc"), (9, b"abc"), (21, b"abc"), (15, b"abd"), (15, b"abc", False)]:
            with self.assertRaises(AssertionError):
                returned(*args)


if __name__ == "__main__":
    unittest.main()
