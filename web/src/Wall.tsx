import {useEffect,useLayoutEffect,useRef,useState} from 'react'
import {createPortal} from 'react-dom'
import {BookmarkPlus, CircleDot, ExternalLink, Grip, LayoutGrid, Maximize, MessageSquare, MessageSquareText, Minimize, Minus, MoreHorizontal, PanelRight, Plus, Radio, RefreshCw, Volume2, VolumeX, X} from 'lucide-react'
import {api,APIError,query} from './api'
import {Composer} from './M2Chat'
import {player,preferNativeHLS,preloadPlayback,type PlaybackStage} from './media'
import {parseRoomInput} from './roomInput'
import {Avatar,Empty,Modal,errorText,save,stored} from './ui'
import {correlate,lightQuality,validTileVolume} from './wallModel'
import type {Correlation} from './wallModel'
import type {Channel,Plan,Room,Status,ChatEvent} from './types'
import type {ChatEntry} from './Live'
import type {Key,T} from './i18n'
export type RoomCard={room_id:string;uid:string;name:string;title:string;avatar:string;live:boolean}
type Tile={room:RoomCard;hidden:boolean;danmaku?:boolean;x:number;y:number;w:number;h:number}
const qualityLabel=(qn:number,t:T)=>qn===10000?t('qualitySource'):qn===400?t('qualityBluRay'):qn===250?t('qualityHigh'):t('qualityFluent')
const liveAreas:[string,Key][]=[
 ['9','areaVtb'],['1','areaEnt'],['2','areaPC'],['3','areaMobile'],
 ['6','areaConsole'],['5','areaRadio'],['11','areaKnowledge'],['10','areaLife'],['13','areaEsports'],
]
const wallSession='echocast-wall-session'
export function restoreWall(generation:number):Tile[]{
 try{
  const data=JSON.parse(sessionStorage.getItem(wallSession)||'null')
  if(data?.generation!==generation||!Array.isArray(data.tiles))return []
  const tiles:Tile[]=[]
  for(const tile of data.tiles.slice(0,9)){
   if(typeof tile?.id!=='string'||!/^[1-9]\d{0,19}$/.test(tile.id)||tiles.some(t=>t.room.room_id===tile.id))continue
   if(![tile.x,tile.y,tile.w,tile.h].every(n=>typeof n==='number'&&n>=0&&n<=100)||!tile.w||!tile.h)continue
   const room:RoomCard={
    room_id:tile.id,
    name:typeof tile.name==='string'?tile.name:tile.id,
    uid:typeof tile.uid==='string'?tile.uid:'',
    title:'',
    avatar:'',
    live:false,
   }
   tiles.push({room,hidden:tile.hidden===true,danmaku:tile.danmaku!==false,x:tile.x,y:tile.y,w:tile.w,h:tile.h})
  }
  return tiles
 }catch{return []}
}
export function saveWall(generation:number,cards:Tile[]){
 const tiles=cards.map(({room,...tile})=>({...tile,id:room.room_id,name:room.name,uid:room.uid,live:room.live}))
 try{sessionStorage.setItem(wallSession,JSON.stringify({generation,tiles}))}catch{}
}
type Layout='adaptive'|'freeform'|'portrait'|'1'|'2'|'3'
const normalizeLayout=(raw:string):Layout=>{
 if(raw==='adaptive'||raw==='freeform'||raw==='portrait'||raw==='1'||raw==='2'||raw==='3')return raw
 if(raw==='4')return '2'
 if(raw==='6'||raw==='9')return '3'
 return 'adaptive'
}
type Feed=Record<string,ChatEntry[]>
interface Props{
 cards:Tile[];setCards:(set:(prev:Tile[])=>Tile[])=>void
 chat:Feed;auth:Status;t:T;focus:string;setFocus:(id:string)=>void
 channels?:Channel[];onAddChannel?:()=>void;onSaveChannel?:(room:RoomCard)=>Promise<void>
 onOpenDashboard?:(roomId:string)=>void;onOpenRecorder?:(roomId:string)=>void;onOpenLive?:(uid:string)=>void
}
const lanes=4
export function FloatingChat({events}:{events:ChatEvent[]}){
 const lines=events.filter(e=>e.type==='DANMU_MSG').slice(-10)
 return <div className="floating-chat" aria-hidden="true">{lines.map((e,i)=><span key={e.id||('seq'in e?String(e.seq):i+':'+e.timestamp)} style={{top:((i%lanes)*17+6)+'%'}}>
  {e.image?<img src={e.image} alt=""/>:e.text}
 </span>)}</div>
}
function LiveTile({tile,configured,active,index,stagger,selection,setSolo,focus,selected,hide,remove,toggleDanmaku,chat,t,gen,register,layout,drag,dragEnd,reposition,bringToFront,zIndex,onLiveChange,global,onOpenDashboard,onOpenRecorder,onOpenLive}:{
 tile:Tile;configured:boolean;active:number;index:number;stagger:boolean;selection:string;setSolo:(id:string)=>void;focus:()=>void;selected:boolean;hide:()=>void;remove:()=>void;toggleDanmaku:()=>void;chat:ChatEvent[];
 t:T;gen:number;register:(id:string,el:HTMLVideoElement|null)=>void;layout:Layout;drag:(id:string,e:React.DragEvent)=>void;dragEnd:()=>void;
 reposition:(id:string,e:React.PointerEvent,resize:boolean)=>void;bringToFront:()=>void;zIndex?:number;onLiveChange:(live:boolean)=>void;global:number|undefined;
 onOpenDashboard?:(roomId:string)=>void;onOpenRecorder?:(roomId:string)=>void;onOpenLive?:(uid:string)=>void
}){
 const video=useRef<HTMLVideoElement>(null)
 const wrapper=useRef<HTMLElement>(null)
 const moreButton=useRef<HTMLButtonElement>(null)
 const menuRef=useRef<HTMLDivElement>(null)
 const reconnectAt=useRef(0)
 const [serial,setSerial]=useState(0)
 const [refreshTick,setRefreshTick]=useState(0)
 const [quality,setQuality]=useState<number>()
 const [volume,setVolume]=useState(()=>validTileVolume(stored('wall-volume-'+tile.room.room_id,0)))
 const [error,setError]=useState('')
 const [status,setStatus]=useState(tile.room.live)
 const [statusKnown,setKnown]=useState(tile.room.live)
 const [stage,setStage]=useState<PlaybackStage|null>(null)
 const [buffering,setBuffering]=useState(false)
 const [full,setFull]=useState(false)
 const [menuOpen,setMenuOpen]=useState(false)
 const [menuPos,setMenuPos]=useState<React.CSSProperties>()
 const id=tile.room.room_id
 const qn=lightQuality(active,quality||global)
 const volumeRef=useRef(volume)
 volumeRef.current=volume
 const isSounding=selection===id&&volume>0
 useEffect(()=>{
  const controller=new AbortController()
  const load=async()=>{
   try{
    let live:boolean
    try{
     const room=await api<Room>('/live/status'+query({room_id:id}),'GET',undefined,controller.signal)
     live=room.live_status===1
    }catch(e){
     if(!(e instanceof APIError&&e.code==='room_not_configured'))throw e
     const found=await api<{rooms:RoomCard[]}>('/discovery/rooms'+query({source:'room',room_id:id}),'GET',undefined,controller.signal)
     const room=found.rooms.find(item=>item.room_id===id)
     if(!room)throw e
     live=room.live
    }
    if(!controller.signal.aborted){setStatus(live);setKnown(true);onLiveChange(live);setError(old=>old===t('streamError')?old:'')}
   }catch(e){if(!controller.signal.aborted)setError(errorText(e,t))}
  }
  void load()
  const timer=setInterval(()=>void load(),25_000)
  return()=>{controller.abort();clearInterval(timer)}
 },[id,gen,refreshTick])
 const latest=[...chat].reverse().find(e=>e.type==='LIVE'||e.type==='PREPARING')
 useEffect(()=>{if(latest){const live=latest.type==='LIVE';setStatus(live);setKnown(true);onLiveChange(live)}},[latest])
 useEffect(()=>{
  const onFull=()=>setFull(Boolean(wrapper.current&&document.fullscreenElement===wrapper.current))
  document.addEventListener('fullscreenchange',onFull)
  return()=>document.removeEventListener('fullscreenchange',onFull)
 },[])
 useLayoutEffect(()=>{
  if(!menuOpen||!moreButton.current)return
  const position=()=>{
   const rect=moreButton.current?.getBoundingClientRect()
   if(!rect)return
   const right=Math.max(8,Math.min(window.innerWidth-212,window.innerWidth-rect.right))
   if(rect.top>=220){
    setMenuPos({position:'fixed',right,bottom:Math.max(8,window.innerHeight-rect.top+6)})
   }else{
    setMenuPos({position:'fixed',right,top:Math.max(8,rect.bottom+6)})
   }
  }
  position()
  window.addEventListener('resize',position)
  window.addEventListener('scroll',position,true)
  document.addEventListener('fullscreenchange',position)
  return()=>{
   window.removeEventListener('resize',position)
   window.removeEventListener('scroll',position,true)
   document.removeEventListener('fullscreenchange',position)
  }
 },[menuOpen])
 useEffect(()=>{
  if(!menuOpen)return
  const onDown=(e:PointerEvent)=>{
   const target=e.target as Node|null
   if(target&&(wrapper.current?.contains(target)||menuRef.current?.contains(target)))return
   setMenuOpen(false)
  }
  const onKey=(e:KeyboardEvent)=>{if(e.code==='Escape')setMenuOpen(false)}
  window.addEventListener('pointerdown',onDown)
  window.addEventListener('keydown',onKey)
  return()=>{window.removeEventListener('pointerdown',onDown);window.removeEventListener('keydown',onKey)}
 },[menuOpen])
 useEffect(()=>{
  const el=video.current
  if(!el)return
  const onWait=()=>setBuffering(true)
  const onReady=()=>{setBuffering(false);setStage(null)}
  el.addEventListener('waiting',onWait)
  el.addEventListener('stalled',onWait)
  el.addEventListener('playing',onReady)
  el.addEventListener('loadeddata',onReady)
  return()=>{
   el.removeEventListener('waiting',onWait)
   el.removeEventListener('stalled',onWait)
   el.removeEventListener('playing',onReady)
   el.removeEventListener('loadeddata',onReady)
  }
 },[])
 useLayoutEffect(()=>{
  const el=video.current
  if(!el||!status){setStage(null);setBuffering(false);return}
  setError('');setBuffering(false);setStage('connecting')
  register(id,el)
  const stop=player.attach(el,{
   load:async signal=>{
    if(stagger&&index){
     await new Promise<void>((resolve,reject)=>{
      const timer=setTimeout(resolve,index*180)
      signal.addEventListener('abort',()=>{clearTimeout(timer);reject(new DOMException('cancelled','AbortError'))},{once:true})
     })
    }
    return api<Plan>('/live/playplan'+query({room_id:id,qn,native_hls:preferNativeHLS()?1:0}),'GET',undefined,signal)
   },live:true,offset:0,muted:selection!==id||volume===0,volume:volumeRef.current,rate:1,
   onFailure:()=>{setError(t('streamError'));setStage(null);setBuffering(false)},
   onPlan:()=>{},
   onStatus:next=>setStage(next==='playing'?null:next),
   onSuppressed:flag=>{if(flag&&el)el.muted=true},
  },id)
  return()=>{stop();register(id,null)}
 },[id,qn,serial,gen,status])
 useLayoutEffect(()=>{
  const el=video.current
  if(el){el.volume=volume;el.muted=selection!==id||volume===0}
 },[volume,selection,id])
 useEffect(()=>{
  if(selection===id&&volume===0){setVolume(.45);save('wall-volume-'+id,.45)}
 },[selection,id])
 const reconnect=()=>{
  const now=performance.now()
  if(now-reconnectAt.current<1200&&reconnectAt.current!==0)return
  reconnectAt.current=now;setSerial(v=>v+1)
 }
 const toggleSolo=()=>{
  if(isSounding){setSolo('');return}
  if(volume===0){setVolume(.45);save('wall-volume-'+id,.45)}
  setSolo(id)
 }
 const changeVolume=(v:number)=>{
  setVolume(v);save('wall-volume-'+id,v)
  if(v>0&&selection!==id)setSolo(id)
  else if(v===0&&selection===id)setSolo('')
 }
 const connecting=Boolean(status&&!error&&(stage==='connecting'||stage==='switching'||buffering))
 const tileClass='wall-tile'+(selected?' focused':'')+(isSounding?' is-sounding':'')+(!status?' is-offline':'')+(error?' has-error':'')+(connecting?' is-connecting':'')+(menuOpen?' menu-open':'')
 return <article ref={wrapper} className={tileClass} data-room={id}
  onPointerDown={()=>{if(layout==='freeform')bringToFront()}}
  style={layout==='freeform'?{left:tile.x+'%',top:tile.y+'%',width:tile.w+'%',height:tile.h+'%',zIndex}:undefined}>
  <video ref={video} playsInline muted={selection!==id||volume===0} preload="none"
   onClick={()=>{if(status&&!error)toggleSolo()}}
   onDoubleClick={focus}/>
  <div className="wall-tile-label">
   <button className="icon tile-danmaku" aria-label={t('overlayChat')} title={t('overlayChat')} aria-pressed={tile.danmaku!==false} onClick={toggleDanmaku}><MessageSquareText size={16}/></button>
   <button className="icon wall-grip" aria-label={t('move')} title={layout==='freeform'?t('freeformHint'):t('move')} draggable={layout!=='freeform'} onDragStart={e=>drag(id,e)} onDragEnd={dragEnd} onPointerDown={e=>{if(layout==='freeform'){bringToFront();reposition(id,e,false)}}}><Grip size={16}/></button>
   <strong>{tile.room.name||id}</strong>
   {isSounding&&<span className="tile-audio-badge">{t('audioOn')}</span>}
   <button className="icon tile-close" title={t('removeTile')} aria-label={t('removeTile')} onClick={remove}><X size={16}/></button>
  </div>
  {tile.danmaku!==false&&<FloatingChat events={chat}/>}
  {tile.danmaku!==false&&chat.at(-1)?.type==='room_capacity'&&<span className="tile-cap">{t('chatFull')}</span>}
  {(!status||error)?<div className="video-overlay has-actions">
   <span>{error||(statusKnown?t('offline'):t('check'))}</span>
   <div className="button-row">
    {error?<button type="button" onClick={reconnect}><RefreshCw size={14}/>{t('reconnect')}</button>:
     <button type="button" onClick={()=>setRefreshTick(n=>n+1)}><RefreshCw size={14}/>{t('refreshStatus')}</button>}
    <button type="button" onClick={remove}><X size={14}/>{t('closeOverlayTile')}</button>
   </div>
  </div>:connecting&&<div className="video-overlay">{stage==='switching'?t('switchingLine'):stage==='connecting'?t('connectingStream'):t('buffering')}</div>}
  <div className="wall-controls">
   <button className="icon" title={t('solo')} aria-label={t('solo')} aria-pressed={isSounding} onClick={toggleSolo}>{isSounding?<Volume2 size={16}/>:<VolumeX size={16}/>}</button>
   <button className="icon" title={t('spotlight')} aria-label={t('spotlight')} aria-pressed={selected} onClick={focus}><PanelRight size={16}/></button>
   <button className="icon" title={t('fullscreen')} aria-label={t('fullscreen')} onClick={()=>void (document.fullscreenElement?document.exitFullscreen():wrapper.current?.requestFullscreen())?.catch(()=>{})}>{full?<Minimize size={16}/>:<Maximize size={16}/>}</button>
   <button className="icon" title={t('minimize')} aria-label={t('minimize')} onClick={hide}><Minus size={16}/></button>
   <button className="icon wall-extra" title={t('reconnect')} aria-label={t('reconnect')} onClick={reconnect}><RefreshCw size={15}/></button>
   <input className="wall-extra" type="range" title={t('volume')+' '+Math.round(volume*100)+'%'} aria-label={t('volume')} min={0} max={1} step={.01} value={volume} onChange={e=>changeVolume(+e.target.value)}/>
   <select className="wall-extra" title={t('quality')} aria-label={t('quality')} value={quality||0} onChange={e=>setQuality(+e.target.value||undefined)}>
    <option value={0}>{t('quality')} · {qualityLabel(qn,t)}</option>
    {[10000,400,250,150].map(n=><option key={n} value={n}>{qualityLabel(n,t)}</option>)}
   </select>
   <button ref={moreButton} className="icon tile-more-trigger" title={t('moreActions')} aria-label={t('moreActions')} aria-expanded={menuOpen} onClick={()=>setMenuOpen(v=>!v)}><MoreHorizontal size={16}/></button>
  </div>
  {menuOpen&&createPortal(<div ref={menuRef} className="tile-more-menu" style={menuPos} onPointerDown={e=>e.stopPropagation()}>
   <label><span>{t('volume')} {Math.round(volume*100)}%</span><input type="range" aria-label={t('volume')} min={0} max={1} step={.01} value={volume} onChange={e=>changeVolume(+e.target.value)}/></label>
   <label><span>{t('quality')}</span><select aria-label={t('quality')} value={quality||0} onChange={e=>{setQuality(+e.target.value||undefined);setMenuOpen(false)}}>
    <option value={0}>{t('qualityAuto')} · {qualityLabel(qn,t)}</option>
    {[10000,400,250,150].map(n=><option key={n} value={n}>{qualityLabel(n,t)}</option>)}
   </select></label>
   <div className="button-row">
    <button type="button" className="compact" onClick={()=>{reconnect();setMenuOpen(false)}}><RefreshCw size={14}/>{t('reconnect')}</button>
    <a className="button compact" href={'https://live.bilibili.com/'+id} target="_blank" rel="noreferrer" onClick={()=>setMenuOpen(false)}><ExternalLink size={14}/>{t('openBili')}</a>
    {onOpenDashboard&&<button type="button" className="compact" onClick={()=>{setMenuOpen(false);onOpenDashboard(id)}}><MessageSquare size={14}/>{t('openInDashboard')}</button>}
    {onOpenRecorder&&<button type="button" className="compact" onClick={()=>{setMenuOpen(false);onOpenRecorder(id)}}><CircleDot size={14}/>{t('openInRecorder')}</button>}
    {configured&&tile.room.uid&&onOpenLive&&<button type="button" className="compact" onClick={()=>{setMenuOpen(false);onOpenLive(tile.room.uid)}}><Radio size={14}/>{t('openInLive')}</button>}
   </div>
  </div>,document.fullscreenElement||document.getElementById('portal')||document.body)}
  {layout==='freeform'&&<button className="wall-resize" title={t('fit')} aria-label={t('fit')} onPointerDown={e=>{bringToFront();reposition(id,e,true)}}>◢</button>}
 </article>
}
function Sync({rooms,videos,t}:{rooms:Tile[];videos:Map<string,HTMLVideoElement>;t:T}){
 const [a,setA]=useState(rooms[0]?.room.room_id||'')
 const [b,setB]=useState(rooms[1]?.room.room_id||'')
 const [result,setResult]=useState<Correlation>()
 const [progress,setProgress]=useState(0)
 const [roomHead,setHead]=useState([0,0])
 const [bothPlaying,setBothPlaying]=useState(true)
 const [syncingId,setSyncingId]=useState('')
 const slowed=useRef<{id:string;el:HTMLVideoElement}|undefined>(undefined)
 const stop=useRef(0)
 const buffer=(v?:HTMLVideoElement)=>{
  if(!v)return 0
  for(let i=0;i<v.buffered.length;i++)if(v.buffered.start(i)<=v.currentTime&&v.currentTime<=v.buffered.end(i))return v.buffered.end(i)-v.currentTime
  return 0
 }
 const releaseSlow=()=>{
  if(!slowed.current)return
  slowed.current.el.playbackRate=1
  player.setLiveChasing(slowed.current.id,true)
  slowed.current=undefined
  setSyncingId('')
 }
 useEffect(()=>{
  if(a===b||!a||!b){setResult(undefined);setProgress(0);return}
  const c=document.createElement('canvas');c.width=32;c.height=18
  const ctx=c.getContext('2d',{willReadFrequently:true})
  if(!ctx)return
  const samples:[(Float32Array|null)[],(Float32Array|null)[]]=[[],[]]
  let turn=0
  let priorA:HTMLVideoElement|undefined,priorB:HTMLVideoElement|undefined
  const resetSamples=()=>{samples[0]=[];samples[1]=[];setResult(undefined);setProgress(0);turn=0;releaseSlow()}
  const snap=(v?:HTMLVideoElement)=>{
   if(!v||v.readyState<2||v.paused)return null
   try{
    ctx.drawImage(v,0,0,32,18)
    const data=ctx.getImageData(0,0,32,18).data, out=new Float32Array(32*18)
    for(let i=0;i<out.length;i++)out[i]=.2126*data[i*4]+.7152*data[i*4+1]+.0722*data[i*4+2]
    return out
   }catch{return null}
  }
  const timer=setInterval(()=>{
   const first=videos.get(a),second=videos.get(b)
   if(first!==priorA||second!==priorB){
    priorA?.removeEventListener('emptied',resetSamples)
    priorB?.removeEventListener('emptied',resetSamples)
    priorA=first;priorB=second
    priorA?.addEventListener('emptied',resetSamples)
    priorB?.addEventListener('emptied',resetSamples)
    resetSamples()
   }
   const sA=snap(first),sB=snap(second)
   samples[0].push(sA);samples[1].push(sB)
   for(const list of samples)if(list.length>90)list.shift()
   if(slowed.current&&(performance.now()>stop.current||buffer(slowed.current.el)<.2||!slowed.current.el.isConnected)){
    releaseSlow()
   }
   if(++turn%10===0){
    setHead([buffer(first),buffer(second)])
    setBothPlaying(Boolean(sA&&sB))
    setProgress(samples[0].length)
    if(samples[0].length>=75)setResult(correlate(...samples))
   }
  },200)
  return()=>{
   clearInterval(timer)
   priorA?.removeEventListener('emptied',resetSamples)
   priorB?.removeEventListener('emptied',resetSamples)
   releaseSlow()
  }
 },[a,b,videos])
 const act=()=>{
  if(!result||Math.abs(result.lag)<.2)return
  const leaderId=result.lag>0?a:b
  const leader=videos.get(leaderId)
  if(!leader||buffer(leader)<.2)return
  releaseSlow()
  player.setLiveChasing(leaderId,false)
  slowed.current={id:leaderId,el:leader}
  setSyncingId(leaderId)
  leader.playbackRate=.9
  stop.current=performance.now()+Math.min(15_000,Math.abs(result.lag)*10_000)
 }
 const nudge=(id:string,delta:number)=>{
  const el=videos.get(id)
  if(!el||!el.buffered.length)return
  const from=el.buffered.start(0),to=el.buffered.end(el.buffered.length-1)
  el.currentTime=Math.max(from,Math.min(to-.1,el.currentTime+delta))
 }
 const nameOf=(id:string)=>rooms.find(r=>r.room.room_id===id)?.room.name||id
 const nameA=nameOf(a),nameB=nameOf(b)
 const sameRoom=Boolean(a&&b&&a===b)
 return <>
  <div className="button-row">{([[a,setA],[b,setB]] as const).map(([id,set],i)=><select key={i} aria-label={t('room')+' '+(i+1)} value={id} onChange={e=>{set(e.target.value);setResult(undefined);setProgress(0)}}>{rooms.map(row=><option key={row.room.room_id} value={row.room.room_id}>{row.room.name||row.room.room_id}</option>)}</select>)}</div>
  {sameRoom?<p role="alert">{t('syncSameRoom')}</p>:<>
   <p className="time-code">{t('headroom')} {nameA} {roomHead[0].toFixed(1)}s / {nameB} {roomHead[1].toFixed(1)}s</p>
   {!bothPlaying?<p className="subtle">{t('syncWaitPlay')}</p>:result?<p className="time-code">{t('leading')}：{result.lag>0?nameA:result.lag<0?nameB:'—'} · Δt {Math.abs(result.lag).toFixed(1)} s · {t('confidence')} {Math.round(result.confidence*100)}%</p>:
    <p>{progress<75?t('check')+' '+Math.floor(progress/5)+'/15 s':t('dissimilar')}</p>}
   <div className="button-row">
    <button className="primary" disabled={!result||Math.abs(result.lag)<.2||roomHead[result.lag>0?0:1]<.2} onClick={act}>{t('sync')}</button>
    {syncingId&&<button type="button" onClick={releaseSlow}>{t('syncResumeRate')}</button>}
    {([a,b] as const).map((id,i)=><span className="button-row" key={i}><strong>{i===0?nameA:nameB}</strong><button onClick={()=>nudge(id,-.5)}>−0.5 s</button><button onClick={()=>nudge(id,.5)}>+0.5 s</button></span>)}
   </div>
  </>}
 </>
}
export function Wall({cards,setCards,chat,auth,t,focus,setFocus,channels=[],onAddChannel,onSaveChannel,onOpenDashboard,onOpenRecorder,onOpenLive}:Props){
 const [layout,setLayout]=useState<Layout>(()=>normalizeLayout(stored('wall-layout','adaptive')))
 const soloKey='echocast-wall-solo-'+auth.account_gen
 const [solo,setSolo]=useState(()=>{
  try{
   const id=sessionStorage.getItem(soloKey)||''
   return cards.some(tile=>tile.room.room_id===id&&!tile.hidden)?id:''
  }catch{return ''}
 })
 const [hidden,setHidden]=useState(false)
 const [sync,setSync]=useState(false)
 const [collapse,setCollapse]=useState(false)
 const [input,setInput]=useState('')
 const [adding,setAdding]=useState(false)
 const [err,setErr]=useState('')
 const [savingRoom,setSavingRoom]=useState('')
 const [global,setGlobal]=useState<number>()
 const [source,setSource]=useState('configured')
 const [discover,setDiscover]=useState<RoomCard[]>([])
 const [discoverLoading,setDiscoverLoading]=useState(false)
 const [pages,setPages]=useState({page:1,more:false})
 const [parent,setParent]=useState('9')
 const [group,setGroup]=useState('vtbs')
 const [groups,setGroups]=useState<{revision:number;groups:string[];labels?:Record<string,string>}>()
 const [groupName,setGroupName]=useState('')
 const [groupIDs,setGroupIDs]=useState('')
 const [dragOver,setDragOver]=useState('')
 const [zOrder,setZOrder]=useState<string[]>([])
 const lastDiscoverScope=useRef('')
 const initialIds=useRef(new Set(cards.map(c=>c.room.room_id)))
 const videos=useRef(new Map<string,HTMLVideoElement>()).current
 const grid=useRef<HTMLDivElement>(null)
 const dragging=useRef('')
 const lastDrag=useRef(-Infinity)
 const active=cards.filter(v=>!v.hidden)
 const picked=active.find(v=>v.room.room_id===focus)
 const shownCount=active.length
 const report=(e:unknown)=>setErr(errorText(e,t))
 useEffect(()=>{preloadPlayback('live')},[])
 useEffect(()=>{
  if(hidden&&!cards.some(v=>v.hidden))setHidden(false)
 },[hidden,cards])
 const add=(room:RoomCard)=>{
  if(performance.now()-lastDrag.current<300)return
  if(cards.length>=9&&!cards.some(v=>v.room.room_id===room.room_id)){setErr(t('capNine'));return}
  setCards(prev=>{
   if(prev.some(v=>v.room.room_id===room.room_id))return prev.map(v=>v.room.room_id===room.room_id?{...v,hidden:false,room:{
    ...v.room,
    room_id:room.room_id||v.room.room_id,
    uid:room.uid||v.room.uid,
    name:room.name||v.room.name,
    title:room.title||v.room.title,
    avatar:room.avatar||v.room.avatar,
    live:room.live,
   }}:v)
   if(prev.length>=9)return prev
   let slot=prev.length
   for(let i=0;i<9;i++){
    const sx=(i%3)*33.333,sy=Math.floor(i/3)*33.333
    if(!prev.some(v=>!v.hidden&&Math.abs(v.x-sx)<5&&Math.abs(v.y-sy)<5)){slot=i;break}
   }
   return [...prev,{room,hidden:false,x:(slot%3)*33.333,y:Math.floor(slot/3)*33.333,w:33.333,h:33.333}]
  })
 }
 const channelsKey=channels.map(c=>c.uid).join(',')
 useEffect(()=>{
  const ctl=new AbortController()
  const scope=source+':'+(source==='recommended'?parent:source==='roster'?group:'')
  if(lastDiscoverScope.current!==scope){
   lastDiscoverScope.current=scope
   setDiscover([])
  }
  setDiscoverLoading(true)
  setErr('')
  void api<{rooms:RoomCard[];total?:number;page_size?:number;has_more?:boolean}>('/discovery/rooms'+query({source,page:pages.page,parent_area_id:parent,group}),'GET',undefined,ctl.signal)
   .then(result=>{
    if(ctl.signal.aborted)return
    setDiscover(result.rooms)
    setPages(v=>({...v,more:result.has_more??v.page*(result.page_size||50)<(result.total||0)}))
   })
   .catch(e=>{if(!ctl.signal.aborted)report(e)})
   .finally(()=>{if(!ctl.signal.aborted)setDiscoverLoading(false)})
  return()=>ctl.abort()
 },[source,pages.page,parent,group,auth.account_gen,channelsKey])
 useEffect(()=>{
  if(source!=='roster')return
  void api<{revision:number;groups:string[];labels?:Record<string,string>}>('/discovery/rosters').then(setGroups).catch(report)
 },[source])
 useEffect(()=>{
  try{sessionStorage.setItem(soloKey,solo)}catch{}
  player.solo(solo||undefined)
  return()=>player.solo(undefined)
 },[solo,soloKey])
 const setTile=(id:string,change:Partial<Tile>)=>{
  setCards(prev=>prev.map(v=>v.room.room_id===id?{...v,...change}:v))
  if(change.hidden){if(focus===id)setFocus('');if(solo===id)setSolo('')}
 }
 const updateTileLive=(id:string,live:boolean)=>{
  setCards(prev=>prev.some(v=>v.room.room_id===id&&v.room.live!==live)?prev.map(v=>v.room.room_id===id?{...v,room:{...v.room,live}}:v):prev)
 }
 const removeTile=(id:string)=>{
  setCards(prev=>prev.filter(v=>v.room.room_id!==id))
  if(focus===id)setFocus('')
  if(solo===id)setSolo('')
 }
 const bringToFront=(id:string)=>setZOrder(prev=>prev.at(-1)===id?prev:[...prev.filter(x=>x!==id),id])
 const resetFreeform=()=>{
  const visible=cards.filter(v=>!v.hidden)
  const cols=visible.length<=1?1:visible.length<=4?2:3
  const rows=Math.max(1,Math.ceil(visible.length/cols))
  const w=100/cols,h=100/rows
  let idx=0
  setCards(prev=>prev.map(tile=>{
   if(tile.hidden)return tile
   const col=idx%cols,row=Math.floor(idx/cols);idx++
   return {...tile,x:col*w,y:row*h,w,h}
  }))
 }
 const isConfigured=(room:RoomCard)=>channels.some(c=>c.room_id===room.room_id||(room.uid&&c.uid===room.uid))
 const saveChannel=async(room:RoomCard)=>{
  if(!onSaveChannel||savingRoom)return
  setSavingRoom(room.room_id);setErr('')
  try{await onSaveChannel(room)}
  catch(e){report(e)}
  finally{setSavingRoom('')}
 }
 const move=(id:string,e:React.PointerEvent,resize:boolean)=>{
  if(!grid.current)return
  e.preventDefault()
  const tile=cards.find(v=>v.room.room_id===id)
  if(!tile)return
  const g=grid.current.getBoundingClientRect()
  const px=e.clientX,py=e.clientY
  const drag=(event:PointerEvent)=>{
   const x=(event.clientX-px)/g.width*100,y=(event.clientY-py)/g.height*100
   if(resize)setTile(id,{w:Math.max(22,Math.min(100-tile.x,tile.w+x)),h:Math.max(22,Math.min(100-tile.y,tile.h+y))})
   else setTile(id,{x:Math.max(0,Math.min(100-tile.w,tile.x+x)),y:Math.max(0,Math.min(100-tile.h,tile.y+y))})
  }
  const done=()=>{lastDrag.current=performance.now();window.removeEventListener('pointermove',drag);window.removeEventListener('pointerup',done);window.removeEventListener('pointercancel',done)}
  window.addEventListener('pointermove',drag);window.addEventListener('pointerup',done);window.addEventListener('pointercancel',done)
 }
 const reorder=(to:string)=>{
  const from=dragging.current
  dragging.current=''
  setDragOver('')
  if(!from||from===to)return
  lastDrag.current=performance.now()
  setCards(before=>{
   const rest=before.filter(v=>v.room.room_id!==from),item=before.find(v=>v.room.room_id===from)
   if(item)rest.splice(before.findIndex(v=>v.room.room_id===to),0,item)
   return rest
  })
 }
 const submitRoom=async(e:React.FormEvent)=>{
  e.preventDefault()
  const parsed=parseRoomInput(input)
  if(!parsed){setErr(t('errRoomNotConfigured'));return}
  setAdding(true);setErr('')
  try{
   const r=await api<{rooms:RoomCard[]}>('/discovery/rooms'+query({source:'room',room_id:parsed}))
   if(r.rooms[0]){add(r.rooms[0]);setInput('')}
   else setErr(t('errNotFound'))
  }catch(error){report(error)}finally{setAdding(false)}
 }
 const fixed=Number(layout)
 return <main className="workbench wall-page">
  <header className="workspace-head"><h1><Radio size={26}/>{t('wall')}</h1><div className="button-row">
   <select aria-label={t('fit')} value={layout} onChange={e=>{const v=normalizeLayout(e.target.value);setLayout(v);save('wall-layout',v)}}>
    <option value="adaptive">{t('layoutAuto')}</option>
    <option value="1">{t('layoutSingle')}</option>
    <option value="2">{t('layoutTwo')}</option>
    <option value="3">{t('layoutThree')}</option>
    <option value="portrait">{t('layoutPortrait')}</option>
    <option value="freeform">{t('layoutFreeform')}</option>
   </select>
   {layout==='freeform'&&shownCount>0&&<button type="button" onClick={resetFreeform}><LayoutGrid size={15}/>{t('resetLayout')}</button>}
   <select aria-label={t('quality')} title={t('quality')} value={global||0} onChange={e=>setGlobal(+e.target.value||undefined)}>
    <option value={0}>{t('qualityAuto')} · {qualityLabel(lightQuality(shownCount,undefined),t)}</option>
    {[10000,400,250,150].map(n=><option key={n} value={n}>{qualityLabel(n,t)}</option>)}
   </select>
   {cards.some(v=>v.hidden)&&<button onClick={()=>setHidden(true)}>{t('hidden')} {cards.length-shownCount}</button>}
   <button disabled={shownCount<2} onClick={()=>setSync(true)}>{t('sync')}</button>
  </div></header>
  {err&&<p role="alert" className="notice">{err}<button onClick={()=>setErr('')}>{t('close')}</button></p>}
  <div className={'wall-body '+(collapse&&picked?'collapsed':'')}>
   {!(collapse&&picked)&&<aside className="surface discovery">
    <h2>{t('addRoom')}</h2>
    <form className="button-row" onSubmit={e=>void submitRoom(e)}>
     <input placeholder={t('roomOrLink')} aria-label={t('room')} value={input} disabled={adding} onChange={e=>setInput(e.target.value)}/>
     <button className="icon" title={t('addRoom')} aria-label={t('addRoom')} disabled={adding||!input.trim()}><Plus size={18}/></button>
    </form>
    <small className="subtle">{t('wallAddHint')}</small>
    {cards.length>0&&<div className="wall-active-list">
     <div className="section-title"><h3>{t('wallActive')}</h3><span className="counter">{cards.length}</span></div>
     {cards.map(tile=>{
      const id=tile.room.room_id
      const configured=isConfigured(tile.room)
      return <div className="wall-active-row" key={id}>
       <button type="button" className="wall-active-name quiet" style={{textAlign:'left',padding:'.2rem .3rem',minHeight:'32px',justifyItems:'start'}} onClick={()=>{if(tile.hidden)setTile(id,{hidden:false});setFocus(id);setSolo(id)}}>
        <strong>{tile.room.live&&<i className="live-dot"/>} {tile.room.name||id}</strong>
        <small>{tile.hidden?t('hidden'):id}</small>
       </button>
       <div className="button-row">
        {tile.hidden&&<button type="button" className="compact" onClick={()=>setTile(id,{hidden:false})}>{t('restore')}</button>}
        {!configured&&auth.can_control&&onSaveChannel&&<button type="button" className="compact" disabled={Boolean(savingRoom)} title={t('saveAsChannel')} onClick={()=>void saveChannel(tile.room)}><BookmarkPlus size={14}/>{savingRoom===id?t('savingChannel'):t('saveAsChannel')}</button>}
        {configured&&<span className="tag">{t('savedChannel')}</span>}
        {onOpenDashboard&&<button type="button" className="icon compact-icon" title={t('openInDashboard')} aria-label={t('openInDashboard')+' '+(tile.room.name||id)} onClick={()=>onOpenDashboard(id)}><MessageSquare size={13}/></button>}
        {onOpenRecorder&&<button type="button" className="icon compact-icon" title={t('openInRecorder')} aria-label={t('openInRecorder')+' '+(tile.room.name||id)} onClick={()=>onOpenRecorder(id)}><CircleDot size={13}/></button>}
        <button type="button" className="icon compact-icon" title={t('removeTile')} aria-label={t('removeTile')+' '+(tile.room.name||id)} onClick={()=>removeTile(id)}><X size={14}/></button>
       </div>
      </div>
     })}
    </div>}
    <select aria-label={t('source')} value={source} onChange={e=>{setSource(e.target.value);setPages({page:1,more:false})}}>
     {([['configured','myChannels'],['followed','followedLive'],['recommended','recommended'],['roster','rosters']] as [string,Key][]).map(([k,label])=><option key={k} value={k}>{t(label)}</option>)}
    </select>
    {source==='recommended'&&<select aria-label={t('category')} value={parent} onChange={e=>{setParent(e.target.value);setPages({page:1,more:false})}}>
     {liveAreas.map(([id,label])=><option key={id} value={id}>{t(label)}</option>)}
    </select>}
    {source==='roster'&&<><select aria-label={t('rosters')} value={group} onChange={e=>{setGroup(e.target.value);setPages({page:1,more:false})}}>{(groups?.groups||['vtbs']).map(name=><option key={name} value={name}>{name==='vtbs'?t('directory'):groups?.labels?.[name]||name}</option>)}</select>
     {auth.can_control&&<details><summary>{t('save')} · {t('rosters')}</summary>
      <input aria-label={t('title')} value={groupName} onChange={e=>setGroupName(e.target.value)}/>
      <textarea aria-label="UID" value={groupIDs} onChange={e=>setGroupIDs(e.target.value)}/>
      <button disabled={!groups||!groupName.trim()||!groupIDs.trim()} onClick={()=>void api('/discovery/rosters','POST',{expected_revision:groups!.revision,name:groupName,uids:groupIDs.split(/[\s,，]+/).filter(Boolean)})
       .then(()=>api<{revision:number;groups:string[];labels?:Record<string,string>}>('/discovery/rosters')).then(v=>{setGroups(v);setGroup(groupName);setPages({page:1,more:false});setGroupIDs('')}).catch(report)}>{t('save')}</button>
     </details>}
    </>}
    <div className={'discovery-results'+(discoverLoading?' is-loading':'')} aria-busy={discoverLoading}>
     {discoverLoading&&<p className="subtle" role="status">{t('check')}…</p>}
     {discover.map(c=>{
      const existing=cards.find(v=>v.room.room_id===c.room_id)
      return <button className="channel-card" key={c.room_id} onClick={()=>{
       if(existing){if(existing.hidden)setTile(c.room_id,{hidden:false});setFocus(c.room_id)}
       else add(c)
      }}><Avatar name={c.name} url={c.avatar} size={30}/><span><strong>{c.name}</strong><small>{c.title||c.room_id}</small></span>{c.live&&<i className="live-dot"/>}{existing?<span className="tag">{t('inWall')}</span>:<Plus size={15}/>}</button>
     })}
     {!discoverLoading&&!discover.length&&<p className="subtle">{t('noData')}</p>}</div>
    {source==='configured'&&auth.can_control&&onAddChannel&&<button type="button" onClick={onAddChannel}><Plus size={15}/>{t('addPermanentChannel')}</button>}
    {source!=='configured'&&<div className="button-row"><button disabled={discoverLoading||pages.page<2} onClick={()=>setPages(v=>({...v,page:v.page-1}))}>{t('previous')}</button><span>{pages.page}</span><button disabled={discoverLoading||!pages.more} onClick={()=>setPages(v=>({...v,page:v.page+1}))}>{t('next')}</button></div>}
   </aside>}
   <div className="wall-content">
    {layout==='freeform'&&shownCount>0&&<p className="subtle" style={{marginBottom:'.4rem'}}>{t('freeformHint')}</p>}
    {!shownCount?<Empty title={cards.length?t('allHidden'):t('addRoom')} detail={cards.length?undefined:t('wallAddHint')}>
     {cards.length>0?<button className="primary" onClick={()=>setCards(prev=>prev.map(v=>({...v,hidden:false})))}>{t('restore')}</button>:
      <div className="button-row">
       <button type="button" className="primary" onClick={()=>{setSource('recommended');setPages({page:1,more:false})}}>{t('recommended')}</button>
       {auth.can_control&&onAddChannel&&<button type="button" onClick={onAddChannel}><Plus size={15}/>{t('addPermanentChannel')}</button>}
      </div>}
    </Empty>:
     <div className={'wall-grid '+layout+(picked?' spotlight':'')} ref={grid} style={{'--wall-cols':fixed===1?1:fixed===2?2:fixed>=3?3:shownCount===1?1:shownCount<=4?2:3} as React.CSSProperties}>
      {active.map((tile,i)=>{
       const id=tile.room.room_id
       const zIdx=zOrder.indexOf(id)
       return <div className={'tile-slot'+(picked?.room.room_id===id?' is-spotlight':'')+(dragOver===id?' drag-over':'')} key={id}
        onDragEnter={e=>{e.preventDefault();if(dragging.current&&dragging.current!==id)setDragOver(id)}}
        onDragOver={e=>{e.preventDefault();if(dragging.current&&dragging.current!==id&&dragOver!==id)setDragOver(id)}}
        onDragLeave={e=>{if(!e.currentTarget.contains(e.relatedTarget as Node)&&dragOver===id)setDragOver('')}}
        onDrop={e=>{e.preventDefault();reorder(id)}}>
        <LiveTile tile={tile} configured={isConfigured(tile.room)} index={i} stagger={initialIds.current.has(id)} active={shownCount} t={t} gen={auth.account_gen} selection={solo} setSolo={setSolo}
         focus={()=>setFocus(focus===id?'':id)} selected={focus===id} hide={()=>setTile(id,{hidden:true})} remove={()=>removeTile(id)} toggleDanmaku={()=>setTile(id,{danmaku:tile.danmaku===false})} chat={chat[id]||[]} layout={layout}
         register={(id,el)=>{if(el)videos.set(id,el);else videos.delete(id)}} drag={(id,e)=>{dragging.current=id;e.dataTransfer.setData('text/plain',id)}} dragEnd={()=>{dragging.current='';setDragOver('')}}
         reposition={move} bringToFront={()=>bringToFront(id)} zIndex={zIdx>=0?zIdx+2:1} onLiveChange={live=>updateTileLive(id,live)} global={global}
         onOpenDashboard={onOpenDashboard} onOpenRecorder={onOpenRecorder} onOpenLive={onOpenLive}/>
       </div>
      })}
     </div>}
   </div>
   {picked&&<aside className="surface wall-chat">
    <div className="section-title"><h2>{picked.room.name} · {t('chat')}</h2><button className="icon" aria-label={t('close')} onClick={()=>setFocus('')}><X size={17}/></button></div>
    <button onClick={()=>setCollapse(!collapse)}>{collapse?t('restore'):t('minimize')} · {t('myChannels')}</button>
    <div className="chat-feed">{(chat[focus]||[]).slice(-100).map(e=>e.type==='DANMU_MSG'?<p className="chat-line" key={e.seq}><strong>{e.name}</strong> {e.text}</p>:e.type==='room_capacity'?<p key={e.seq}>{t('chatFull')}</p>:null)}</div>
    <Composer key={focus} room={focus} auth={auth} t={t}/>
   </aside>}
  </div>
  {hidden&&<Modal t={t} title={t('hidden')} onClose={()=>setHidden(false)}>{cards.filter(v=>v.hidden).map(tile=><div className="section-title" key={tile.room.room_id}><strong>{tile.room.name}</strong>
   <div className="button-row"><button onClick={()=>setTile(tile.room.room_id,{hidden:false})}>{t('restore')}</button><button className="danger" onClick={()=>removeTile(tile.room.room_id)}>{t('remove')}</button></div></div>)}</Modal>}
  {sync&&<Modal t={t} title={t('sync')} onClose={()=>setSync(false)}><Sync rooms={active} videos={videos} t={t}/></Modal>}
 </main>
}
export type {Tile}
