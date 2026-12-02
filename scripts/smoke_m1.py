#!/usr/bin/env python3
"""Credential-free behavioral verification for the embedded EchoCast binary."""

from __future__ import annotations

import contextlib
import http.client
import json
import os
import re
from pathlib import Path
import shutil
import socket
import stat
import subprocess
import time
import urllib.parse
import wave

ROOT = Path(__file__).resolve().parent.parent
PROFILE = ROOT / ".smoke-m1"
SOURCE = ROOT / ".smoke-m1-media"
BINARY = ROOT / "dist" / "echocast"
API = "/api/v1"


def wait_for(test, seconds=10):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        answer = test()
        if answer:
            return answer
        time.sleep(0.015)
    raise AssertionError("timed out waiting for " + test.__name__)


class Service:
    def __init__(self, env):
        self.env = env
        self.process = None
        self.info = None

    def start(self):
        assert not (PROFILE / "instance.json").exists()
        with (PROFILE / "smoke-service.log").open("ab") as log:
            self.process = subprocess.Popen(
                [str(BINARY), "--no-browser", "--no-auto-exit", "--data-dir", str(PROFILE), "--port", "0"],
                cwd=ROOT, env=self.env, stdout=log, stderr=subprocess.STDOUT,
            )

        def instance():
            assert self.process.poll() is None, "service exited during startup"
            try:
                data = json.loads((PROFILE / "instance.json").read_text())
                assert data["pid"] == self.process.pid and data["control_token"]
                return data
            except FileNotFoundError:
                return None

        self.info = wait_for(instance)
        self.authority = f'127.0.0.1:{self.info["port"]}'
        self.origin = "http://" + self.authority
        assert self.info["host"] == "127.0.0.1" and self.info["port"] > 0
        mode = stat.S_IMODE((PROFILE / "instance.json").stat().st_mode)
        assert mode == 0o600
        assert stat.S_IMODE((PROFILE / "credentials.json").stat().st_mode) == 0o600

    def request(self, method, path, want, body=None, headers=None):
        conn = http.client.HTTPConnection(self.authority, timeout=5)
        try:
            req_headers = dict(headers or {})
            if body is not None:
                req_headers["Content-Type"] = "application/json"
                body = json.dumps(body).encode()
            conn.request(method, path, body, req_headers)
            response = conn.getresponse()
            data = response.read()
            assert response.status == want, f"{method} {path.split('?')[0]}: {response.status}, expected {want}"
            assert response.getheader("Access-Control-Allow-Origin") is None
            return response, data
        finally:
            conn.close()

    def json(self, method, path, want, body=None):
        response, data = self.request(method, API + path, want, body)
        assert response.getheader("Content-Type").startswith("application/json")
        return json.loads(data)

    def websocket(self, origin, expected):
        with socket.create_connection(("127.0.0.1", self.info["port"]), timeout=5) as sock:
            payload = (
                "GET /api/v1/ws/events HTTP/1.1\r\n"
                f"Host: {self.authority}\r\nOrigin: {origin}\r\n"
                "Connection: Upgrade\r\nUpgrade: websocket\r\n"
                "Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n"
            )
            sock.sendall(payload.encode())
            with sock.makefile("rb") as stream:
                assert stream.readline().strip() == expected
                if expected.startswith(b"HTTP/1.1 101"):
                    line = stream.readline()
                    while line != b"\r\n":
                        assert line
                        line = stream.readline()
                    first, size = stream.read(2)
                    assert first == 0x81 and size < 126
                    assert json.loads(stream.read(size))["topic"] == "presence"

    def stop(self):
        with subprocess.Popen([str(BINARY), "--stop", "--data-dir", str(PROFILE)], cwd=ROOT,
                              env=self.env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) as stopper:
            deadline = time.monotonic() + 14
            while stopper.poll() is None and time.monotonic() < deadline:
                self.process.poll()
                time.sleep(0.03)
            if stopper.poll() is None:
                stopper.kill()
                raise AssertionError("--stop did not return")
            assert stopper.returncode == 0, f"--stop exit {stopper.returncode}"
        assert self.process.wait(timeout=2) == 0 and not (PROFILE / "instance.json").exists()


def log(message):
    print(message, flush=True)


def ffmpeg_children(pid):
    lines = subprocess.check_output(["ps", "-axo", "pid=,ppid=,comm="], text=True).splitlines()
    result = set()
    for line in lines:
        process, parent, name = line.split(maxsplit=2)
        if parent == str(pid) and Path(name).name == "ffmpeg":
            result.add(int(process))
    return result


def pid_exists(pid):
    try:
        os.kill(pid, 0)
        return True
    except ProcessLookupError:
        return False


def exercise(service, ffmpeg):
    service.start()
    health = service.json("GET", "/health", 200)
    assert health["version"] and health["build_time"] != "development"
    assert health["instance_id"] == service.info["instance_id"] and health["build_time"] == service.info["build_time"]
    page, data = service.request("GET", "/", 200)
    assert b"EchoCast" in data and b"echocast-theme" in data and b"dataset.theme" in data
    assert page.getheader("Cache-Control") == "no-store"
    script = re.search(rb'src="(/assets/[^"]+\.js)"', data)
    assert script, "embedded shell has no production module"
    bundle, _ = service.request("HEAD", script.group(1).decode(), 200)
    assert "javascript" in bundle.getheader("Content-Type")
    missing, data = service.request("GET", "/assets/nonexistent.js", 404)
    assert "text/html" not in missing.getheader("Content-Type") and b"<html" not in data
    assert service.json("GET", "/nonexistent", 404)["error"]["code"] == "route_not_found"
    assert service.json("GET", "/channels", 200) == []
    service.request("GET", API + "/health", 403, headers={"Host": "evil.com"})
    service.request("POST", API + "/auth/logout", 403, headers={"Origin": "https://foreign.invalid"})
    service.request("POST", API + "/lifecycle/shutdown", 403, headers={"X-EchoCast-Control-Token": "incorrect"})
    service.websocket(service.origin, b"HTTP/1.1 101 Switching Protocols")
    service.websocket("https://foreign.invalid", b"HTTP/1.1 403 Forbidden")
    log(f'HTTP and WS: health {health["version"]} {health["build_time"]}, SPA 200, asset/API 404, channels [], Host/Origin 403, WS 101/403')

    duplicate = subprocess.run([str(BINARY), "--no-browser", "--port", "0", "--data-dir", str(PROFILE)],
                               cwd=ROOT, env=service.env, capture_output=True, timeout=6)
    assert duplicate.returncode == 1 and b"profile already locked" in duplicate.stderr
    log("Profile: owner-only instance and credentials modes 0600, second instance exit 1")

    fixture = SOURCE / "tone.mp4"
    proc = subprocess.run([
        ffmpeg, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=c=blue:s=96x64:r=16:d=2.5",
        "-f", "lavfi", "-i", "anullsrc=r=16000:cl=mono:d=1.5", "-f", "lavfi", "-i", "sine=f=660:r=16000:d=1",
        "-filter_complex", "[1:a][2:a]concat=n=2:v=0:a=1[a]", "-map", "0:v:0", "-map", "[a]",
        "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-movflags", "+faststart", str(fixture),
    ], env=service.env, timeout=15, capture_output=True)
    assert proc.returncode == 0, f"FFmpeg fixture exit {proc.returncode}"
    cfg = service.json("PATCH", "/settings", 200, {"expected_revision": 0, "roots": [
        {"path": str(SOURCE), "permissions": ["list", "read-media"]},
    ]})
    root = cfg["roots"][0]["id"]
    folder = service.json("GET", "/fs/list?" + urllib.parse.urlencode({"root_id": root}), 200)
    assert any(f["name"] == fixture.name and f["playable"] for f in folder["entries"])
    service.request("GET", API + "/fs/list?" + urllib.parse.urlencode({"root_id": root, "rel": ".."}), 403)
    opened = service.json("POST", "/fs/open", 200, {"root_id": root, "rel": fixture.name})
    plan = opened["playback_plan"]
    assert plan["video_codec"] == "h264" and plan["audio_codec"] == "aac"
    handle = plan["media_handle"]
    data = fixture.read_bytes()
    head, _ = service.request("HEAD", handle, 200)
    assert int(head.getheader("Content-Length")) == len(data)
    response, part = service.request("GET", handle, 206, headers={"Range": "bytes=13-145"})
    assert response.getheader("Content-Range") == f"bytes 13-145/{len(data)}" and part == data[13:146]
    failed, _ = service.request("GET", handle, 416, headers={"Range": f"bytes={len(data)}-"})
    assert failed.getheader("Content-Range") == f"bytes */{len(data)}"
    log("Local media: FFmpeg fixture exit 0, H.264/AAC plan, HEAD 200, Range 206 exact 133 bytes, 416 exact size, traversal 403")

    job = service.json("POST", "/segments/jobs", 202, {
        "media_ref": opened["media_ref"], "preset_name": "custom", "params": {"noise_db": -40, "min_silence_sec": .5},
    })

    def completed():
        done = service.json("GET", "/segments/jobs/" + job["id"], 200)
        assert done["phase"] not in {"canceled", "failed"}, f'job failed: {done.get("error", "")}'
        return done if done["phase"] == "completed" else None

    result = wait_for(completed)
    candidate, = result["run"]["candidates"]
    assert result["progress"] == 100 and candidate["start_ms"] == 0 and 1400 <= candidate["end_ms"] <= 1600
    path = "/annotations/" + opened["annotation_key"]
    query = "?" + urllib.parse.urlencode({"media_ref": json.dumps(opened["media_ref"])})
    apply = {"run_id": result["run"]["run_id"], "base_revision": 0,
             "decisions": [{"candidate_id": candidate["candidate_id"], "action": "accept"}]}
    annotations = service.json("POST", path + "/apply" + query, 200, apply)
    assert annotations["revision"] == 1 and annotations["chapters"] == [candidate]
    service.json("POST", path + "/apply" + query, 409, apply)
    service.stop()
    service.start()
    assert service.json("GET", path + query, 200) == annotations
    service.request("GET", handle, 404)
    log(f'Analysis: audio-only silence {candidate["start_ms"]}–{candidate["end_ms"]} ms, Apply revision 1, stale Apply 409, same annotations after restart')

    # Sparse PCM keeps the fixture inexpensive on disk while providing enough real
    # decoding work to observe a live FFmpeg analysis child before shutdown.
    long = SOURCE / "long.wav"
    frames = 7200 * 48000
    with wave.open(str(long), "wb") as out:
        out.setparams((2, 2, 48000, frames, "NONE", "not compressed"))
        out.writeframes(b"\0" * 4)
    with long.open("r+b") as out:
        out.seek(4)
        out.write((36 + frames * 4).to_bytes(4, "little"))
        out.seek(40)
        out.write((frames * 4).to_bytes(4, "little"))
        out.truncate(44 + frames * 4)
    longref = service.json("POST", "/fs/open", 200, {"root_id": root, "rel": long.name})["media_ref"]
    service.json("POST", "/segments/jobs", 202, {"media_ref": longref})
    children = wait_for(lambda: ffmpeg_children(service.process.pid), 5)
    assert service.json("GET", "/capabilities", 200)["active_children"] >= 1
    service.stop()
    assert all(not pid_exists(pid) for pid in children)
    log(f"Lifecycle: verified {len(children)} active FFmpeg analysis child before --stop; CLI exit 0, service exit 0, 0 surviving child PIDs, instance.json removed")


def main():
    ffmpeg = shutil.which("ffmpeg")
    assert ffmpeg and BINARY.is_file(), "build dist/echocast and install FFmpeg first"
    with contextlib.ExitStack() as cleanup:
        for directory in (PROFILE, SOURCE):
            directory.mkdir(mode=0o700)
            cleanup.callback(shutil.rmtree, directory)
        scratch = PROFILE / "tmp"
        scratch.mkdir()
        env = {**os.environ, "TMPDIR": str(scratch), "TMP": str(scratch), "TEMP": str(scratch)}
        service = Service(env)

        def stop_failed_run():
            if service.process is not None and service.process.poll() is None:
                service.process.terminate()
                try:
                    service.process.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    service.process.kill()
                    service.process.wait()

        cleanup.callback(stop_failed_run)
        exercise(service, ffmpeg)
    assert not PROFILE.exists() and not SOURCE.exists()
    log("Workspace scratch cleanup verified")


if __name__ == "__main__":
    main()
