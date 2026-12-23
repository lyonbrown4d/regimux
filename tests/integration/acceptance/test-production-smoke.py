"""Local tests for production-smoke.py. HTTP fixtures bind to loopback only."""

from __future__ import annotations

import contextlib
import hashlib
import importlib
import io
import json
import os
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from unittest.mock import patch


smoke = importlib.import_module("production-smoke")
ARTIFACT = b"local smoke fixture"
CHECKSUM = hashlib.sha256(ARTIFACT).hexdigest()
NODE_ARCHIVE = "node-v20.19.0-linux-x64.tar.xz"


class Fixtures(BaseHTTPRequestHandler):
    routes = {
        "/gradle/gradle-8.14.3-bin.zip.sha256": (200, CHECKSUM.encode() + b"\n"),
        "/gradle/gradle-8.14.3-bin.zip": (200, ARTIFACT),
        "/nodejs/v20.19.0/SHASUMS256.txt": (200, f"{CHECKSUM}  {NODE_ARCHIVE}\n".encode()),
        f"/nodejs/v20.19.0/{NODE_ARCHIVE}": (200, ARTIFACT),
        "/partial": (206, ARTIFACT[:5]),
        "/truncated": (200, ARTIFACT[:5]),
    }

    def do_GET(self) -> None:
        status, body = self.routes.get(self.path, (404, b""))
        self.send_response(status)
        size = len(ARTIFACT) if self.path == "/truncated" else len(body)
        self.send_header("Content-Length", str(size))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, format: str, *args: object) -> None:
        pass


@unittest.skipUnless(shutil.which("curl"), "curl required for local HTTP fixtures")
class DistributionTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        server = ThreadingHTTPServer(("127.0.0.1", 0), Fixtures)
        cls.origin = f"http://127.0.0.1:{server.server_port}"
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        cls.addClassCleanup(server.server_close)
        cls.addClassCleanup(thread.join)
        cls.addClassCleanup(server.shutdown)
        proxy_env = patch.dict(os.environ, {"NO_PROXY": "127.0.0.1", "no_proxy": "127.0.0.1"})
        proxy_env.start()
        cls.addClassCleanup(proxy_env.stop)

    def test_gradle_zip_and_checksum(self) -> None:
        deadline = time.monotonic() + 10
        result = smoke.gradle_download(f"{self.origin}/gradle", "8.14.3", CHECKSUM, deadline)
        self.assertIn(CHECKSUM, result.detail)
        self.assertEqual([entry.asset for entry in result.http], [
            "gradle-8.14.3-bin.zip.sha256", "gradle-8.14.3-bin.zip",
        ])
        for entry in result.http:
            self.assertGreaterEqual(entry.ttfb_seconds, 0)
            self.assertGreaterEqual(entry.total_seconds, entry.ttfb_seconds)
        with self.assertRaisesRegex(ValueError, "differs from pinned"):
            smoke.gradle_download(f"{self.origin}/gradle", "8.14.3", "0" * 64, deadline)

    def test_node_archive_and_checksum(self) -> None:
        deadline = time.monotonic() + 10
        root = f"{self.origin}/nodejs"
        result = smoke.node_download(root, "v20.19.0", deadline)
        self.assertIn(CHECKSUM, result.detail)
        self.assertEqual([entry.asset for entry in result.http], ["SHASUMS256.txt", NODE_ARCHIVE])
        with patch.dict(Fixtures.routes, {f"/nodejs/v20.19.0/{NODE_ARCHIVE}": (200, b"wrong bytes")}):
            with self.assertRaisesRegex(ValueError, "expected SHA-256"):
                smoke.node_download(root, "v20.19.0", deadline)

    def test_incomplete_downloads_fail(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            target = Path(directory) / "download"
            deadline = time.monotonic() + 10
            with self.assertRaisesRegex(RuntimeError, "expected HTTP 200"):
                smoke.download(f"{self.origin}/partial", target, deadline)
            with self.assertRaisesRegex(RuntimeError, "curl exited"):
                smoke.download(f"{self.origin}/truncated", target, deadline)


class ClientTests(unittest.TestCase):
    def test_go_uses_fresh_cache_and_default_checksum_verification(self) -> None:
        name, version = smoke.GO_MODULE.split("@")
        checksum = "h1:" + "a" * 43 + "="
        metadata = {"Path": name, "Version": version, "Sum": checksum, "GoModSum": checksum}
        proxy = "https://mirror.invalid/go/default"
        cache_paths: list[Path] = []

        def go_command(
            args: list[str], deadline: float, *, cwd: Path, env: dict[str, str],
        ) -> str:
            self.assertEqual(args, ["go", "mod", "download", "-json", smoke.GO_MODULE])
            self.assertEqual(env["GOPROXY"], proxy)
            self.assertEqual(env["GOSUMDB"], "sum.golang.org")
            self.assertEqual(env["GONOSUMDB"], "none")
            self.assertEqual(env["GOENV"], "off")
            self.assertEqual(list(cwd.iterdir()), [])
            cache_path = Path(env["GOMODCACHE"])
            self.assertEqual(cache_path.parent, cwd)
            cache_paths.append(cache_path)
            return json.dumps(metadata)

        with (
            patch.dict(os.environ, {"GOSUMDB": "off", "GONOSUMDB": "*", "GOMODCACHE": "shared"}),
            patch.object(smoke, "command", side_effect=go_command),
        ):
            for _ in range(2):
                result = smoke.go_download(proxy, smoke.GO_MODULE, time.monotonic() + 5)
                self.assertIn(checksum, result.detail)
            del metadata["GoModSum"]
            with self.assertRaisesRegex(ValueError, "invalid GoModSum"):
                smoke.go_download(proxy, smoke.GO_MODULE, time.monotonic() + 5)
        self.assertEqual(len(set(cache_paths)), 3)
        self.assertTrue(all(not cache.parent.exists() for cache in cache_paths))

    def test_docker_uses_regimux_registry(self) -> None:
        with patch.object(smoke, "command") as command:
            smoke.docker_pull("mirror.invalid:8443", "hub", smoke.SMALL_IMAGE, "linux/amd64", 1.0)
        command.assert_called_once_with(
            ["docker", "pull", "--platform", "linux/amd64", f"mirror.invalid:8443/hub/{smoke.SMALL_IMAGE}"],
            1.0,
        )

    def test_subprocess_timeout_is_reported(self) -> None:
        def pull(deadline: float) -> object:
            return smoke.CheckOutput(smoke.command(["docker"], deadline))

        with patch.object(smoke.subprocess, "run", side_effect=subprocess.TimeoutExpired("docker", 1)):
            result = smoke.run_check("docker-small", pull, 1)
        self.assertEqual(result.status, "FAIL")
        self.assertEqual(result.detail, "timed out after 1s")

    def test_report_and_optional_large_pull(self) -> None:
        def fail_gradle(*args: object) -> None:
            raise ValueError("bad checksum")

        node = smoke.CheckOutput("verified", (smoke.HttpTiming(NODE_ARCHIVE, 0.125, 1.25),))
        for large in ([], ["--large-image"]):
            with self.subTest(large=large), tempfile.TemporaryDirectory() as directory:
                report = Path(directory) / "report.json"
                args = ["production-smoke.py", "--base-url", "https://mirror.invalid", "--jobs", "1",
                        "--report", str(report), *large]
                with (
                    patch.object(sys, "argv", args),
                    patch.object(smoke, "docker_pull", return_value=smoke.CheckOutput("pulled")) as docker,
                    patch.object(smoke, "go_download", return_value=smoke.CheckOutput("verified")),
                    patch.object(smoke, "gradle_download", side_effect=fail_gradle) as gradle,
                    patch.object(smoke, "node_download", return_value=node),
                    contextlib.redirect_stdout(io.StringIO()) as stdout,
                ):
                    self.assertEqual(smoke.main(), 1)
                doc = json.loads(report.read_text(encoding="utf-8"))
                self.assertEqual(doc["jobs"], 1)
                self.assertEqual(gradle.call_args.args[1:3], ("8.7", smoke.GRADLE_SHA256))
                self.assertEqual(docker.call_count, 2 if large else 1)
                if large:
                    self.assertEqual(docker.call_args.args[2], smoke.LARGE_IMAGE)
                results = {entry["check"]: entry for entry in doc["results"]}
                statuses = {key: entry["status"] for key, entry in results.items()}
                self.assertEqual({key for key, value in statuses.items() if value == "FAIL"}, {"gradle"})
                self.assertEqual("docker-large" in statuses, bool(large))
                self.assertIn(f"{len(statuses) - 1}/{len(statuses)} checks passed", stdout.getvalue())
                self.assertEqual(results["nodejs"]["http"], [
                    {"asset": NODE_ARCHIVE, "ttfb_seconds": 0.125, "total_seconds": 1.25},
                ])


if __name__ == "__main__":
    unittest.main()
