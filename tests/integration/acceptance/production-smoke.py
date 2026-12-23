"""Opt-in smoke checks against an explicitly selected RegiMux deployment."""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import subprocess
import tempfile
import time
from collections.abc import Callable
from concurrent.futures import ThreadPoolExecutor, as_completed
from dataclasses import asdict, dataclass
from pathlib import Path
from typing import cast
from urllib.parse import urlsplit


SHA256 = re.compile(r"[a-fA-F0-9]{64}")
GO_MODULE = "github.com/google/uuid@v1.6.0"
SMALL_IMAGE = "library/busybox:1.36.1"
LARGE_IMAGE = "library/golang:1.24.2-bookworm"
GRADLE_VERSION = "8.7"
# https://gradle.org/release-checksums/ lists this digest for the 8.7 binary ZIP.
GRADLE_SHA256 = "544c35d6bd849ae8a5ed0bcea39ba677dc40f49df7d1835561582da2009b961d"


@dataclass(frozen=True)
class HttpTiming:
    asset: str
    ttfb_seconds: float
    total_seconds: float


@dataclass(frozen=True)
class CheckOutput:
    detail: str
    http: tuple[HttpTiming, ...] = ()


@dataclass(frozen=True)
class Result:
    check: str
    status: str
    seconds: float
    detail: str
    http: tuple[HttpTiming, ...]


def command(
    args: list[str],
    deadline: float,
    *,
    cwd: Path | None = None,
    env: dict[str, str] | None = None,
) -> str:
    remaining = deadline - time.monotonic()
    if remaining <= 0:
        raise TimeoutError("check deadline exceeded")
    completed = subprocess.run(
        args, cwd=cwd, env=env, timeout=remaining,
        capture_output=True, encoding="utf-8", errors="replace",
    )
    if completed.returncode:
        detail = (completed.stderr.strip() or completed.stdout.strip())[-1500:]
        raise RuntimeError(f"{args[0]} exited {completed.returncode}: {detail}")
    return completed.stdout


def download(url: str, destination: Path, deadline: float) -> HttpTiming:
    protocols = "=https" if url.startswith("https:") else "=http,https"
    metrics = command(
        [
            "curl", "--disable", "--fail", "--silent", "--show-error", "--location",
            "--globoff", "--proto", protocols, "--proto-redir", protocols,
            "--output", str(destination), "--write-out",
            "%{http_code} %{time_starttransfer} %{time_total}", url,
        ],
        deadline,
    )
    status, ttfb, total = metrics.split()
    if status != "200":
        raise RuntimeError(f"expected HTTP 200 for {url}, got {status!r}")
    return HttpTiming(destination.name, float(ttfb), float(total))


def verify_archive(archive: Path, expected: str, deadline: float) -> str:
    digest = hashlib.sha256()
    with archive.open("rb") as stream:
        while chunk := stream.read(1024 * 1024):
            if time.monotonic() >= deadline:
                raise TimeoutError("archive verification deadline exceeded")
            digest.update(chunk)
    actual = digest.hexdigest()
    if actual != expected.lower():
        raise ValueError(f"{archive.name}: expected SHA-256 {expected}, got {actual}")
    return f"{archive.name}, {archive.stat().st_size:,} bytes, sha256={actual}"


def docker_pull(registry: str, alias: str, image: str, platform: str, deadline: float) -> CheckOutput:
    target = "/".join(part for part in (registry, alias, image) if part)
    command(["docker", "pull", "--platform", platform, target], deadline)
    return CheckOutput(f"{target} ({platform})")


def go_download(proxy: str, module: str, deadline: float) -> CheckOutput:
    with tempfile.TemporaryDirectory(prefix="regimux-smoke-go-") as directory:
        work = Path(directory)
        env = {
            **os.environ,
            "GO111MODULE": "on",
            "GOENV": "off",
            "GOFLAGS": "",
            "GOINSECURE": "",
            "GOMODCACHE": str(work / "modcache"),
            "GONOPROXY": "none",
            "GONOSUMDB": "none",
            "GOPATH": str(work / "gopath"),
            "GOPRIVATE": "",
            "GOPROXY": proxy,
            "GOSUMDB": "sum.golang.org",
            "GOTOOLCHAIN": "local",
            "GOWORK": "off",
        }
        output = command(["go", "mod", "download", "-json", module], deadline, cwd=work, env=env)
        decoded: object = json.loads(output)
        if not isinstance(decoded, dict):
            raise ValueError(f"go mod download returned unexpected metadata for {module}")
        metadata = cast(dict[str, object], decoded)
        name, version = module.split("@")
        if metadata.get("Error") or (metadata.get("Path"), metadata.get("Version")) != (name, version):
            raise ValueError(f"go mod download returned unexpected metadata for {module}")
        hashes: list[str] = []
        for field in ("Sum", "GoModSum"):
            checksum = metadata.get(field)
            if not isinstance(checksum, str) or not re.fullmatch(r"h1:[A-Za-z0-9+/]{43}=", checksum):
                raise ValueError(f"go mod download returned an invalid {field} for {module}")
            hashes.append(f"{field}={checksum}")
        return CheckOutput(f"{module}, sum.golang.org verified, {', '.join(hashes)}")


def gradle_download(root: str, version: str, pinned: str | None, deadline: float) -> CheckOutput:
    filename = f"gradle-{version}-bin.zip"
    with tempfile.TemporaryDirectory(prefix="regimux-smoke-gradle-") as directory:
        work = Path(directory)
        checksum_file = work / f"{filename}.sha256"
        checksum_timing = download(f"{root}/{checksum_file.name}", checksum_file, deadline)
        expected = checksum_file.read_text(encoding="ascii").strip()
        if not SHA256.fullmatch(expected):
            raise ValueError(f"{checksum_file.name}: invalid SHA-256")
        if pinned is not None and expected.lower() != pinned.lower():
            raise ValueError(f"{checksum_file.name}: published SHA-256 differs from pinned SHA-256")
        archive = work / filename
        archive_timing = download(f"{root}/{filename}", archive, deadline)
        return CheckOutput(verify_archive(archive, pinned or expected, deadline), (checksum_timing, archive_timing))


def node_download(root: str, version: str, deadline: float) -> CheckOutput:
    filename = f"node-{version}-linux-x64.tar.xz"
    with tempfile.TemporaryDirectory(prefix="regimux-smoke-node-") as directory:
        work = Path(directory)
        checksum_file = work / "SHASUMS256.txt"
        checksum_timing = download(f"{root}/{version}/{checksum_file.name}", checksum_file, deadline)
        matches: list[str] = []
        for line in checksum_file.read_text(encoding="utf-8").splitlines():
            parts = line.split()
            if len(parts) == 2 and parts[1].removeprefix("*") == filename:
                matches.append(parts[0])
        if len(matches) != 1 or not SHA256.fullmatch(matches[0]):
            raise ValueError(f"SHASUMS256.txt: expected one valid SHA-256 entry for {filename}")
        archive = work / filename
        archive_timing = download(f"{root}/{version}/{filename}", archive, deadline)
        return CheckOutput(verify_archive(archive, matches[0], deadline), (checksum_timing, archive_timing))


def run_check(name: str, check: Callable[[float], CheckOutput], timeout: int) -> Result:
    started = time.monotonic()
    deadline = started + timeout
    status = "PASS"
    try:
        output = check(deadline)
        if time.monotonic() >= deadline:
            raise TimeoutError("check deadline exceeded")
    except (subprocess.TimeoutExpired, TimeoutError):
        status, output = "FAIL", CheckOutput(f"timed out after {timeout}s")
    except (OSError, ValueError, RuntimeError) as error:
        status, output = "FAIL", CheckOutput(str(error))
    return Result(name, status, round(time.monotonic() - started, 3), output.detail, output.http)


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base-url", required=True, help="RegiMux origin, e.g. https://mirror.example")
    parser.add_argument("--container-alias", default="", help="OCI route prefix (default: server default)")
    parser.add_argument("--platform", default="linux/amd64", help="Docker pull platform (default: %(default)s)")
    parser.add_argument("--small-image", default=SMALL_IMAGE, help="Small OCI repository:tag (default: %(default)s)")
    parser.add_argument("--large-image", nargs="?", const=LARGE_IMAGE, help=f"Opt into a second pull (default image: {LARGE_IMAGE})")
    parser.add_argument("--go-alias", default="default", help="Go route alias (default: %(default)s)")
    parser.add_argument("--go-module", default=GO_MODULE, help="Go module@version (default: %(default)s)")
    parser.add_argument("--gradle-alias", default="gradle", help="Gradle dist alias (default: %(default)s)")
    parser.add_argument("--gradle-version", default=GRADLE_VERSION, help="Gradle binary ZIP version (default: %(default)s)")
    parser.add_argument("--gradle-sha256", help="Pinned SHA-256 for the selected ZIP (defaults to the official pin for 8.7)")
    parser.add_argument("--node-alias", default="nodejs", help="Node.js dist alias (default: %(default)s)")
    parser.add_argument("--node-version", default="v20.19.0", help="Node.js Linux x64 archive version (default: %(default)s)")
    parser.add_argument("--jobs", type=int, default=2, choices=range(1, 5), help="Concurrent checks (default: %(default)s)")
    parser.add_argument("--timeout", type=int, default=300, metavar="SECONDS", help="Per-check time budget (default: %(default)ss)")
    parser.add_argument("--report", type=Path, help="Write a JSON report to this path")
    args = parser.parse_args()
    base_url: str = args.base_url
    try:
        origin = urlsplit(base_url)
        port = origin.port
    except ValueError as error:
        parser.error(f"invalid --base-url: {error}")
    if (
        re.search(r"[\s,|?#\\]", base_url)
        or origin.scheme not in {"http", "https"}
        or not origin.hostname
        or origin.username is not None
        or origin.password is not None
        or origin.path not in {"", "/"}
        or port == 0
    ):
        parser.error("--base-url must be an HTTP(S) origin without credentials, path, query or fragment")
    if origin.hostname != "localhost" and "." not in origin.hostname and ":" not in origin.netloc:
        parser.error("--base-url needs a fully qualified hostname or explicit port for Docker routing")
    args.base_url = f"{origin.scheme}://{origin.netloc}"
    args.registry = origin.netloc
    for flag in ("container-alias", "go-alias", "gradle-alias", "node-alias", "gradle-version", "node-version"):
        value = getattr(args, flag.replace("-", "_"))
        if not (flag == "container-alias" and not value) and not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]*", value):
            parser.error(f"invalid --{flag}")
    image_pattern = r"[a-z0-9][a-z0-9._/-]*(?::[\w.-]+|@sha256:[a-fA-F0-9]{64})"
    for image in (args.small_image, args.large_image):
        if image is not None and not re.fullmatch(image_pattern, image, flags=re.ASCII):
            parser.error("image must be a repository with an explicit tag or SHA-256 digest")
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._~/+-]*@v[\w.+-]+", args.go_module, flags=re.ASCII):
        parser.error("--go-module must be a public module with an explicit version")
    if args.gradle_sha256 is not None and not SHA256.fullmatch(args.gradle_sha256):
        parser.error("--gradle-sha256 must contain 64 hexadecimal digits")
    if args.gradle_version == GRADLE_VERSION and args.gradle_sha256 is None:
        args.gradle_sha256 = GRADLE_SHA256
    if not 1 <= args.timeout <= 1800:
        parser.error("--timeout must be between 1 and 1800 seconds")
    return args


def main() -> int:
    args = parse_args()
    base = args.base_url
    large_image = args.large_image
    checks: dict[str, Callable[[float], CheckOutput]] = {
        "docker-small": lambda deadline: docker_pull(
            args.registry, args.container_alias, args.small_image, args.platform, deadline,
        ),
        "go": lambda deadline: go_download(f"{base}/go/{args.go_alias}", args.go_module, deadline),
        "gradle": lambda deadline: gradle_download(
            f"{base}/dist/{args.gradle_alias}", args.gradle_version, args.gradle_sha256, deadline,
        ),
        "nodejs": lambda deadline: node_download(f"{base}/dist/{args.node_alias}", args.node_version, deadline),
    }
    if large_image is not None:
        checks["docker-large"] = lambda deadline: docker_pull(
            args.registry, args.container_alias, large_image, args.platform, deadline,
        )

    print(f"Running {len(checks)} checks against {base} (jobs={args.jobs}, timeout={args.timeout}s)", flush=True)
    started = time.monotonic()
    results: list[Result] = []
    with ThreadPoolExecutor(max_workers=args.jobs) as pool:
        futures = [pool.submit(run_check, name, check, args.timeout) for name, check in checks.items()]
        for future in as_completed(futures):
            result = future.result()
            results.append(result)
            print(f"{result.status} {result.check} ({result.seconds:.3f}s) {result.detail}", flush=True)
            for timing in result.http:
                print(f"  {timing.asset} TTFB {timing.ttfb_seconds:.3f}s, total {timing.total_seconds:.3f}s", flush=True)
    passed = sum(result.status == "PASS" for result in results)
    elapsed = round(time.monotonic() - started, 3)
    print(f"{passed}/{len(results)} checks passed in {elapsed:.3f}s", flush=True)
    if args.report is not None:
        report = {
            "base_url": base, "jobs": args.jobs, "timeout_seconds": args.timeout, "seconds": elapsed,
            "results": [asdict(result) for result in sorted(results, key=lambda result: result.check)],
        }
        try:
            args.report.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
        except OSError as error:
            print(f"FAIL report: {error}", flush=True)
            return 1
    return int(passed != len(results))


if __name__ == "__main__":
    raise SystemExit(main())
