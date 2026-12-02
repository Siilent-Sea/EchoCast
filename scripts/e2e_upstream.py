#!/usr/bin/env python3
"""Loopback-only upstream for the m2smoke-tagged real application."""
from __future__ import annotations

import json
import re
from pathlib import Path
import struct
import subprocess
import sys
import threading
import time
import zlib
from urllib.parse import parse_qs, urlsplit

from smoke_m2 import Fixture, Handler, ROOM

VOD = "BVTEST123456"
UID = str(int(ROOM) + 100)
CID = "81001234"
TITLE = "远方的回声与不断延伸的标题 " * 6


def boxes(data):
    offset = 0
    while offset + 8 <= len(data):
        size = int.from_bytes(data[offset:offset+4], "big")
        kind = data[offset+4:offset+8]
        width = 8
        if size == 1:
            size = int.from_bytes(data[offset+8:offset+16], "big")
            width = 16
        if size < width or offset+size>len(data):
            break
        yield kind, offset, size
        offset += size


def varint(value):
    out = bytearray()
    while value > 127:
        out.append((value & 127) | 128)
        value >>= 7
    return bytes(out) + bytes([value])


def image():
    def chunk(name, data):
        return struct.pack(">I",len(data)) + name + data + struct.pack(">I",zlib.crc32(name+data))
    width = height = 36
    color = [(20,180,150),(235,137,74),(90,112,219)]
    data = b"".join(b"\0"+b"".join(bytes(color[(x//12+y//12)%3]) for x in range(width)) for y in range(height))
    return b"\x89PNG\r\n\x1a\n"+chunk(b"IHDR",struct.pack(">IIBBBBB",width,height,8,2,0,0,0))+chunk(b"IDAT",zlib.compress(data))+chunk(b"IEND",b"")


def fixtures(dir, duration):
    ffmpeg = "ffmpeg"
    base = [ffmpeg, "-nostdin", "-v","error","-threads","2","-filter_threads","1","-f","lavfi","-i","testsrc2=s=160x90:r=12",
            "-f","lavfi","-i","aevalsrc=if(lt(mod(t\\,16)\\,6)\\,0\\,0.1*sin(2*PI*440*t)):s=16000",
            "-t",str(duration),"-c:v","libx264","-threads","2","-preset","ultrafast","-profile:v","baseline",
            "-pix_fmt","yuv420p","-g","24","-keyint_min","24","-sc_threshold","0","-c:a","aac","-b:a","32k"]
    def run(args):
        subprocess.run(args, check=True, timeout=120, cwd=dir)
    run(base+["-movflags","+faststart","vod.mp4"])
    run(base+["-t","60","-f","flv","live.flv"])
    run(base+["-t","60","-f","hls","-hls_time","2","-hls_list_size","0","-hls_segment_type","fmp4","leaf.m3u8"])
    run(base+["-map","0:v:0","-map","1:a:0","-f","dash","-single_file","1","-single_file_name","dash-$RepresentationID$.mp4",
              "-global_sidx","1","-use_template","0","-use_timeline","0","-seg_duration","4","dash.mpd"])
    tracks = []
    assets = {}
    for i, codec, mime in [(0,"avc1.42c00a","video/mp4"),(1,"mp4a.40.2","audio/mp4")]:
        name=f"dash-{i}.mp4"
        data=(dir/name).read_bytes()
        _, at, size=next(box for box in boxes(data) if box[0]==b"sidx")
        if i==0:
            config=data.index(b"avcC")+4
            codec="avc1."+data[config+1:config+4].hex()
        tracks.append({"id":16 if i==0 else 30280,"codecid":7 if i==0 else 0,"codecs":codec,"bandwidth":160000 if i==0 else 32000,
                       "width":160 if i==0 else 0,"height":90 if i==0 else 0,
                       "baseUrl":f"https://fixture.bilivideo.com/expired/{name}",
                       "backupUrl":[f"https://fixture.bilivideo.com/vod/{name}"],
                       "SegmentBase":{"Initialization":f"0-{at-1}","indexRange":f"{at}-{at+size-1}"}})
        assets["/vod/"+name]=(data,mime)
    assets["/vod/vod.mp4"]=((dir/"vod.mp4").read_bytes(),"video/mp4")
    assets["/avatar.png"]=(image(),"image/png")
    hls={"/hls/master.m3u8":(b"#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=256000\nleaf.m3u8\n","application/vnd.apple.mpegurl")}
    for path in dir.iterdir():
        if path.name=="leaf.m3u8" or path.name.startswith("leaf") and path.suffix==".m4s" or path.name=="init.mp4":
            mime="application/vnd.apple.mpegurl" if path.suffix==".m3u8" else "video/mp4"
            hls["/hls/"+path.name]=(path.read_bytes(),mime)
    return ((dir/"live.flv").read_bytes(),hls,tracks,assets)


class E2EFixture(Fixture):
    def __init__(self, data, duration):
        live, hls, self.tracks, self.assets = data
        super().__init__(live,hls)
        self.duration=duration
        self.bytes=0
        self.vod_requests=0
        self.analysis_bytes=0
        self.mu=threading.Lock()
        self.RequestHandlerClass=E2EHandler


class E2EHandler(Handler):
    def handle(self):
        try:super().handle()
        except (BrokenPipeError,ConnectionResetError):pass

    def no_body(self,status):
        self.send_response(status)
        self.send_header("Content-Length","0")
        self.end_headers()

    def file(self,data,mime,head=False):
        status, start, end=200,0,len(data)-1
        if range_value:=self.headers.get("Range"):
            match=re.fullmatch(r"bytes=(\d*)-(\d*)",range_value)
            if not match:
                return self.no_body(416)
            first,last=match.groups()
            start=int(first) if first else max(0,len(data)-int(last or 0))
            end=min(int(last),end) if first and last else end
            if start>end:
                self.send_response(416)
                self.send_header("Content-Range",f"bytes */{len(data)}")
                self.send_header("Content-Length","0")
                self.end_headers()
                return
            status=206
        self.send_response(status)
        self.send_header("Content-Type",mime)
        self.send_header("Accept-Ranges","bytes")
        self.send_header("ETag",f'"fixture-{len(data)}"')
        self.send_header("Content-Length",str(end-start+1))
        if status==206:
            self.send_header("Content-Range",f"bytes {start}-{end}/{len(data)}")
        self.end_headers()
        if not head:
            try:
                with self.server.mu:
                    self.server.vod_requests+=1
                for i in range(start,end+1,32768):
                    block=memoryview(data)[i:min(end+1,i+32768)]
                    self.wfile.write(block)
                    with self.server.mu:
                        self.server.bytes+=len(block)
                        if self.path.startswith("/vod/long."):
                            self.server.analysis_bytes+=len(block)
            except OSError:
                pass

    def do_HEAD(self):
        path=urlsplit(self.path).path
        if path.startswith("/expired/"):
            return self.no_body(403)
        if path in self.server.assets:
            return self.file(*self.server.assets[path],head=True)
        return self.no_body(404)

    def extra_chat(self, index):
        if index!=10:
            return []
        return [
            {"cmd":"SUPER_CHAT_MESSAGE","data":{"id":"sc-fixture","uid":"81000999","message":"Fixture SC","price":9}},
            {"cmd":"SEND_GIFT","data":{"tid":"gift-fixture","uid":"81000999","giftName":"Fixture gift","coin_type":"gold","total_coin":"1000.0","num":1.0}},
        ]

    def do_POST(self):
        path=urlsplit(self.path).path
        if path in ("/msg/send","/x/passport-login/web/cookie/refresh","/x/passport-login/web/confirm/refresh"):
            length=int(self.headers.get("Content-Length","0"))
            form=parse_qs(self.rfile.read(length).decode())
        if path=="/msg/send":
            if form.get("dm_type")==["1"]:
                options=json.loads(form["emoticonOptions"][0])
                if options["pkg_id"]!=2 or options["pkg_name"]!="房间表情" or options["emoji"]!="回声" or options["url"]!="https://i.hdslb.com/avatar.png" or options["emoticon_unique"]!=form["msg"][0]:
                    return self.reply(b'{"code":-400}')
            return self.reply(b'{"code":0,"data":{}}')
        if path=="/x/passport-login/web/cookie/refresh":
            if "SESSDATA=local-fixture;" not in self.headers.get("Cookie","") or form!={"csrf":["local-fixture-csrf"],
                "refresh_csrf":["fixture-correspond"],"source":["main_web"],"refresh_token":["fixture-refresh-before"]}:
                return self.reply(b'{"code":-400}')
            return self.login_reply(b'{"code":0,"data":{"refresh_token":"fixture-refresh-after"}}',"rotated-fixture","rotated-fixture-csrf")
        if path=="/x/passport-login/web/confirm/refresh":
            if "SESSDATA=rotated-fixture;" not in self.headers.get("Cookie","") or form!={"csrf":["rotated-fixture-csrf"],"refresh_token":["fixture-refresh-before"]}:
                return self.reply(b'{"code":-400}')
            return self.reply(b'{"code":0}')
        self.no_body(404)

    def login_reply(self,payload,session,csrf):
        self.send_response(200)
        self.send_header("Set-Cookie",f"SESSDATA={session}; Path=/")
        self.send_header("Set-Cookie",f"bili_jct={csrf}; Path=/")
        self.send_header("Content-Type","application/json")
        self.send_header("Content-Length",str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def do_GET(self):
        route=urlsplit(self.path)
        path=route.path
        query=parse_qs(route.query)
        if path.startswith("/expired/"):
            return self.no_body(403)
        if path in self.server.assets:
            return self.file(*self.server.assets[path])
        if path=="/fixture-metrics":
            with self.server.mu:
                return self.reply(json.dumps({"bytes":self.server.bytes,"vod_requests":self.server.vod_requests}).encode())
        if path=="/x/passport-login/web/qrcode/generate":
            result={"url":"https://passport.bilibili.com/echo-fixture","qrcode_key":"fixture-login"}
        elif path=="/x/passport-login/web/qrcode/poll":
            return self.login_reply(b'{"code":0,"data":{"code":0,"refresh_token":"fixture-refresh-before"}}',"local-fixture","local-fixture-csrf")
        elif path=="/x/passport-login/web/cookie/info":
            if query.get("csrf")==["a"*32]:
                return self.reply(b'{"code":-101}')
            result={"refresh":query.get("csrf")==["local-fixture-csrf"],"timestamp":int(time.time()*1000)}
        elif re.fullmatch(r"/correspond/1/[0-9a-f]{256}",path):
            return self.reply(b'<div id="1-name">fixture-correspond</div>',"text/html")
        elif path=="/x/web-interface/nav" and any("SESSDATA="+name in self.headers.get("Cookie","") for name in ("local-fixture","rotated-fixture")):
            result={"isLogin":True,"mid":81000999,"uname":"Echo Fixture","wbi_img":{"img_url":"https://i.hdslb.com/"+"a"*32+".png","sub_url":"https://i.hdslb.com/"+"b"*32+".png"}}
        elif path=="/x/polymer/web-dynamic/v1/feed/space":
            result={"items":[{"id_str":"1","modules":{"module_author":{"pub_ts":1700000000},"module_dynamic":{"desc":{"text":"合成预约消息"},"additional":{"type":"ADDITIONAL_TYPE_RESERVE","reserve":{"title":"合成直播预约"}}}}}],"has_more":False}
        elif path=="/liver/space":
            return self.reply(b'{"live_list":[{"id":3,"title":"Synthetic archive","start_at":"2026-12-01 09:00:00","duration_sec":3600}]}')
        elif path=="/x/relation/stat":
            result={"follower":120}
        elif path=="/x/player/playurl":
            result={"quality":16}
            if query.get("fnval")==["1"]:
                result["durl"]=[{"url":"https://fixture.bilivideo.com/expired/vod.mp4","backup_url":["https://fixture.bilivideo.com/vod/vod.mp4"]}]
            else:
                result["dash"]={"duration":self.server.duration,"video":[self.server.tracks[0]],"audio":[self.server.tracks[1]]}
        elif path=="/x/space/wbi/arc/search":
            time.sleep(.55)
            result={"list":{"vlist":[{"bvid":VOD,"pubdate":12345}]},"page":{"count":1}}
        elif path=="/x/web-interface/view":
            result={"aid":81001599,"title":TITLE,"pubdate":12345,"pages":[{"cid":int(CID),"duration":self.server.duration,"part":"Fixture"}],
                    "owner":{"mid":int(UID),"name":"Echo Fixture"},"stat":{"danmaku":241},"pic":"https://i.hdslb.com/avatar.png"}
        elif path=="/live_user/v1/Master/info":
            uid=int(query.get("uid",[UID])[0])
            result={"info":{"uid":uid,"uname":"Echo Fixture","face":"https://i.hdslb.com/avatar.png"},"room_id":uid-100}
        elif path=="/room/v1/Room/get_status_info_by_uids":
            result={uid:{"room_id":int(uid)-100,"live_status":1} for uid in query.get("uids[]",[UID])}
        elif path=="/x/v2/reply/wbi/main":
            result={"top":{"upper":{"rpid":1,"content":{"message":"00:09 演唱\n00:42 评论时间点"}}},"replies":[]}
        elif path=="/x/v2/dm/web/seg.so":
            n=int(query.get("segment_index",["1"])[0])-1
            anchor=n*360000
            blob=b""
            for ms,count in [(anchor+700,2),(anchor+17000,3),(anchor+33500,48),(anchor+50100,3)]:
                row=b"\x10"+varint(ms)
                blob+=(b"\x0a"+varint(len(row))+row)*count
            return self.reply(blob,"application/octet-stream")
        elif path=="/xlive/web-room/v2/index/getRoomPlayInfo":
            is_hls=query.get("room_id")==[str(int(ROOM)+8)]
            streams=[]
            for name,format,resource in [("http_stream","flv","/fixture.flv"),("http_hls","fmp4","/hls/master.m3u8")]:
                if is_hls and name=="http_stream":
                    continue
                streams.append({"protocol_name":name,"format":[{"format_name":format,"codec":[{"codec_name":"avc","current_qn":150,
                     "base_url":resource,"url_info":[{"host":"https://fixture.bilivideo.com","extra":""}]}]}]})
            result={"playurl_info":{"playurl":{"stream":streams}}}
        elif path=="/xlive/web-ucenter/v2/emoticon/GetEmoticons":
            def emoji(key,label,perm):
                return {"emoticon_unique":key,"emoji":label,"url":"https://i.hdslb.com/avatar.png","perm":perm}
            result={"data":[{"pkg_id":1,"pkg_name":"通用表情","emoticons":[emoji("fixture-general","问候",1)]},
                            {"pkg_id":2,"pkg_name":"房间表情","emoticons":[emoji("fixture-room","回声",1),emoji("fixture-locked","未解锁",0)]}]}
        elif path=="/xlive/web-room/v1/SuperChat/getMessageList":
            result={"list":[]}
        elif path=="/xlive/general-interface/v1/rank/getOnlineGoldRank":
            result={"OnlineRankItem":[]}
        elif path=="/x/v3/fav/resource/list":
            result={"medias":[{"bvid":VOD,"title":"Echo Fixture Song","duration":self.server.duration,"upper":{"mid":int(UID),"name":"Echo Fixture"}}],"has_more":False}
        else:
            try:super().do_GET()
            except OSError:pass
            return
        try:self.reply(json.dumps({"code":0,"data":result}).encode())
        except OSError:pass


def main():
    directory=Path(sys.argv[1]).resolve()
    directory.mkdir(parents=True,exist_ok=True)
    duration=int(sys.argv[2]) if len(sys.argv)>2 else 60
    with E2EFixture(fixtures(directory,duration),duration) as server:
        print(f"http://127.0.0.1:{server.server_port}",flush=True)
        server.serve_forever()


if __name__=="__main__":
    main()
