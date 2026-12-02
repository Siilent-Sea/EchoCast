#!/usr/bin/env python3
"""Measure production 4/8h smart jobs with low resolution generated media."""

from __future__ import annotations

from pathlib import Path
import shutil
import os
import subprocess
import sys
import threading
import time
from urllib.request import Request, urlopen

import smoke_m1 as base
import smoke_m2
from e2e_upstream import fixtures, E2EFixture, VOD, UID, CID, ROOM

ROOT = base.ROOT
SCRATCH = ROOT / ".smoke-m3-bench"
BINARY = Path(sys.argv[1]).resolve() if len(sys.argv)>1 else ROOT/"dist"/"echocast"


def rss(pid):
    """Peak sampled summed RSS for the Go service and immediate media children."""
    result = 0
    for line in subprocess.check_output(["ps","-axo","pid=,ppid=,rss="],text=True).splitlines():
        try:
            process,parent,mem=map(int,line.split())
        except ValueError:
            continue
        if process==pid or parent==pid:
            result+=mem
    return result


def long_inputs(folder, secs):
    live,hls,tracks,assets=fixtures(folder,60)
    cmds=[
        ["-f","lavfi","-i","color=c=navy:s=64x64:r=1","-t",str(secs),
         "-an","-c:v","libx264","-threads","2","-preset","ultrafast","-g","5","-movflags","+faststart","long.mp4"],
        ["-f","lavfi","-i","aevalsrc=if(lt(mod(t\\,60)\\,8)\\,0\\,0.03*sin(2*PI*440*t)):s=8000",
         "-t",str(secs),"-vn","-c:a","aac","-b:a","12k","-movflags","+faststart","long.m4a"],
    ]
    for cmd in cmds:
        subprocess.run(["ffmpeg","-nostdin","-v","error"]+cmd,check=True,cwd=folder,timeout=150)
    for track,name,ctype in zip(tracks,["long.mp4","long.m4a"],["video/mp4","audio/mp4"]):
        path="/vod/"+name
        assets[path]=((folder/name).read_bytes(),ctype)
        track["baseUrl"]="https://fixture.bilivideo.com"+path
        track["backupUrl"]=[]
    return live,hls,tracks,assets


def latency(app, path):
    t=time.monotonic()
    with urlopen(Request(app.origin+path,headers={"Range":"bytes=0-2047"}),timeout=4) as r:
        assert r.status==206
        assert len(r.read())==2048
    return (time.monotonic()-t)*1000


def measurement(hours):
    base_dir=SCRATCH/str(hours)
    base_dir.mkdir()
    out=base_dir/"out"
    profile=base_dir/"profile"
    media=base_dir/"upstream"
    for folder in (out,profile,media):folder.mkdir()
    with E2EFixture(long_inputs(media,hours*3600),hours*3600) as upstream:
        thread=threading.Thread(target=upstream.serve_forever,daemon=True)
        thread.start()
        smoke_m2.PROFILE,smoke_m2.BINARY=profile,BINARY
        app=smoke_m2.Service(dict(os.environ),f"http://127.0.0.1:{upstream.server_port}")
        try:
            app.start()
            main=app.json("PATCH","/settings",200,{"expected_revision":0,"roots":[{"path":str(out),"permissions":["list","read-media","create-output"]}]})
            recorder=app.json("GET","/recorder/settings",200)
            recorder["settings"]["root_id"]=main["roots"][0]["id"]
            recorder=app.json("PATCH","/recorder/settings",200,{"expected_revision":main["revision"],"settings":recorder["settings"]})
            added=app.json("POST","/recorder/rooms",201,{"value":"https://live.bilibili.com/"+ROOM,"expected_revision":recorder["revision"],"auto":False})
            app.json("POST","/channels",201,{"uid":UID,"expected_revision":added["revision"]})
            base.wait_for(lambda: app.json("GET","/radio/schedule",200)["parts"],15)
            # Exercise the active media path, independently of the analyzer's input tracks.
            plan=app.json("GET",f"/radio/playplan?uid={UID}&part_id={VOD}_{CID}&mse=0",200)
            handle=plan["media_handle"]
            playback_base=[latency(app,handle) for _ in range(9)]
            app.json("POST",f"/recorder/rooms/{ROOM}/action",202,{"action":"start"})
            base.wait_for(lambda:base.ffmpeg_children(app.process.pid),5)
            jobref={"kind":"bilibili","uid":UID,"bvid":VOD,"cid":CID}
            begin=time.monotonic()
            with upstream.mu: starting_bytes=upstream.analysis_bytes
            j=app.json("POST","/segments/jobs",202,{"smart":True,"preset_name":"standard","media_ref":jobref})
            poll=lambda:app.json("GET","/segments/jobs/"+j["id"],200)
            base.wait_for(lambda:poll().get("stage")=="waiting_for_recorder",8)
            started_recording=set(base.ffmpeg_children(app.process.pid))
            began_capture=time.monotonic()
            time.sleep(.7)
            assert started_recording.intersection(base.ffmpeg_children(app.process.pid))
            app.json("POST",f"/recorder/rooms/{ROOM}/action",202,{"action":"stop"})
            paused=time.monotonic()-began_capture
            peak=rss(app.process.pid)
            latency_rows=[]
            deadline=time.monotonic()+150
            while True:
                info=poll()
                assert info["phase"] not in {"failed","canceled"},info["phase"]
                if info["phase"]=="completed":break
                assert time.monotonic()<deadline,"long VOD job did not finish"
                peak=max(peak,rss(app.process.pid))
                latency_rows.append(latency(app,handle))
                time.sleep(.20)
            elapsed=time.monotonic()-begin
            with upstream.mu: transferred=upstream.analysis_bytes-starting_bytes
            metadata=info["run"]
            assert len(metadata["raw_observations"]["danmaku_bins_15s"])==hours*240
            assert metadata["missing_inputs"]==[],metadata["missing_inputs"]
            assert metadata["completed_windows"][-1]["end_ms"]==hours*3_600_000
            b=time.monotonic()
            with upstream.mu: before=upstream.bytes
            app.json("POST","/segments/refusion",200,{"preset_name":"loose","media_ref":jobref})
            fusion_ms=(time.monotonic()-b)*1000
            with upstream.mu: assert upstream.bytes==before
            muted=f"impact_p95_ms={percentile(latency_rows):.1f}_vs_base_{percentile(playback_base):.1f}"
            print(f"{hours}h: elapsed_s={elapsed:.2f} sampled_peak_rss_mib={peak/1024:.1f} broker_payload_bytes={transferred} "
                  f"{muted} recording_priority_wait_observed_s={paused:.2f} refusion_ms={fusion_ms:.1f} refusion_bytes=0",flush=True)
            app.stop()
        finally:
            if app.process and app.process.poll() is None:app.stop()
            upstream.shutdown()
            thread.join()


def percentile(rows):
    return sorted(rows)[int((len(rows)-1)*.95)] if rows else 0


if __name__=="__main__":
    SCRATCH.mkdir(mode=0o700)
    try:
        for hours in (4,8):measurement(hours)
    finally:
        shutil.rmtree(SCRATCH)
