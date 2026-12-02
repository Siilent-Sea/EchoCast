#!/usr/bin/env python3
"""Opt-in live installation from an npm mirror in a disposable local profile."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
from urllib.parse import urlencode
from urllib.request import Request, urlopen

ROOT = Path(__file__).resolve().parent.parent
binary = Path(sys.argv[1]).resolve() if len(sys.argv) > 1 else ROOT / "dist" / "echocast"
mirror = sys.argv[2] if len(sys.argv) > 2 else "npmmirror"

with tempfile.TemporaryDirectory(prefix=".smoke-media-tools-", dir=ROOT) as scratch:
    work = Path(scratch)
    profile = work / "profile"
    path = work / "empty-path"
    path.mkdir()
    environment = {**os.environ, "PATH": str(path), "TMPDIR": str(work), "TMP": str(work), "TEMP": str(work)}
    flags = ["--data-dir", str(profile)]
    child = subprocess.Popen([binary, "--no-browser", "--no-auto-exit", "--port", "0", *flags],
                             stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, env=environment)
    ready = False
    try:
        for _ in range(180):
            assert child.poll() is None, "server exited before readiness"
            try:
                instance = json.loads((profile / "instance.json").read_text())
                assert instance["pid"] == child.pid
                break
            except FileNotFoundError:
                time.sleep(.05)
        else:
            raise AssertionError("instance was not published")

        def call(route, method="GET", payload=None):
            req = Request("http://127.0.0.1:" + str(instance["port"]) + "/api/v1" + route,
                          method=method, headers={"Content-Type": "application/json"},
                          data=json.dumps(payload).encode() if payload is not None else None)
            with urlopen(req, timeout=3) as res:
                return json.load(res)

        before = call("/capabilities")
        ready = True
        assert not before["ffmpeg"] and not before["ffprobe"]
        print("Initial capabilities: FFmpeg=false, FFprobe=false; PATH contains no tools", flush=True)
        start = time.monotonic()
        job = call("/ffmpeg/install", "POST", {} if mirror == "npmmirror" else {"mirror": mirror})
        previous = ""
        while time.monotonic() - start < 240:
            current = call("/ffmpeg/install/status")
            assert current["id"] == job["id"] and current["mirror"] == mirror
            if current["stage"] != previous:
                print(current["stage"], f'{current["downloaded_bytes"]}/{current["total_bytes"]} bytes', flush=True)
                previous = current["stage"]
            if current["stage"] == "done":
                break
            assert current["stage"] not in ("error", "canceled"), current.get("error", current["stage"])
            time.sleep(.025)
        else:
            raise AssertionError("live media tools installation timed out")
        elapsed = time.monotonic() - start
        after = call("/capabilities")
        assert after["ffmpeg"] and after["ffprobe"]
        assert child.poll() is None
        assert json.loads((profile / "instance.json").read_text())["pid"] == child.pid
        expected = set()
        installed = {}
        for tool in ("ffmpeg", "ffprobe"):
            found = after["media_tools"][tool]
            name = tool + (".exe" if os.name == "nt" else "")
            expected.add(name)
            assert found["source"] == "managed" and Path(found["path"]).resolve() == (profile / "bin" / name).resolve()
            installed[tool] = found["path"]
            version = subprocess.check_output([found["path"], "-version"], env=environment, text=True).splitlines()[0].split()
            print(f"{version[0]} {version[2].split('-')[0]}: supervised check and CLI -version OK", flush=True)
        assert {p.name for p in (profile / "bin").iterdir()} == expected
        print(f"{mirror}: installed {current['total_bytes']} bytes in {elapsed:.2f} s; both capabilities true on the original process", flush=True)
        media = work / "media"
        media.mkdir()
        fixture = media / "fixture.mp4"
        subprocess.run([installed["ffmpeg"], "-v", "error", "-nostdin", "-f", "lavfi", "-i", "color=blue:s=96x64:d=4:r=20",
                        "-f", "lavfi", "-i", "aevalsrc=if(lt(t\\,1.5)\\,0\\,0.2*sin(2*PI*440*t)):d=4:s=16000",
                        "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-movflags", "faststart", str(fixture)],
                       check=True, timeout=15, env=environment)
        config = call("/settings")
        config = call("/settings", "PATCH", {"expected_revision": config["revision"],
                      "roots": [{"path": str(media), "permissions": ["list", "read-media", "create-output"]}]})
        root_id = config["roots"][0]["id"]
        opened = call("/fs/open", "POST", {"root_id": root_id, "rel": fixture.name})
        ref = opened["media_ref"]
        job = call("/segments/jobs", "POST", {"media_ref": ref, "smart": True, "preset_name": "custom",
                   "params": {"noise_db": -40, "min_silence_sec": .5}})
        deadline = time.monotonic() + 12
        while time.monotonic() < deadline:
            current = call("/segments/jobs/" + job["id"])
            if current["phase"] == "completed":
                break
            assert current["phase"] not in ("error", "failed", "canceled"), current.get("error", current["phase"])
            time.sleep(.1)
        else:
            raise AssertionError("installed tools did not complete analysis")
        quiet = next(c for c in current["run"]["candidates"] if c["kind"] == "idle")
        assert quiet["start_ms"] < 200 and quiet["end_ms"] > 1000
        annotations = "/annotations/" + opened["annotation_key"]
        query = "?" + urlencode({"media_ref": json.dumps(ref)})
        call(annotations + "/apply" + query, "POST", {"run_id": current["run"]["run_id"], "base_revision": 0,
             "decisions": [{"candidate_id": quiet["candidate_id"], "action": "accept"}]})
        clip = call("/export/clips", "POST", {"root_id": root_id, "dir_rel": ".", "media_ref": ref, "mode": "accurate",
                    "clips": [{"candidate_id": quiet["candidate_id"], "name": "verified"}]})["outcomes"][0]
        assert not clip.get("error") and clip["video_codec"] == "h264" and clip["audio_codec"] == "aac"
        cover = call("/export/cover-preview", "POST", {"media_ref": ref, "time_ms": 1000, "aspect": "16:9"})
        final = call("/export/cover-commit", "POST", {"root_id": root_id, "preview_id": cover["preview_id"], "name": "verified"})
        assert (media / final["name"]).is_file()
        print("Managed binaries completed smart analysis, MP4 clip export and JPEG cover export", flush=True)

    finally:
        if child.poll() is None:
            if ready:
                stopper = subprocess.Popen([binary, "--stop", *flags], env=environment,
                                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
                try:
                    assert child.wait(timeout=12) == 0
                    assert stopper.wait(timeout=3) == 0
                finally:
                    if stopper.poll() is None:
                        stopper.kill()
                        stopper.wait()
                    if child.poll() is None:
                        child.terminate()
                        child.wait(timeout=8)
            else:
                child.terminate()
                child.wait(timeout=8)

print("Isolated profile deleted")
