import type {Plan} from './types'

type Disposal=()=>void
type PlaybackOptions = {
  load:(signal:AbortSignal)=>Promise<Plan>; progressive?:(signal:AbortSignal)=>Promise<Plan>; offset:number; startPaused?:boolean; muted:boolean; volume:number; rate:number
  onSuppressed:(value:boolean)=>void; onFailure:()=>void; onPlan:(plan:Plan)=>void
}
export const mse=()=>!(/iPhone|iPad|iPod/.test(navigator.userAgent)||navigator.platform==='MacIntel'&&navigator.maxTouchPoints>1)
  && Boolean(window.MediaSource?.isTypeSupported('video/mp4; codecs="avc1.64001f"')
    && window.MediaSource?.isTypeSupported('audio/mp4; codecs="mp4a.40.2"'))
export const nativeHLS=()=>Boolean(document.createElement('video').canPlayType('application/vnd.apple.mpegurl'))
export const preferNativeHLS=()=>nativeHLS()&&(/iPhone|iPad|iPod/.test(navigator.userAgent)||navigator.vendor==='Apple Computer, Inc.')

class MediaController {
  private serial=0
  private active=new Map<string,{id:number;video:HTMLVideoElement;abort:AbortController;disposal:Disposal}>()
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
  attach(video:HTMLVideoElement,options:PlaybackOptions,tile?:string):Disposal{
    const key=tile||'primary'
    if(tile){this.clear('primary');this.clear(key)}
    else for(const previous of this.active.keys())this.clear(previous)
    const id=++this.serial
    const ctl=new AbortController()
    const lease={id,video,abort:ctl,disposal:()=>{}}
    this.active.set(key,lease)
    video.controls=false
    video.volume=options.volume
    video.muted=options.muted
    video.playbackRate=options.rate
    const current=()=>this.active.get(key)?.id===id&&!ctl.signal.aborted
    const start=async ()=>{
      const root=await options.load(ctl.signal)
      if (!current()) return
      let plans=[root,...root.fallbacks]
      let index=0
      let token=0
      let progressiveTried=false
      let liveRetries=0
      let resumeAt=options.offset
      const use=async():Promise<void>=>{
        if (!current()) return
        const generation=++token
        if(video.readyState>=2&&Number.isFinite(video.currentTime))resumeAt=video.currentTime
        try{lease.disposal()}catch{ /* The next adapter uses a detached video element. */ }
        video.pause()
        video.removeAttribute('src')
        video.load()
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
        const ready=()=>{
          if (!valid()||autoplayAttempted) return
          autoplayAttempted=true
          if (resumeAt>0&&Number.isFinite(video.duration)) video.currentTime=Math.min(resumeAt,Math.max(0,video.duration-0.01))
          if(options.startPaused)return
          void video.play().then(()=>{if(valid())options.onSuppressed(false)}).catch(err=>{
            if (!valid()||err.name==='AbortError') return
            if (err.name!=='NotAllowedError'){fallback();return}
            options.onSuppressed(true)
            video.muted=true
            void video.play().catch(()=>{})
          })
        }
        video.addEventListener('error',fallback)
        video.addEventListener('canplay',ready)
        const timeout=window.setTimeout(()=>{if(video.readyState<2)fallback()},16_000)
        let lastTime=video.currentTime
        let lastMoving=performance.now()
        const watchdog=window.setInterval(()=>{
          if(!valid()||plan.transport==='http'||plan.seek_model!=='live')return
          if(video.paused||document.hidden||video.currentTime>lastTime+.02){
            lastTime=video.currentTime
            lastMoving=performance.now()
          }else if(performance.now()-lastMoving>17_000)fallback()
        },2500)
        lease.disposal=()=>{
          clearTimeout(timeout)
          clearInterval(watchdog)
          video.removeEventListener('error',fallback)
          video.removeEventListener('canplay',ready)
          dispose()
        }
        try{
          if(plan.transport==='dash'){
            const dash=await import('dashjs')
            if(!valid())return
            const adapter=dash.MediaPlayer().create()
            dispose=()=>adapter.reset()
            adapter.updateSettings({streaming:{retryAttempts:{MPD:0,MediaSegment:1,InitializationSegment:1,IndexSegment:1}}})
            adapter.on(dash.MediaPlayer.events.ERROR,fallback)
            adapter.initialize(video,plan.media_handle,false)
          }else if(plan.transport==='ws-flv'||plan.transport==='http-flv'){
            const lib=(await import('mpegts.js')).default
            if(!valid())return
            if(plan.transport==='ws-flv'&&!lib.getFeatureList().mseLivePlayback){fallback();return}
            const endpoint=new URL(plan.media_handle,location.href)
            if(plan.transport==='ws-flv')endpoint.protocol=location.protocol==='https:'?'wss:':'ws:'
            const adapter=lib.createPlayer({type:'flv',isLive:plan.transport==='ws-flv',url:endpoint.href},{autoCleanupSourceBuffer:true,autoCleanupMaxBackwardDuration:15,autoCleanupMinBackwardDuration:8,liveBufferLatencyChasing:true})
            dispose=()=>adapter.destroy()
            adapter.on(lib.Events.ERROR,fallback)
            adapter.attachMediaElement(video)
            adapter.load()
          }else if(plan.transport==='hls'&&!preferNativeHLS()){
            const {default:Hls,FetchLoader}=await import('hls.js')
            if(!valid())return
            if(!Hls.isSupported()){fallback();return}
            const adapter=new Hls({loader:FetchLoader,backBufferLength:15,maxBufferLength:tile?9:30,maxMaxBufferLength:tile?15:60})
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
