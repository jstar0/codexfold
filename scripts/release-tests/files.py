"""Select one release or CI run and check the files before running them."""
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import zipfile


VERSION = re.compile(r"v[0-9]+\.[0-9]+\.[0-9]+(?:-[a-z]+[.][0-9]+)?")
FIRST_WINDOWS_SETUP = "v0.6.0-beta.3"


def api(path):
    return json.loads(subprocess.check_output(["gh", "api", "repos/" + os.environ["GITHUB_REPOSITORY"] + path]))


def resolve(source):
    if re.fullmatch(r"[1-9][0-9]{0,19}", source):
        run = api("/actions/runs/" + source)
        if (run["path"] != ".github/workflows/ci.yml" or run["conclusion"] != "success"
                or (run["head_repository"] or {}).get("full_name") != os.environ["GITHUB_REPOSITORY"]):
            raise ValueError("Choose a successful CI run from this repository.")
        commit, cutoff = run["head_sha"], run["created_at"]
    elif VERSION.fullmatch(source) or VERSION.fullmatch("v" + source):
        source = "v" + source.lstrip("v")
        release = api("/releases/tags/" + source)
        if release["draft"] or release["tag_name"] != source:
            raise ValueError("Choose a published version.")
        commit = api("/commits/" + source)["sha"]
        cutoff = release["published_at"]
    else:
        raise ValueError("Enter a version such as v0.6.0-beta.3 or the number in a CI run URL.")
    if not re.fullmatch("[0-9a-f]{40}", commit):
        raise ValueError("Expected a commit SHA.")
    return source, commit, cutoff


def previous_release(cutoff):
    # /latest omits prereleases. Use the date of publication, not the
    # creation date of the commit, and never update from a newer version.
    older = [r for r in api("/releases?per_page=100")
             if not r["draft"] and r["published_at"] and r["published_at"] < cutoff]
    if not older:
        raise ValueError("No earlier published release found.")
    previous = max(older, key=lambda r: r["published_at"])
    tag = previous["tag_name"]
    if not VERSION.fullmatch(tag):
        raise ValueError("Unexpected previous release tag.")
    setup = f"codexfold_{tag[1:]}_windows_x86_64_setup.exe"
    return tag, any(a["name"] == setup for a in previous["assets"])


def exactly_one(items, description):
    matches = list(items)
    if len(matches) != 1:
        raise ValueError(f"Expected one {description}, found {len(matches)}.")
    return matches[0]


def verify(path, digest):
    with path.open("rb") as stream:
        actual = hashlib.sha256(stream.read()).hexdigest()
    if digest != "sha256:" + actual:
        raise ValueError(f"Checksum failed for {path.name}.")
    print("SHA256", actual, path.name)


def published(tag, suffix, directory):
    name = f"codexfold_{tag[1:]}_{suffix}"
    subprocess.run(["gh", "release", "download", tag, "--repo", os.environ["GITHUB_REPOSITORY"],
                    "--dir", directory, "--pattern", name, "--pattern", "checksums.txt"], check=True)
    checksums = (directory / "checksums.txt").read_text().splitlines()
    digest = exactly_one((line.split()[0] for line in checksums
                          if re.fullmatch(r"[0-9a-f]{64}\s+" + re.escape(name), line)), name + " checksum")
    verify(directory / name, "sha256:" + digest)
    return directory / name


def from_ci(run, suffix, directory):
    windows = suffix.endswith(".exe")
    name = "windows-setup" if windows else "linux-archives"
    records = api(f"/actions/runs/{run}/artifacts")["artifacts"]
    record = exactly_one((item for item in records if item["name"] == name and not item["expired"]),
                         f"available {name} artifact (try a newer CI run if it expired)")
    archive = directory / (name + ".zip")
    url = f"repos/{os.environ['GITHUB_REPOSITORY']}/actions/artifacts/{record['id']}/zip"
    with archive.open("xb") as out:
        subprocess.run(["gh", "api", url], stdout=out, check=True)
    verify(archive, record["digest"])
    pattern = r"new-setup\.exe" if windows else r"codexfold_[^/\\]+_" + re.escape(suffix)
    with zipfile.ZipFile(archive) as files:
        member = exactly_one((item for item in files.infolist() if re.fullmatch(pattern, item.filename)), suffix)
        path = directory / ("setup.exe" if windows else "archive.tar.gz")
        with files.open(member) as src, path.open("xb") as dest:
            shutil.copyfileobj(src, dest)
        return path


def fetch(source, platform, directory):
    directory.mkdir(parents=True)
    file = published if source.startswith("v") else from_ci
    if platform == "windows":
        installer = file(source, "windows_x86_64_setup.exe", directory)
        if installer.name != "setup.exe":
            installer.rename(directory / "setup.exe")
        return
    package = file(source, platform + ".tar.gz", directory)
    with tarfile.open(package, "r:gz") as files:
        for name in ("codexfold", "codexfold-app"):
            member = exactly_one((item for item in files if item.name == name and item.isfile()), name)
            target = directory / name
            with files.extractfile(member) as src, target.open("xb") as dest:
                shutil.copyfileobj(src, dest)
            target.chmod(0o700)


if __name__ == "__main__":
    source, commit, cutoff = resolve(os.environ["SOURCE"])
    if len(sys.argv) == 1:
        previous, has_setup = previous_release(cutoff)
        if not has_setup and source != FIRST_WINDOWS_SETUP:
            raise ValueError("The previous release lacks a Windows setup.")
        with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as out:
            print("source=" + source, "commit=" + commit, sep="\n", file=out)
            print("linux=" + previous, "windows=" + (previous if has_setup else ""), sep="\n", file=out)
    else:
        if commit != os.environ["COMMIT"]:
            raise ValueError("The requested revision changed during the run.")
        platform, previous = sys.argv[1], os.environ["PREVIOUS"]
        if previous:
            if not VERSION.fullmatch(previous) or previous == source:
                raise ValueError("Expected a separate published version for the update.")
            fetch(previous, platform, Path(".tmp/previous"))
        elif platform != "windows" or source != FIRST_WINDOWS_SETUP:
            raise ValueError("The update needs a previous release.")
        fetch(source, platform, Path(".tmp/release"))
