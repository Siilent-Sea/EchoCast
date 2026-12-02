#!/usr/bin/env python3
"""Run recording, shutdown, restart, and seek checks with the m2smoke binary."""

from __future__ import annotations

from concurrent.futures import ThreadPoolExecutor
import base64
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import shutil
import socket
import struct
import subprocess
import sys
import threading
import time
from urllib.parse import urlencode, urlsplit, parse_qs

import smoke_m1 as base

ROOT = base.ROOT
PROFILE = ROOT / ".smoke-m2"
MEDIA = ROOT / ".smoke-m2-media"
OUTPUT = MEDIA / "capture"
ROOM = "81000001"
BINARY = Path(sys.argv[1]).resolve() if len(sys.argv) > 1 else base.BINARY


def split_flv(data):
    assert data[:4] == b"FLV\x01"
    pos = int.from_bytes(data[5:9], "big") + 4
    header = data[:pos]
    tags = []
    while pos + 15 <= len(data):
        size = int.from_bytes(data[pos+1:pos+4], "big")
        end = pos + size + 15
        if end > len(data):
            break
        ts = data[pos+7] * (1 << 24) + int.from_bytes(data[pos+4:pos+7], "big")
        tags.append((data[pos], ts, data[pos+11:end-4], data[pos:end]))
        pos = end
    return header, tags


def packet(op, payload):
    return struct.pack(">IHHII", 16 + len(payload), 16, 1, op, 1) + payload


def ws_write(stream, data):
    if len(data) < 126:
        stream.write(bytes([0x82, len(data)]) + data)
    else:
        stream.write(bytes([0x82, 126]) + struct.pack(">H", len(data)) + data)
    stream.flush()


def ws_read(stream):
    first, size = stream.read(2)
    assert first & 0x0F in {1, 2}
    masked = size & 0x80
    size &= 0x7F
    if size == 126:
        size = struct.unpack(">H", stream.read(2))[0]
    elif size == 127:
        size = struct.unpack(">Q", stream.read(8))[0]
    mask = stream.read(4) if masked else b""
    data = stream.read(size)
    return bytes(b ^ mask[i % 4] for i, b in enumerate(data)) if masked else data


class Fixture(ThreadingHTTPServer):
    request_queue_size = 40
    daemon_threads = True

    def __init__(self, stream, hls):
        super().__init__(("127.0.0.1", 0), Handler)
        self.header, self.tags = split_flv(stream)
        self.hls = hls
        self.guest = threading.Event()
        self.broken_guest = threading.Event()


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):
        pass

    def reply(self, data, mime="application/json"):
        self.send_response(200)
        self.send_header("Content-Type", mime)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        resource = urlsplit(self.path)
        q = parse_qs(resource.query)
        val = lambda key, default="": q.get(key, [default])[0]
        current = int(val("room_id", str(ROOM)))
        uid = current + 100
        path = resource.path
        if path == "/fixture.flv":
            self.send_response(200)
            self.send_header("Content-Type", "video/x-flv")
            self.send_header("Connection", "close")
            self.end_headers()
            self.close_connection = True
            self.wfile.write(self.server.header)
            began = time.monotonic()
            for _, ts, _, raw in self.server.tags:
                wait = began + ts / 1000 - time.monotonic()
                if wait > 0:
                    time.sleep(wait)
                try:
                    self.wfile.write(raw)
                except (BrokenPipeError, ConnectionResetError):
                    return
            return
        if path.startswith("/hls/"):
            item = self.server.hls.get(path)
            if item is None:
                self.send_error(404)
                return
            self.reply(*item)
            return
        if path == "/fixture-chat":
            return self.chat()
        if path == "/liver/space":
            self.send_error(503)
            return
        if path == "/x/space/wbi/arc/search":
            return self.reply(b'{"code":0,"data":{"list":{"vlist":[]},"page":{"count":0}}}')
        if path == "/x/frontend/finger/spi":
            data = {"b_3": "fixture-device", "b_4": "fixture-secondary"}
        elif path == "/x/web-interface/nav":
            data = {"wbi_img": {"img_url": "https://i.hdslb.com/" + "a" * 32 + ".png", "sub_url": "https://i.hdslb.com/" + "b" * 32 + ".png"}}
        elif path == "/room/v1/Room/get_info":
            data = {"uid": uid, "room_id": current, "live_status": 1, "title": "Synthetic Live", "online": 3}
        elif path == "/live_user/v1/Master/info":
            who = int(val("uid", str(uid)))
            data = {"info": {"uid": who, "uname": "Synthetic Station"}, "room_id": who-100}
        elif path == "/x/polymer/web-space/seasons_series_list":
            data = {"items_lists": {"series_list": [], "seasons_list": [], "page": {"total": 0}}}
        elif path == "/xlive/web-room/v2/index/getRoomPlayInfo":
            is_hls = current == int(ROOM) + 8
            streams = [{"protocol_name": "http_hls" if is_hls else "http_stream", "format": [
                {"format_name": "fmp4" if is_hls else "flv", "codec": [{"codec_name": "avc",
                 "current_qn": int(val("qn", "150")), "base_url": "/hls/master.m3u8" if is_hls else "/fixture.flv",
                 "url_info": [{"host": "https://fixture.bilivideo.com", "extra": ""}] }]}]}]
            data = {"playurl_info": {"playurl": {"stream": streams}}}
        elif path == "/xlive/web-room/v1/index/getDanmuInfo":
            data = {"token": "fixture-chat-token", "host_list": [{"host": "fixture.bilibili.com", "wss_port": 443}]}
        else:
            self.send_error(404)
            return
        self.reply(json.dumps({"code": 0, "data": data}).encode())

    def chat(self):
        key = self.headers["Sec-WebSocket-Key"]
        accept = hashlib.sha1((key+"258EAFA5-E914-47DA-95CA-C5AB0DC85B11").encode()).digest()
        self.send_response(101)
        self.send_header("Upgrade", "websocket")
        self.send_header("Connection", "Upgrade")
        self.send_header("Sec-WebSocket-Accept", base64.b64encode(accept).decode())
        self.end_headers()
        self.close_connection = True
        self.connection.settimeout(4)
        try:
            auth = ws_read(self.rfile)
            obj = json.loads(auth[16:])
            if struct.unpack(">I", auth[8:12])[0] != 7 or obj["uid"] != 0 or obj["buvid"] != "fixture-device" or "SESSDATA" in self.headers.get("Cookie", ""):
                self.server.broken_guest.set()
                return
            self.server.guest.set()
            ws_write(self.wfile, packet(8, b'{"code":0}'))
            for n in range(60):
                time.sleep(.12)
                msg = {"cmd": "DANMU_MSG", "info": [[0, 1, 25, 16777215], f"fixture <tone> & {n}", [81234567,"Fixture",0], []]}
                for row in [msg, *self.extra_chat(n)]:
                    ws_write(self.wfile, packet(5, json.dumps(row).encode()))
        except (OSError, ValueError, EOFError):
            return


    def extra_chat(self, index):
        return []


class Service(base.Service):
    def __init__(self, env, upstream):
        base.PROFILE = PROFILE
        base.BINARY = BINARY
        super().__init__(env)
        self.upstream = upstream

    def start(self):
        with (PROFILE / "smoke-service.log").open("ab") as log:
            self.process = subprocess.Popen(
                [str(BINARY), "--no-browser", "--no-auto-exit", "--data-dir", str(PROFILE), "--port", "0",
                 "--m2-smoke-upstream", self.upstream, "--host", "0.0.0.0",
                 "--allowed-hosts", "echo-fixture.lan", "--lan-token", "fixture-pair"],
                cwd=ROOT, env=self.env, stdout=log, stderr=subprocess.STDOUT,
            )

        def instance():
            assert self.process.poll() is None, "smoke executable exited"
            try:
                return json.loads((PROFILE / "instance.json").read_text())
            except FileNotFoundError:
                return None

        self.info = base.wait_for(instance)
        self.authority = f'127.0.0.1:{self.info["port"]}'
        self.origin = "http://" + self.authority

    def ws_open(self, handle):
        sock = socket.create_connection(("127.0.0.1", self.info["port"]), timeout=5)
        stream = sock.makefile("rwb")
        stream.write((f"GET {handle} HTTP/1.1\r\nHost: {self.authority}\r\nOrigin: {self.origin}\r\n"
                      "Connection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\n"
                      "Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n").encode())
        stream.flush()
        assert stream.readline().strip() == b"HTTP/1.1 101 Switching Protocols"
        while stream.readline().strip():
            pass
        return sock, stream


def fixture_files(env):
    ff = shutil.which("ffmpeg")
    assert ff, "FFmpeg unavailable"
    common = [ff,"-nostdin","-v","error","-f","lavfi","-i","testsrc2=s=128x72:r=10:d=12","-f","lavfi",
              "-i","sine=frequency=440:r=16000:d=12","-c:v","libx264","-pix_fmt","yuv420p","-g","10",
              "-keyint_min","10","-sc_threshold","0","-c:a","aac"]
    subprocess.run(common+["-f","flv",str(MEDIA / "live.flv")],check=True,env=env,timeout=20)
    subprocess.run(common+["-f","hls","-hls_time","1","-hls_list_size","0","-hls_segment_type","fmp4",
                           str(MEDIA / "leaf.m3u8")],check=True,env=env,timeout=20)
    hls = {"/hls/master.m3u8": (b"#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=64000\nleaf.m3u8\n","application/vnd.apple.mpegurl")}
    for item in MEDIA.iterdir():
        if item.suffix in {".m3u8",".m4s",".mp4"}:
            mime = "application/vnd.apple.mpegurl" if item.suffix == ".m3u8" else "video/mp4"
            hls["/hls/"+item.name]=(item.read_bytes(),mime)
    return (MEDIA / "live.flv").read_bytes(),hls


def exercise(app,fixture):
    app.start()
    cfg = app.json("PATCH","/settings",200,{"expected_revision":0,"roots":[
        {"path":str(OUTPUT),"permissions":["list","read-media","create-output"]},
    ]})
    root = cfg["roots"][0]["id"]
    added=app.json("POST","/channels",201,{"uid":str(int(ROOM)+100),"expected_revision":cfg["revision"]})
    cfg["revision"]=added["revision"]
    rec = app.json("GET","/recorder/settings",200)
    rec["settings"]["root_id"] = root
    rec["settings"]["split_mb"] = 0
    rec = app.json("PATCH","/recorder/settings",200,{"settings":rec["settings"],"expected_revision":cfg["revision"]})
    app.json("POST","/recorder/rooms",201,{"value":"https://live.bilibili.com/"+ROOM,"expected_revision":rec["revision"],"auto":False})
    browser,browser_stream=app.ws_open(base.API+"/ws/events")
    app.json("POST","/recorder/rooms/"+ROOM+"/action",202,{"action":"start"})
    assert fixture.guest.wait(5) and not fixture.broken_guest.is_set()
    child = base.wait_for(lambda: base.ffmpeg_children(app.process.pid),5)
    def partial():
        files = list(MEDIA.rglob("*.flv.part"))
        return files[0] if files and files[0].stat().st_size>2500 else None
    partial_file = base.wait_for(partial,7)
    size_before=partial_file.stat().st_size
    browser_stream.close();browser.close()
    unavailable=app.json("GET",f"/analytics/streamer/{int(ROOM)+100}/calendar",502)
    assert unavailable["error"]["code"]=="archive_unavailable"
    base.wait_for(lambda: partial_file.stat().st_size>size_before+4000,6)
    assert child.intersection(base.ffmpeg_children(app.process.pid))
    time.sleep(1.4)
    app.stop()
    assert all(not base.pid_exists(pid) for pid in child)
    assert not list(MEDIA.rglob("*.part"))
    print("Capture survived browser WS disconnect and archive upstream HTTP 503; authenticated --stop exit 0; 1 active FFmpeg child sampled, 0 surviving",flush=True)

    app.start()
    files = app.json("GET","/recorder/files",200)
    assert len(files)==1 and files[0]["state"]=="finalized" and files[0]["interruption_reason"]=="shutdown"
    assert files[0]["finalization"]=="graceful_q"
    item=files[0]
    assert item["duration_ms"]>1500 and item["sidecar_status"]=="complete"
    path=base.API+"/recorder/replay/"+item["file_id"]
    peer={"Host":"echo-fixture.lan"}
    app.request("GET",path,401,headers=peer)
    paired,_=app.request("POST",base.API+"/auth/lan-unlock",200,{"token":"fixture-pair"},
                         {"Host":"echo-fixture.lan","Origin":"http://echo-fixture.lan"})
    peer["Cookie"]=paired.getheader("Set-Cookie").split(";",1)[0]
    app.request("GET",base.API+"/fs/roots",403,headers=peer)
    app.request("POST",base.API+"/recorder/open-folder",403,{},{**peer,"Origin":"http://echo-fixture.lan"})
    app.request("POST",base.API+"/export/cover-commit",403,{},{**peer,"Origin":"http://echo-fixture.lan"})
    seeked, data=app.request("GET",path+"?start=1.7",200,headers=peer)
    header,tags=split_flv(data)
    assert header==b"FLV\x01\x05\0\0\0\x09\0\0\0\0"
    assert any(k==9 and ts==0 and p[:2]==b"\x17\0" for k,ts,p,_ in tags[:4])
    first=next((ts for k,ts,p,_ in tags if k==9 and len(p)>1 and p[1]==1),None)
    origin=int(seeked.getheader("X-EchoCast-Origin-MS"))
    assert first==0 and 700<=origin<=1700
    _, body=app.request("GET",base.API+"/recorder/danmaku/"+item["file_id"],200,headers=peer)
    chat=json.loads(body)
    assert chat and any(origin<=r["time_ms"]<=item["duration_ms"] and "fixture <tone> &" in r["text"] for r in chat)
    _, mp4=app.request("GET",path+"?start=1.7&format=mp4",200,headers=peer)
    assert b"ftyp" in mp4[:32] and b"moof" in mp4
    print(f"Restart: manifest finalized via graceful_q; paired-only raw FLV seek origin={origin} ms, first keyframe=0 ms, synchronized sidecar={len(chat)} events, fMP4 valid",flush=True)

    def plan(i):
        room=str(int(ROOM)+i)
        app.json("GET","/discovery/rooms?"+urlencode({"source":"room","room_id":room}),200)
        return app.json("GET","/live/playplan?"+urlencode({"room_id":room,"qn":150}),200)
    plans = [plan(i) for i in range(9)]
    assert sum(p["transport"]=="ws-flv" for p in plans)==8 and plans[-1]["transport"]=="hls"
    sockets=[]
    try:
        with ThreadPoolExecutor(max_workers=8) as pool:
            sockets=list(pool.map(lambda p: app.ws_open(p["media_handle"]),plans[:8]))
        for _,stream in sockets:
            assert ws_read(stream).startswith(b"FLV")
        _, master=app.request("GET",plans[-1]["media_handle"],200)
        leaf=next(line for line in master.decode().splitlines() if line.startswith("/api/v1/proxy/hls/"))
        _, manifest=app.request("GET",leaf,200)
        line=next(line for line in manifest.decode().splitlines() if line.startswith("#EXT-X-MAP:"))
        _, init=app.request("GET",line.split('"')[1],200)
        assert b"ftyp" in init[:32]
    finally:
        for sock,stream in sockets:
            stream.close();sock.close()
    print("Simultaneous 9-stream transport: eight WS-FLV upgrades plus one HLS-only fMP4 room",flush=True)
    app.stop()


def main():
    assert BINARY.is_file()
    PROFILE.mkdir(mode=0o700)
    try:
        MEDIA.mkdir(mode=0o700)
    except BaseException:
        PROFILE.rmdir()
        raise
    app = None
    try:
        OUTPUT.mkdir(mode=0o700)
        temp = PROFILE / "tmp"
        temp.mkdir()
        env = {**os.environ,"TMPDIR":str(temp),"TMP":str(temp),"TEMP":str(temp)}
        raw,hls=fixture_files(env)
        with Fixture(raw,hls) as fixture:
            thread=threading.Thread(target=fixture.serve_forever,daemon=True)
            thread.start()
            try:
                app=Service(env,f"http://127.0.0.1:{fixture.server_port}")
                exercise(app,fixture)
            finally:
                fixture.shutdown()
                thread.join(timeout=5)
    finally:
        try:
            if app and app.process and app.process.poll() is None:
                app.stop()
        finally:
            shutil.rmtree(MEDIA)
            shutil.rmtree(PROFILE)
    print("M2 workspace fixtures cleaned",flush=True)


if __name__ == "__main__":
    main()
