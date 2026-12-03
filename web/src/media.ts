import type {Plan} from './types'

export type PlaybackStage='connecting'|'switching'|'playing'
type Disposal=()=>void
type PlaybackOptions = {
  load:(signal:AbortSignal)=>Promise<Plan>; progressive?:(signal:AbortSignal)=>Promise<Plan>; offset:number; startPaused?:boolean; live?:boolean; muted:boolean; volume:number; rate:number
  onSuppressed:(value:boolean)=>void; onFailure:()=>void; onPlan:(plan:Plan)=>void; onStatus?:(stage:PlaybackStage)=>void
}
export const mse=()=>!(/iPhone|iPad|iPod/.test(navigator.userAgent)||navigator.platform==='MacIntel'&&navigator.maxTouchPoints>1)
  && Boolean(window.MediaSource?.isTypeSupported('video/mp4; codecs="avc1.64001f"')
    && window.MediaSource?.isTypeSupported('audio/mp4; codecs="mp4a.40.2"'))
export const nativeHLS=()=>Boolean(document.createElement('video').canPlayType('application/vnd.apple.mpegurl'))
export const preferNativeHLS=()=>nativeHLS()&&(/iPhone|iPad|iPod/.test(navigator.userAgent)||navigator.vendor==='Apple Computer, Inc.')

let mpegtsMod:Promise<typeof import('mpegts.js')>|undefined
let hlsMod:Promise<typeof import('hls.js')>|undefined
let dashMod:Promise<typeof import('dashjs')>|undefined
const loadMpegts=()=>(mpegtsMod??=import('mpegts.js').catch(err=>{mpegtsMod=undefined;throw err}))
const loadHls=()=>(hlsMod??=import('hls.js').catch(err=>{hlsMod=undefined;throw err}))
const loadDash=()=>(dashMod??=import('dashjs').catch(err=>{dashMod=undefined;throw err}))
export function preloadPlayback(kind:'live'|'vod'){
  if(typeof document==='undefined')return
  if(kind==='live'){
    if(!preferNativeHLS())void loadMpegts().catch(()=>{})
  }else if(mse()){
    void loadDash().catch(()=>{})
  }
}

type Lease={id:number;video:HTMLVideoElement;abort:AbortController;disposal:Disposal;setChasing?:(enabled:boolean)=>void}

class MediaController {
  private serial=0
  private active=new Map<string,Lease>()
  private chasingPaused=new Set<string>()
  private clear(key:string){
    const old=this.active.get(key)
    this.active.delete(key)
    if (!old) return
    old.abort.abort()
    old.video.pause()
    try{old.disposal()}catch{ /* Detach the element even if the adapter is already closed. */ }
    old.video.removeAttribute('src')
    old.video.load()
  }
  solo(tile:string|undefined){
    for(const [key,lease] of this.active)if(key!=='primary')lease.video.muted=key!==tile
  }
  setLiveChasing(tile:string,enabled:boolean){
    if(enabled)this.chasingPaused.delete(tile)
    else this.chasingPaused.add(tile)
    this.active.get(tile)?.setChasing?.(enabled)
  }
  attach(video:HTMLVideoElement,options:PlaybackOptions,tile?:string):Disposal{
    const key=tile||'primary'
    if(tile){this.clear('primary');this.clear(key)}
    else for(const previous of this.active.keys())this.clear(previous)
    const id=++this.serial
    const ctl=new AbortController()
    const lease:Lease={id,video,abort:ctl,disposal:()=>{}}
    this.active.set(key,lease)
    video.controls=false
    video.volume=options.volume
    video.muted=options.muted
    video.defaultPlaybackRate=options.rate
    video.playbackRate=options.rate
    const current=()=>this.active.get(key)?.id===id&&!ctl.signal.aborted
    options.onStatus?.('connecting')
    if(tile||options.live)preloadPlayback('live')
    else if(options.live===false)preloadPlayback('vod')
    const start=async ()=>{
      const root=await options.load(ctl.signal)
      if (!current()) return
      let plans=[root,...root.fallbacks]
      let index=0
      let token=0
      let progressiveTried=false
      let liveRetries=0
      let resumeAt=options.offset
      let pausedIntent=Boolean(options.startPaused)
      let tearingDown=false
      const use=async():Promise<void>=>{
        if (!current()) return
        const generation=++token
        if(generation>1)options.onStatus?.('switching')
        if(generation>1&&video.readyState>=1&&Number.isFinite(video.currentTime))resumeAt=video.currentTime
        tearingDown=true
        try{lease.disposal()}catch{ /* The next adapter uses a detached video element. */ }
        lease.setChasing=undefined
        video.pause()
        video.removeAttribute('src')
        video.load()
        tearingDown=false
        let plan=plans[index++]
        if(!plan&&root.transport==='dash'&&options.progressive&&!progressiveTried){
          progressiveTried=true
          try{plan=await options.progressive(ctl.signal)}catch{if(current())options.onFailure();return}
        }
        if(!current()||token!==generation)return
        if(!plan&&root.seek_model==='live'&&liveRetries++===0){
          try{
            const renewed=await options.load(ctl.signal)
            if(!current()||token!==generation)return
            plans=[renewed,...renewed.fallbacks];index=0
            plan=plans[index++]
          }catch{if(current())options.onFailure();return}
        }
        if(!plan){options.onFailure();return}
        options.onPlan(plan)
        let dispose:Disposal=()=>{}
        let failed=false
        const valid=()=>current()&&token===generation
        const fallback=()=>{
          if (!valid()||failed) return
          failed=true
          void use()
        }
        let autoplayAttempted=false
        const onPlay=()=>{if(valid())pausedIntent=false}
        const onPause=()=>{if(valid()&&!tearingDown&&!video.ended&&video.readyState>0)pausedIntent=true}
        const onPlaying=()=>{if(valid()){pausedIntent=false;options.onStatus?.('playing')}}
        const ready=()=>{
          if (!valid()||autoplayAttempted) return
          autoplayAttempted=true
          if (resumeAt>0&&Number.isFinite(video.duration)&&(plan.transport!=='dash'||Math.abs(video.currentTime-resumeAt)>1)){
            video.currentTime=Math.min(resumeAt,Math.max(0,video.duration-0.01))
          }
          if(pausedIntent)return
          void video.play().then(()=>{if(valid()){options.onSuppressed(false);options.onStatus?.('playing')}}).catch(err=>{
            if (!valid()||err.name==='AbortError') return
            if (err.name!=='NotAllowedError'){fallback();return}
            options.onSuppressed(true)
            video.muted=true
            void video.play().then(()=>{if(valid())options.onStatus?.('playing')}).catch(()=>{})
          })
        }
        const liveSeek=plan.seek_model==='live'
        video.addEventListener('error',fallback)
        video.addEventListener('canplay',ready)
        video.addEventListener('play',onPlay)
        video.addEventListener('pause',onPause)
        video.addEventListener('playing',onPlaying)
        if(liveSeek){
          video.addEventListener('loadeddata',ready)
          video.addEventListener('ended',fallback)
        }
        const timeout=window.setTimeout(()=>{if(!autoplayAttempted)fallback()},7_000)
        let lastTime=video.currentTime
        let lastMoving=performance.now()
        const watchdog=window.setInterval(()=>{
          if(!valid()||plan.transport==='http'||plan.seek_model!=='live')return
          if(video.paused||document.hidden||video.currentTime>lastTime+.02){
            lastTime=video.currentTime
            lastMoving=performance.now()
          }else if(performance.now()-lastMoving>12_000)fallback()
        },2500)
        lease.disposal=()=>{
          clearTimeout(timeout)
          clearInterval(watchdog)
          video.removeEventListener('error',fallback)
          video.removeEventListener('canplay',ready)
          video.removeEventListener('play',onPlay)
          video.removeEventListener('pause',onPause)
          video.removeEventListener('playing',onPlaying)
          if(liveSeek){
            video.removeEventListener('loadeddata',ready)
            video.removeEventListener('ended',fallback)
          }
          lease.setChasing=undefined
          dispose()
        }
        try{
          if(plan.transport==='dash'){
            const dash=await loadDash()
            if(!valid())return
            const adapter=dash.MediaPlayer().create()
            dispose=()=>{
              adapter.off(dash.MediaPlayer.events.ERROR,fallback)
              adapter.destroy()
            }
            adapter.updateSettings({streaming:{retryAttempts:{MPD:0,MediaSegment:1,InitializationSegment:1,IndexSegment:1}}})
            adapter.on(dash.MediaPlayer.events.ERROR,fallback)
            if(resumeAt>0)adapter.initialize(video,plan.media_handle,false,resumeAt)
            else adapter.initialize(video,plan.media_handle,false)
          }else if(plan.transport==='ws-flv'||plan.transport==='http-flv'){
            const lib=(await loadMpegts()).default
            if(!valid())return
            if(plan.transport==='ws-flv'&&!lib.getFeatureList().mseLivePlayback){fallback();return}
            const endpoint=new URL(plan.media_handle,location.href)
            if(plan.transport==='ws-flv')endpoint.protocol=location.protocol==='https:'?'wss:':'ws:'
            const isLive=plan.transport==='ws-flv'
            const adapter=lib.createPlayer(
              {type:'flv',isLive,url:endpoint.href},
              {
                autoCleanupSourceBuffer:true,
                autoCleanupMaxBackwardDuration:15,
                autoCleanupMinBackwardDuration:8,
                ...(isLive?{
                  enableStashBuffer:false,
                  stashInitialSize:64*1024,
                  liveBufferLatencyChasing:true,
                  liveBufferLatencyMaxLatency:2.5,
                  liveBufferLatencyMinRemain:0.6,
                }:{liveBufferLatencyChasing:true}),
              },
            )
            if(isLive){
              const internal=adapter as unknown as {
                _player_engine?:{_config?:{liveBufferLatencyChasing?:boolean}}
                _config?:{liveBufferLatencyChasing?:boolean}
              }
              const cfg=internal._player_engine?._config??internal._config
              lease.setChasing=(enabled:boolean)=>{if(cfg)cfg.liveBufferLatencyChasing=enabled}
              if(this.chasingPaused.has(key))lease.setChasing(false)
            }
            dispose=()=>adapter.destroy()
            adapter.on(lib.Events.ERROR,fallback)
            adapter.attachMediaElement(video)
            adapter.load()
          }else if(plan.transport==='hls'&&!preferNativeHLS()){
            const {default:Hls,FetchLoader}=await loadHls()
            if(!valid())return
            if(!Hls.isSupported()){fallback();return}
            const adapter=new Hls({
              loader:FetchLoader,
              backBufferLength:15,
              maxBufferLength:tile?6:liveSeek?12:30,
              maxMaxBufferLength:tile?12:liveSeek?24:60,
              ...(liveSeek?{liveSyncDurationCount:2,liveMaxLatencyDurationCount:5,startFragPrefetch:true}:{}),
            })
            dispose=()=>adapter.destroy()
            adapter.on(Hls.Events.ERROR,(_,info)=>{if(info.fatal)fallback()})
            adapter.attachMedia(video)
            adapter.loadSource(plan.media_handle)
          }else{
            video.src=plan.media_handle
          }
        }catch{fallback()}
      }
      await use()
    }
    void start().catch(()=>{if(current())options.onFailure()})
    return ()=>{if(this.active.get(key)?.id===id)this.clear(key)}
  }
}
export const player = new MediaController()
