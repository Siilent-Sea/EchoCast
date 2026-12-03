import {useEffect,useLayoutEffect,useRef,useState,type ReactNode,type RefObject} from 'react'
import {Maximize, Minimize, Pause, Play, Volume2, VolumeX, RefreshCw, PictureInPicture2, SlidersHorizontal, PanelsTopLeft} from 'lucide-react'
import {createPortal} from 'react-dom'
import {player,type PlaybackStage} from './media'
import {save,stored} from './ui'
import {timestamp,type Plan} from './types'
import type {T} from './i18n'
import type {Loop} from './playbackOrder'
export type {Loop} from './playbackOrder'

const qualityText=(qn:number,live:boolean,t:T)=>{
  if(live)return qn===10000?t('qualitySource'):qn===400?t('qualityBluRay'):qn===250?t('qualityHigh'):t('qualityFluent')
  return qn>=120?'4K':qn>=80?'1080p':qn>=64?'720p':qn>=32?'480p':'360p'
}

export interface Controls {play:()=>void; mute:()=>void; volume:(n:number)=>void; seek:(n:number)=>void; seekSeconds:(seconds:number)=>void; fullscreen:()=>void}
interface Props {
  source?:{key:string;offset:number;load:(signal:AbortSignal,quality:number,fresh?:boolean)=>Promise<Plan>}
  audioScope?:'local'|'radio'|'live'|'recorder'|'playlist'; live?:boolean; defaultMuted:boolean; theater:boolean; onTheater?:()=>void; t:T
  heading:string; subtitle?:string; children?:ReactNode; offline?:string
  controls:RefObject<Controls|null>; video:RefObject<HTMLVideoElement|null>
  onTime?:(sec:number)=>void; onEnded?:()=>void; onScrub?:()=>void; onPause?:(pause:boolean)=>void; progressive?:(signal:AbortSignal,quality:number)=>Promise<Plan>
  energy?:number[]; startPaused?:boolean; auto?:boolean; setAuto?:(value:boolean)=>void; loop?:Loop; setLoop?:(value:Loop)=>void
}
function ControlsPopover({anchor,variant,children,keepOpen,closeLater}:{anchor:HTMLButtonElement;variant:'player-pop'|'volume-pop';children:ReactNode;keepOpen?:()=>void;closeLater?:()=>void}){
  const [bounds,setBounds]=useState(()=>anchor.getBoundingClientRect())
  useLayoutEffect(()=>{
    const reposition=()=>setBounds(anchor.getBoundingClientRect())
    reposition()
    window.addEventListener('resize',reposition)
    window.addEventListener('scroll',reposition,true)
    document.addEventListener('fullscreenchange',reposition)
    return ()=>{
      window.removeEventListener('resize',reposition)
      window.removeEventListener('scroll',reposition,true)
      document.removeEventListener('fullscreenchange',reposition)
    }
  },[anchor])
  const parent=document.fullscreenElement||anchor.closest('dialog')||document.getElementById('portal')!
  const volume=variant==='volume-pop'
  return createPortal(<div className={variant+' player-layer'} onPointerEnter={keepOpen} onPointerLeave={closeLater}
    style={{position:'fixed',zIndex:25,bottom:Math.max(6,window.innerHeight-bounds.top+4),
      ...(volume?{left:Math.max(8,bounds.left)}:{right:Math.max(8,window.innerWidth-bounds.right)})}}>{children}</div>,parent)
}
export function Player(p:Props){
  const {source,t,video,controls}=p
  const stage=useRef<HTMLDivElement>(null)
  const rail=useRef<HTMLDivElement>(null)
  const [quality,qualitySet]=useState(p.live?10000:80)
  const [serial,setSerial]=useState(0)
  const [loaded,setLoaded]=useState<Plan>()
  const audioScope=p.audioScope||'local'
  const [volume,setVolume]=useState(()=>{const v=stored(audioScope+'-volume',stored('volume',0.75));return Number.isFinite(v)&&v>=0&&v<=1?v:0.75})
  const [muted,setMuted]=useState(()=>stored(audioScope+'-muted',stored('muted',p.defaultMuted)))
  const [suppressed,setSuppressed]=useState(false)
  const [rate,setRate]=useState(1)
  const [mirror,setMirror]=useState(false)
  const [fit,setFit]=useState<'contain'|'cover'>('contain')
  const [playing,setPlaying]=useState(false)
  const [time,setTime]=useState(0)
  const [duration,setDuration]=useState(0)
  const [buffer,setBuffer]=useState(0)
  const [hover,setHover]=useState<number>()
  const [failure,setFailure]=useState(false)
  const [buffering,setBuffering]=useState(false)
  const [stageState,setStageState]=useState<PlaybackStage|null>(null)
  const [veil,setVeil]=useState(false)
  const [full,setFull]=useState(false)
  const [options,setOptions]=useState(false)
  const [volumeOpen,setVolumeOpen]=useState(false)
  const closeVolume=useRef(0)
  const offset=useRef(source?.offset||0)
  const reloadState=useRef<{key:string;paused:boolean}|undefined>(undefined)
  const advance=useRef(false)
  const scrub=useRef<{id:number;time:number;frame:number;cleanup:()=>void}|null>(null)
  const latest=useRef(p)
  const optionsButton=useRef<HTMLButtonElement>(null)
  const volumeButton=useRef<HTMLButtonElement>(null)
  useEffect(()=>{
    if(!options&&!volumeOpen)return
    const escape=(e:KeyboardEvent)=>{
      if(e.code!=='Escape'||document.querySelector('dialog[open]')||e.isComposing)return
      if(e.target instanceof HTMLElement&&e.target.closest('input,textarea,select,[contenteditable]'))return
      e.stopImmediatePropagation()
      setOptions(false);setVolumeOpen(false)
    }
    const outside=(e:PointerEvent)=>{if(e.target instanceof Element&&!e.target.closest('.player-layer')&&!stage.current?.contains(e.target)){setOptions(false);setVolumeOpen(false)}}
    window.addEventListener('keydown',escape,true)
    window.addEventListener('pointerdown',outside)
    return()=>{window.removeEventListener('keydown',escape,true);window.removeEventListener('pointerdown',outside)}
  },[options,volumeOpen])
  useLayoutEffect(()=>{latest.current=p})
  useLayoutEffect(()=>{offset.current=source?.offset||0},[source?.key,source?.offset])
  useLayoutEffect(()=>{
    if(!source||!video.current){setStageState(null);return}
    setFailure(false);setBuffering(false);setLoaded(undefined);setSuppressed(false);setStageState('connecting')
    advance.current=false
    setTime(offset.current);setBuffer(0);setHover(undefined)
    const v=video.current
    const reloading=reloadState.current?.key===source.key?reloadState.current:undefined
    reloadState.current=undefined
    return player.attach(v,{
      load:signal=>source.load(signal,quality,Boolean(reloading)), live:Boolean(p.live), startPaused:reloading?.paused??p.startPaused,progressive:p.progressive?signal=>p.progressive!(signal,quality):undefined,offset:offset.current,muted,volume,rate,
      onSuppressed:setSuppressed,onFailure:()=>{setFailure(true);setBuffering(false);setStageState(null)},onPlan:setLoaded,
      onStatus:next=>setStageState(next==='playing'?null:next),
    })
  },[source?.key,quality,serial])
  useEffect(()=>{if(video.current){video.current.volume=volume;video.current.muted=muted||suppressed;video.current.defaultPlaybackRate=rate;video.current.playbackRate=rate}},[volume,muted,suppressed,rate,video])
  useEffect(()=>{
    const v=video.current
    if(!v)return
    let show=0,hide=0,shown=0
    const waiting=()=>{
      clearTimeout(hide);clearTimeout(show)
      if(shown&&performance.now()-shown<400)return
      show=window.setTimeout(()=>{shown=performance.now();setBuffering(true)},250)
    }
    const ready=()=>{
      clearTimeout(show);clearTimeout(hide)
      hide=window.setTimeout(()=>{shown=0;setBuffering(false)},Math.max(0,400-(performance.now()-shown)))
      setStageState(null)
      setVeil(false)
    }
    const finish=()=>{
      if(advance.current||!latest.current.source)return
      advance.current=true
      latest.current.onEnded?.()
    }
    const times=()=>{
      if(scrub.current)return
      const d=Number.isFinite(v.duration)?v.duration:0
      setTime(v.currentTime);setDuration(d)
      if(v.buffered.length)setBuffer(v.buffered.end(v.buffered.length-1))
      if(v.readyState>=2)latest.current.onTime?.(v.currentTime)
      if(!v.paused&&!latest.current.live&&d>0&&v.currentTime>0&&d-v.currentTime<0.12&&!v.seeking)finish()
    }
    const play=()=>{setPlaying(true);latest.current.onPause?.(false);ready()}
    const pause=()=>{setPlaying(false);if(!v.ended&&v.readyState>0&&!advance.current)latest.current.onPause?.(true)}
    const fullscreen=()=>setFull(Boolean(document.fullscreenElement))
    const listeners={waiting,stalled:waiting,playing:play,pause,canplay:ready,loadeddata:ready,timeupdate:times,durationchange:times,progress:times,ended:finish}
    for(const [name,fn] of Object.entries(listeners))v.addEventListener(name,fn)
    document.addEventListener('fullscreenchange',fullscreen)
    return ()=>{
      clearTimeout(show);clearTimeout(hide);clearTimeout(closeVolume.current)
      scrub.current?.cleanup()
      for(const [name,fn] of Object.entries(listeners))v.removeEventListener(name,fn)
      document.removeEventListener('fullscreenchange',fullscreen)
    }
  },[video])
  useEffect(()=>{
    if(!veil)return
    const timer=setTimeout(()=>setVeil(false),1500)
    return ()=>clearTimeout(timer)
  },[veil,serial])
  const playAction=()=>{
    const v=video.current
    if(!v||!source)return
    if(v.paused){if(v.ended)advance.current=false;void v.play().catch(()=>setSuppressed(true))}
    else v.pause()
  }
  const isMuted=muted||suppressed||volume===0
  const muteAction=()=>{
    const next=!isMuted
    setMuted(next);setSuppressed(false);save(audioScope+'-muted',next)
    if(!next&&volume===0){setVolume(0.75);save(audioScope+'-volume',0.75);if(video.current)video.current.volume=0.75}
    if(video.current)video.current.muted=next
  }
  const changeVolume=(value:number)=>{
    const n=Math.min(1,Math.max(0,value))
    setVolume(n);save(audioScope+'-volume',n)
    if(n>0&&(muted||suppressed)){
      setMuted(false);setSuppressed(false);save(audioScope+'-muted',false)
      if(video.current)video.current.muted=false
    }
  }
  const seek=(seconds:number)=>{
    const v=video.current
    if(!v||p.live||!Number.isFinite(v.duration))return
    p.onScrub?.()
    advance.current=false
    v.currentTime=Math.max(0,Math.min(v.duration,seconds))
  }
  const fullAction=()=>{
    if(document.fullscreenElement){void document.exitFullscreen().catch(()=>{});return}
    if(stage.current?.requestFullscreen)void stage.current.requestFullscreen().catch(()=>{})
    else (video.current as (HTMLVideoElement&{webkitEnterFullscreen?:()=>void})|null)?.webkitEnterFullscreen?.()
  }
  useLayoutEffect(()=>{
    controls.current={play:playAction,mute:muteAction,volume:delta=>changeVolume(volume+delta),
      seek:delta=>seek((video.current?.currentTime||0)+(video.current?.duration||0)*delta),
      seekSeconds:seconds=>seek((video.current?.currentTime||0)+seconds),fullscreen:fullAction}
    return ()=>{controls.current=null}
  })
  const reload=(qn?:number)=>{
    if(!source)return
    const v=video.current
    reloadState.current={key:source.key,paused:v&&v.readyState>=1?v.paused:Boolean(p.startPaused)}
    offset.current=p.live?0:v&&v.readyState>=1?v.currentTime:source.offset
    setVeil(true)
    if(qn!==undefined)qualitySet(qn)
    setSerial(n=>n+1)
  }
  const percent=(n:number)=>duration>0?Math.max(0,Math.min(100,n/duration*100)):0
  const drag=(e:React.PointerEvent<HTMLDivElement>)=>{
    if(p.live||!duration||e.button!==0||scrub.current)return
    e.preventDefault()
    const el=rail.current!
    const rect=el.getBoundingClientRect()
    const id=e.pointerId
    const seconds=(x:number)=>Math.max(0,Math.min(1,(x-rect.left)/rect.width))*duration
    const state={id,time:seconds(e.clientX),frame:0,cleanup:()=>{}}
    const move=(event:PointerEvent)=>{
      if(event.pointerId!==id)return
      state.time=seconds(event.clientX)
      cancelAnimationFrame(state.frame)
      state.frame=requestAnimationFrame(()=>setTime(state.time))
    }
    const commit=(event:PointerEvent)=>{if(event.pointerId===id){state.time=seconds(event.clientX);state.cleanup();seek(state.time);setTime(state.time)}}
    const cancel=(event:PointerEvent)=>{if(event.pointerId===id)state.cleanup()}
    state.cleanup=()=>{
      cancelAnimationFrame(state.frame)
      window.removeEventListener('pointermove',move);window.removeEventListener('pointerup',commit);window.removeEventListener('pointercancel',cancel)
      scrub.current=null
    }
    scrub.current=state
    setTime(state.time)
    el.setPointerCapture(id)
    window.addEventListener('pointermove',move);window.addEventListener('pointerup',commit);window.addEventListener('pointercancel',cancel)
  }
  const energy=p.energy||[]
  const peak=Math.max(1,...energy)
  const spark=energy.reduce((path,level,i)=>{
    if(level<0)return path
    return path+(i===0||energy[i-1]<0?'M':'L')+ (1000*i/Math.max(1,energy.length-1)).toFixed(1)+','+(30-28*level/peak).toFixed(1)+' '
  },'')
  const connecting=Boolean(source&&!p.offline&&!failure&&!playing&&(stageState==='connecting'||stageState==='switching'))
  const fallbackQuality=p.live?150:32
  return <div className="player" ref={stage}>
    <video ref={video} playsInline preload="auto" controls={false} style={{objectFit:fit,transform:mirror?'scaleX(-1)':undefined}} onClick={playAction}/>
    {p.offline?<div className="video-overlay">{p.offline}</div>:
      failure?<div className="video-overlay has-actions">
        <span>{t('streamError')}</span>
        <div className="button-row">
          <button type="button" className="primary" onClick={()=>reload()}><RefreshCw size={14}/>{t('retry')}</button>
          {quality!==fallbackQuality&&<button type="button" onClick={()=>reload(fallbackQuality)}>{qualityText(fallbackQuality,Boolean(p.live),t)}</button>}
        </div>
      </div>:
      stageState==='switching'?<div className="video-overlay">{t('switchingLine')}</div>:
      connecting?<div className="video-overlay">{p.live?t('connectingStream'):t('buffering')}</div>:
      (buffering||veil)?<div className="video-overlay">{t('buffering')}</div>:null}
    <div className="player-top"><span className="onair"><i/>{p.subtitle||(p.live?t('liveNow'):'REPLAY')}</span><strong>{p.heading}</strong></div>
    {p.children}
    {!p.offline&&source&&playing&&isMuted&&<button type="button" className="muted-pill" onClick={()=>{
      setMuted(false);setSuppressed(false);save(audioScope+'-muted',false)
      if(volume===0){setVolume(0.75);save(audioScope+'-volume',0.75);if(video.current)video.current.volume=0.75}
      if(video.current){video.current.muted=false;if(video.current.paused)void video.current.play().catch(()=>setSuppressed(true))}
    }}><VolumeX size={15}/>{t('mutedHint')}</button>}
    {!p.offline&&source&&!failure&&!connecting&&(suppressed||(!playing&&!p.startPaused&&time===0&&!buffering))&&<button type="button" className="player-start" onClick={()=>{
      setMuted(false);setSuppressed(false);save(audioScope+'-muted',false)
      if(volume===0){setVolume(0.75);save(audioScope+'-volume',0.75);if(video.current)video.current.volume=0.75}
      if(video.current){video.current.muted=false;void video.current.play().catch(()=>setSuppressed(true))}
    }}><Play size={19}/>{t('enter')}</button>}
    <div className="control-panel">
      {!p.live&&<div className="scrub" ref={rail} tabIndex={0} role="slider" aria-label={t('seekForward')} aria-valuemin={0} aria-valuemax={Math.floor(duration)} aria-valuenow={Math.floor(time)}
        onPointerMove={e=>{
          if(e.pointerType==='touch'||!duration)return
          const bounds=e.currentTarget.getBoundingClientRect()
          if(bounds.width>0)setHover(Math.max(0,Math.min(1,(e.clientX-bounds.left)/bounds.width)))
        }}
        onPointerLeave={()=>setHover(undefined)} onPointerCancel={()=>setHover(undefined)}
        onPointerDown={drag} onKeyDown={e=>{if(e.key==='ArrowLeft'||e.key==='ArrowRight'){e.preventDefault();seek(time+(e.key==='ArrowLeft'?-5:5))}}}>
        {spark&&<svg className="energy-spark" viewBox="0 0 1000 32" preserveAspectRatio="none" role="img" aria-label={t('energy')}><path d={spark} vectorEffect="non-scaling-stroke"/></svg>}
        {hover!==undefined&&duration>0&&<output className="scrub-tooltip" aria-hidden="true" style={{left:'clamp(2rem, '+(hover*100)+'%, calc(100% - 2rem))'}}>{timestamp(hover*duration)}</output>}
        <i style={{width:percent(buffer)+'%'}}/><b style={{width:percent(time)+'%'}}/><span style={{left:percent(time)+'%'}}/>
      </div>}
      <div className="player-controls">
        <button className="icon" title={t(playing?'pause':'play')} aria-label={t(playing?'pause':'play')} onClick={playAction}>{playing?<Pause size={19}/>:<Play size={19}/>}</button>
        <div className="volume-group" onPointerEnter={()=>{clearTimeout(closeVolume.current);setVolumeOpen(true)}} onPointerLeave={()=>{closeVolume.current=window.setTimeout(()=>setVolumeOpen(false),190)}}>
          <button ref={volumeButton} className="icon" title={t(isMuted?'unmute':'mute')} aria-label={t(isMuted?'unmute':'mute')} onClick={()=>{muteAction();setVolumeOpen(true)}}>{isMuted?<VolumeX size={19}/>:<Volume2 size={19}/>}</button>
          {volumeOpen&&volumeButton.current&&<ControlsPopover anchor={volumeButton.current} variant="volume-pop" keepOpen={()=>clearTimeout(closeVolume.current)} closeLater={()=>{closeVolume.current=window.setTimeout(()=>setVolumeOpen(false),190)}}><span>{Math.round(volume*100)}%</span><input aria-label={t('volume')} type="range" min={0} max={1} step={0.01} value={volume} onChange={e=>changeVolume(+e.target.value)}/></ControlsPopover>}
        </div>
        {!p.live&&<span className="time-code">{timestamp(time)} <span>/ {timestamp(duration)}</span></span>}
        <span className="flex-spacer"/>
        <button className="icon" title={t('reload')} aria-label={t('reload')} onClick={()=>reload()} disabled={!source}><RefreshCw size={17}/></button>
        <select className="player-select" aria-label={t('quality')} title={p.live?t('qualityHint'):t('quality')} value={quality} onChange={e=>reload(+e.target.value)}>
          {(p.live?[[10000,t('qualitySource')],[400,t('qualityBluRay')],[250,t('qualityHigh')],[150,t('qualityFluent')]]:[[120,'4K'],[80,'1080p'],[64,'720p'],[32,'480p'],[16,'360p']]).map(([n,label])=><option value={n} key={n}>{label}</option>)}
        </select>
        <button ref={optionsButton} className="icon" title={t('settings')} aria-label={t('settings')} onClick={()=>setOptions(v=>!v)} aria-expanded={options}><SlidersHorizontal size={17}/></button>
        {document.pictureInPictureEnabled&&<button className="icon" aria-label={t('pip')} title={t('pip')} onClick={()=>{if(document.pictureInPictureElement)void document.exitPictureInPicture();else void video.current?.requestPictureInPicture().catch(()=>{})}}><PictureInPicture2 size={18}/></button>}
        {p.onTheater&&<button className="icon" aria-label={t('theater')} title={t('theater')} onClick={p.onTheater}><PanelsTopLeft size={19}/></button>}
        <button className="icon" aria-label={t('fullscreen')} title={t('fullscreen')} onClick={fullAction}>{full?<Minimize size={19}/>:<Maximize size={19}/>}</button>
      </div>
      {options&&optionsButton.current&&<ControlsPopover anchor={optionsButton.current} variant="player-pop">
        {!p.live&&<label>{t('rate')}<select value={rate} onChange={e=>setRate(+e.target.value)}>{[0.5,0.75,1,1.25,1.5,1.75,2].map(n=><option key={n} value={n}>{n}x</option>)}</select></label>}
        <label>{t('mirror')}<input type="checkbox" checked={mirror} onChange={e=>setMirror(e.target.checked)}/></label>
        <label>{t('fit')}<select value={fit} onChange={e=>setFit(e.target.value as typeof fit)}><option value="contain">{t('fitContain')}</option><option value="cover">{t('fitCover')}</option></select></label>
        {p.setAuto&&<label>{t('autoAdvance')}<input type="checkbox" checked={p.auto} onChange={e=>p.setAuto?.(e.target.checked)}/></label>}
        {p.setLoop&&<label>{t('loop')}<select value={p.loop} onChange={e=>p.setLoop?.(e.target.value as Loop)}><option value="off">{t('loopOff')}</option><option value="single">{t('loopSingle')}</option><option value="list">{t('loopList')}</option><option value="random">{t('loopRandom')}</option></select></label>}
        {loaded&&<small>{t('quality')} · {qualityText(loaded.quality,Boolean(p.live),t)}{loaded.degraded?' · '+t('cooldown'):''}</small>}
      </ControlsPopover>}
    </div>
  </div>
}
