"""Fast tests of the checks that decide whether a release run can pass."""
from pathlib import Path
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
            api.side_effect = [{"draft": False, "tag_name": "v1.0.1"}, {"sha": revision}]
            self.assertEqual(files.resolve("1.0.1"), ("v1.0.1", revision))

    def test_require_own_successful_ci(self):
        run = dict(path=".github/workflows/ci.yml", conclusion="success",
                   head_repository={"full_name": "owner/project"}, head_sha="b" * 40)
        with patch.dict(files.os.environ, GITHUB_REPOSITORY="owner/project"), patch("files.api") as api:
            api.return_value = run
            self.assertEqual(files.resolve("123"), ("123", run["head_sha"]))
            for change in (dict(conclusion="failure"), dict(path="another"), dict(head_repository=None),
                           dict(head_repository={"full_name": "other/project"})):
                api.return_value = run | change
                with self.assertRaises(ValueError):
                    files.resolve("123")

    def test_changed_archive(self):
        with TemporaryDirectory() as tmp:
            package = Path(tmp) / "archive.zip"
            package.write_bytes(b"changed")
            with self.assertRaises(ValueError):
                files.verify(package, "sha256:" + "a" * 64)

    def test_even_a_successful_job_needs_a_complete_result(self):
        data = dict(outcome="success", install="success", kills=1, operations=2, verified=True,
                    cpu=[0] * 5, counts=[8, 0, 0])
        self.assertEqual(report.outcome("windows", data), "success")
        for field in data:
            partial = data.copy()
            del partial[field]
            self.assertNotEqual(report.outcome("windows", partial), "success")
        self.assertNotEqual(report.outcome("mac", data | {"outcome": "cancelled"}), "success")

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

    @patch("pressure.MAC", False)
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

    @patch("pressure.MAC", False)
    def test_returned_deletion_needs_exact_overlap_and_all_bytes(self):
        path = Path("file")
        rng = Mock()
        rng.choice.return_value = "delete"
        service = pressure.Service("unused", Path("."))

        def returned(kill, data, windows=True):
            service.kill_times = [kill]
            with patch.object(Path, "unlink"), patch("pressure.WINDOWS", windows), \
                    patch("pressure.recover_read", return_value=data), \
                    patch("pressure.monotonic_ns", side_effect=[10, 20, 30]):
                return pressure.change(rng, service, path, b"abc", {})

        self.assertEqual(returned(15, b"abc"), (b"abc", 0, 1))
        for args in [(9, b"abc"), (21, b"abc"), (15, b"abd"), (15, b"abc", False)]:
            with self.assertRaises(AssertionError):
                returned(*args)


if __name__ == "__main__":
    unittest.main()
