import {useEffect,useLayoutEffect,useRef,useState} from 'react'
import {ExternalLink, Grip, Maximize, MessageSquare, MessageSquareText, Minus, Plus, Radio, RefreshCw, Volume2, X} from 'lucide-react'
import {api,query} from './api'
import {Composer} from './M2Chat'
import {player,preferNativeHLS} from './media'
import {Avatar,Empty,Modal,errorText,save,stored} from './ui'
import {correlate,lightQuality,validTileVolume} from './wallModel'
import type {Correlation} from './wallModel'
import type {Plan,Room,Status,ChatEvent} from './types'
import type {ChatEntry} from './Live'
import type {Key,T} from './i18n'
export type RoomCard={room_id:string;uid:string;name:string;title:string;avatar:string;live:boolean}
type Tile={room:RoomCard;hidden:boolean;danmaku?:boolean;x:number;y:number;w:number;h:number}
type Layout='adaptive'|'freeform'|'portrait'|'1'|'2'|'4'|'6'|'9'
type Feed=Record<string,ChatEntry[]>
interface Props{
 cards:Tile[];setCards:(set:(prev:Tile[])=>Tile[])=>void
 chat:Feed;auth:Status;t:T;focus:string;setFocus:(id:string)=>void
}
const lanes=4
export function FloatingChat({events}:{events:ChatEvent[]}){
 const lines=events.filter(e=>e.type==='DANMU_MSG').slice(-10)
 return <div className="floating-chat" aria-hidden="true">{lines.map((e,i)=><span key={e.id||('seq'in e?String(e.seq):i+':'+e.timestamp)} style={{top:((i%lanes)*17+6)+'%'}}>
  {e.image?<img src={e.image} alt=""/>:e.text}
 </span>)}</div>
}
function LiveTile({tile,active,index,selection,select,focus,selected,hide,toggleDanmaku,chat,t,gen,register,layout,drag,reposition,global}:{
 tile:Tile;active:number;index:number;selection:string;select:(id:string)=>void;focus:()=>void;selected:boolean;hide:()=>void;toggleDanmaku:()=>void;chat:ChatEvent[];
 t:T;gen:number;register:(id:string,el:HTMLVideoElement|null)=>void;layout:Layout;drag:(id:string,e:React.DragEvent)=>void;
 reposition:(id:string,e:React.PointerEvent,resize:boolean)=>void;global:number|undefined
}){
 const video=useRef<HTMLVideoElement>(null)
 const wrapper=useRef<HTMLElement>(null)
 const reconnectAt=useRef(0)
 const [serial,setSerial]=useState(0)
 const [quality,setQuality]=useState<number>()
 const [volume,setVolume]=useState(()=>validTileVolume(stored('wall-volume-'+tile.room.room_id,0)))
 const [error,setError]=useState('')
 const [status,setStatus]=useState(tile.room.live)
 const [statusKnown,setKnown]=useState(tile.room.live)
 const [playback,setPlayback]=useState('')
 const id=tile.room.room_id
 const qn=lightQuality(active,quality||global)
 const volumeRef=useRef(volume)
 volumeRef.current=volume
 useEffect(()=>{
  const controller=new AbortController()
  const load=()=>void api<Room>('/live/status'+query({room_id:id}),'GET',undefined,controller.signal)
   .then(data=>{if(!controller.signal.aborted){setStatus(data.live_status===1);setKnown(true)}})
   .catch(()=>{if(!controller.signal.aborted)setError(t('error'))})
  load()
  const timer=setInterval(load,25_000)
  return()=>{controller.abort();clearInterval(timer)}
 },[id,gen])
 const latest=[...chat].reverse().find(e=>e.type==='LIVE'||e.type==='PREPARING')
 useEffect(()=>{if(latest)setStatus(latest.type==='LIVE')},[latest])
 useLayoutEffect(()=>{
  const el=video.current
  if(!el||!status)return
  setError('');setPlayback('')
  register(id,el)
  const stop=player.attach(el,{
   load:async signal=>{
    if(index){
     await new Promise<void>((resolve,reject)=>{
      const timer=setTimeout(resolve,index*180)
      signal.addEventListener('abort',()=>{clearTimeout(timer);reject(new DOMException('cancelled','AbortError'))},{once:true})
     })
    }
    return api<Plan>('/live/playplan'+query({room_id:id,qn,native_hls:preferNativeHLS()?1:0}),'GET',undefined,signal)
   },offset:0,muted:selection!==id||volume===0,volume:volumeRef.current,rate:1,
   onFailure:()=>setError(t('streamError')),onPlan:plan=>setPlayback(plan.transport),
   onSuppressed:flag=>{if(flag&&el)el.muted=true},
  },id)
  return()=>{stop();register(id,null)}
 },[id,qn,serial,gen,status])
 useLayoutEffect(()=>{
  const el=video.current
  if(el){el.volume=volume;el.muted=selection!==id||volume===0}
 },[volume,selection,id])
 const reconnect=()=>{
  const now=performance.now()
  if(now-reconnectAt.current<1200&&reconnectAt.current!==0)return
  reconnectAt.current=now;setSerial(v=>v+1)
 }
 return <article ref={wrapper} className={'wall-tile '+(selected?'focused':'')} data-room={id}
  style={layout==='freeform'?{left:tile.x+'%',top:tile.y+'%',width:tile.w+'%',height:tile.h+'%'}:undefined}>
  <video ref={video} playsInline muted={selection!==id||volume===0} preload="none" onClick={reconnect}/>
  <div className="wall-tile-label">
   <button className="icon tile-danmaku" aria-label={t('overlayChat')} title={t('overlayChat')} aria-pressed={tile.danmaku!==false} onClick={toggleDanmaku}><MessageSquareText size={16}/></button>
   <button className="icon wall-grip" aria-label={t('move')} draggable={layout!=='freeform'} onDragStart={e=>drag(id,e)} onPointerDown={e=>{if(layout==='freeform')reposition(id,e,false)}}><Grip size={16}/></button>
   <strong>{tile.room.name||id}</strong><small>{playback.toUpperCase()}</small>
  </div>
  {tile.danmaku!==false&&<FloatingChat events={chat}/>}
  {tile.danmaku!==false&&chat.at(-1)?.type==='room_capacity'&&<span className="tile-cap">{t('chatFull')}</span>}
  {(!status||error)&&<div className="video-overlay">{error||(statusKnown?t('offline'):t('check'))}</div>}
  <div className="wall-controls">
   <button className="icon" title={t('solo')} aria-label={t('solo')} aria-pressed={selection===id} onClick={()=>{if(volume===0){setVolume(.45);save('wall-volume-'+id,.45)}select(id)}}><Volume2 size={16}/></button>
   <button className="icon" title={t('spotlight')} aria-label={t('spotlight')} aria-pressed={selected} onClick={focus}><MessageSquare size={16}/></button>
   <button className="icon" title={t('fullscreen')} aria-label={t('fullscreen')} onClick={()=>void (document.fullscreenElement?document.exitFullscreen():wrapper.current?.requestFullscreen())?.catch(()=>{})}><Maximize size={16}/></button>
   <a className="button wall-external" href={'https://live.bilibili.com/'+id} target="_blank" rel="noreferrer" aria-label={t('openBili')}><ExternalLink size={16}/></a>
   <button className="icon" title={t('minimize')} aria-label={t('minimize')} onClick={hide}><Minus size={16}/></button>
   <button className="icon wall-extra" title={t('reconnect')} aria-label={t('reconnect')} onClick={reconnect}><RefreshCw size={15}/></button>
   <input className="wall-extra" type="range" aria-label={t('volume')} min={0} max={1} step={.01} value={volume} onChange={e=>{const v=+e.target.value;setVolume(v);save('wall-volume-'+id,v)}}/>
   <select className="wall-extra" aria-label={t('quality')} value={quality||0} onChange={e=>setQuality(+e.target.value||undefined)}>
    <option value={0}>{qn}</option>{[150,250,400,10000].map(n=><option key={n} value={n}>{n}</option>)}
   </select>
  </div>
  {layout==='freeform'&&<button className="wall-resize" aria-label={t('fit')} onPointerDown={e=>reposition(id,e,true)}>◢</button>}
 </article>
}
function Sync({rooms,videos,t}:{rooms:Tile[];videos:Map<string,HTMLVideoElement>;t:T}){
 const [a,setA]=useState(rooms[0]?.room.room_id||'')
 const [b,setB]=useState(rooms[1]?.room.room_id||'')
 const [result,setResult]=useState<Correlation>()
 const [progress,setProgress]=useState(0)
 const [roomHead,setHead]=useState([0,0])
 const slowed=useRef<HTMLVideoElement|undefined>(undefined)
 const stop=useRef(0)
 const buffer=(v?:HTMLVideoElement)=>{
  if(!v)return 0
  for(let i=0;i<v.buffered.length;i++)if(v.buffered.start(i)<=v.currentTime&&v.currentTime<=v.buffered.end(i))return v.buffered.end(i)-v.currentTime
  return 0
 }
 useEffect(()=>{
  if(a===b||!a||!b)return
  const c=document.createElement('canvas');c.width=32;c.height=18
  const ctx=c.getContext('2d',{willReadFrequently:true})
  if(!ctx)return
  const samples:[(Float32Array|null)[],(Float32Array|null)[]]=[[],[]]
  let turn=0
  let priorA:HTMLVideoElement|undefined,priorB:HTMLVideoElement|undefined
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
   if(first!==priorA||second!==priorB){samples[0]=[];samples[1]=[];priorA=first;priorB=second;setResult(undefined);turn=0}
   samples[0].push(snap(first));samples[1].push(snap(second))
   for(const list of samples)if(list.length>90)list.shift()
   if(slowed.current&&(performance.now()>stop.current||buffer(slowed.current)<.2||!slowed.current.isConnected)){
    slowed.current.playbackRate=1;slowed.current=undefined
   }
   if(++turn%10===0){
    setHead([buffer(first),buffer(second)])
    setProgress(samples[0].length)
    if(samples[0].length>=75)setResult(correlate(...samples))
   }
  },200)
  return()=>{clearInterval(timer);if(slowed.current)slowed.current.playbackRate=1;slowed.current=undefined}
 },[a,b,videos])
 const act=()=>{
  if(!result||Math.abs(result.lag)<.2)return
  const leader=videos.get(result.lag>0?a:b)
  if(!leader||buffer(leader)<.2)return
  if(slowed.current)slowed.current.playbackRate=1
  slowed.current=leader;leader.playbackRate=.9;stop.current=performance.now()+Math.min(15_000,Math.abs(result.lag)*10_000)
 }
 const nudge=(id:string,delta:number)=>{
  const el=videos.get(id)
  if(!el||!el.buffered.length)return
  const from=el.buffered.start(0),to=el.buffered.end(el.buffered.length-1)
  el.currentTime=Math.max(from,Math.min(to-.1,el.currentTime+delta))
 }
 return <>
  <div className="button-row">{([[a,setA],[b,setB]] as const).map(([id,set],i)=><select key={i} aria-label={t('room')+' '+(i+1)} value={id} onChange={e=>{set(e.target.value);setResult(undefined);setProgress(0)}}>{rooms.map(row=><option key={row.room.room_id} value={row.room.room_id}>{row.room.name}</option>)}</select>)}</div>
  <p className="time-code">{t('headroom')} {roomHead.map(v=>v.toFixed(1)+'s').join(' / ')}</p>
  {result?<p className="time-code">Δt {result.lag.toFixed(1)} s · {t('confidence')} {Math.round(result.confidence*100)}% · {t('leading')} {result.lag>0?'A':result.lag<0?'B':'—'}</p>:
   <p>{progress<75?t('check')+' '+Math.floor(progress/5)+'/15 s':t('dissimilar')}</p>}
  <div className="button-row"><button className="primary" disabled={!result||Math.abs(result.lag)<.2||roomHead[result.lag>0?0:1]<.2} onClick={act}>{t('sync')}</button>
   {[a,b].map((id,i)=><span className="button-row" key={i}>{i===0?'A':'B'}<button onClick={()=>nudge(id,-.5)}>−0.5 s</button><button onClick={()=>nudge(id,.5)}>+0.5 s</button></span>)}
  </div>
 </>
}
export function Wall({cards,setCards,chat,auth,t,focus,setFocus}:Props){
 const [layout,setLayout]=useState<Layout>(()=>stored('wall-layout','adaptive'))
 const [solo,setSolo]=useState('')
 const [hidden,setHidden]=useState(false)
 const [sync,setSync]=useState(false)
 const [collapse,setCollapse]=useState(false)
 const [input,setInput]=useState('')
 const [err,setErr]=useState('')
 const [global,setGlobal]=useState<number>()
 const [source,setSource]=useState('configured')
 const [discover,setDiscover]=useState<RoomCard[]>([])
 const [pages,setPages]=useState({page:1,more:false})
 const [parent,setParent]=useState('9')
 const [group,setGroup]=useState('vtbs')
 const [groups,setGroups]=useState<{revision:number;groups:string[];labels?:Record<string,string>}>()
 const [groupName,setGroupName]=useState('')
 const [groupIDs,setGroupIDs]=useState('')
 const videos=useRef(new Map<string,HTMLVideoElement>()).current
 const grid=useRef<HTMLDivElement>(null)
 const dragging=useRef('')
 const lastDrag=useRef(0)
 const active=cards.filter(v=>!v.hidden)
 const picked=active.find(v=>v.room.room_id===focus)
 const shownCount=active.length
 const report=(e:unknown)=>setErr(errorText(e,t))
 const add=(room:RoomCard)=>{
  if(performance.now()-lastDrag.current<300)return
  if(cards.find(v=>v.room.room_id===room.room_id)){setCards(prev=>prev.map(v=>v.room.room_id===room.room_id?{...v,hidden:false}:v));return}
  if(cards.length>=9){setErr(t('capNine'));return}
  const i=cards.length
  setCards(prev=>[...prev,{room,hidden:false,x:(i%3)*33.333,y:Math.floor(i/3)*33.333,w:33.333,h:33.333}])
 }
 useEffect(()=>{
  const ctl=new AbortController()
  void api<{rooms:RoomCard[];total?:number;page_size?:number;has_more?:boolean}>('/discovery/rooms'+query({source,page:pages.page,parent_area_id:parent,group}),'GET',undefined,ctl.signal)
   .then(result=>{if(!ctl.signal.aborted){setDiscover(result.rooms);setPages(v=>({...v,more:result.has_more??v.page*(result.page_size||50)<(result.total||0)}))}})
   .catch(e=>{if(!ctl.signal.aborted)report(e)})
  return()=>ctl.abort()
 },[source,pages.page,parent,group,auth.account_gen])
 useEffect(()=>{
  if(source!=='roster')return
  void api<{revision:number;groups:string[];labels?:Record<string,string>}>('/discovery/rosters').then(setGroups).catch(report)
 },[source])
 useEffect(()=>{player.solo(solo||undefined);return()=>player.solo(undefined)},[solo])
 const setTile=(id:string,change:Partial<Tile>)=>{
  setCards(prev=>prev.map(v=>v.room.room_id===id?{...v,...change}:v))
  if(change.hidden){if(focus===id)setFocus('');if(solo===id)setSolo('')}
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
  if(!from||from===to)return
  lastDrag.current=performance.now()
  setCards(before=>{
   const rest=before.filter(v=>v.room.room_id!==from),item=before.find(v=>v.room.room_id===from)
   if(item)rest.splice(before.findIndex(v=>v.room.room_id===to),0,item)
   return rest
  })
 }
 const fixed=Number(layout)
 return <main className="workbench wall-page">
  <header className="workspace-head"><h1><Radio size={26}/>{t('wall')}</h1><div className="button-row">
   <select aria-label={t('fit')} value={layout} onChange={e=>{const v=e.target.value as Layout;setLayout(v);save('wall-layout',v)}}>
    <option value="adaptive">{t('adaptive')}</option><option value="freeform">{t('freeform')}</option><option value="portrait">▯ {t('adaptive')}</option>
    {[1,2,4,6,9].map(n=><option key={n} value={n}>{n}</option>)}
   </select>
   <select aria-label={t('quality')} value={global||0} onChange={e=>setGlobal(+e.target.value||undefined)}><option value={0}>{lightQuality(shownCount,undefined)}</option>{[150,250,400,10000].map(n=><option key={n}>{n}</option>)}</select>
   {cards.some(v=>v.hidden)&&<button onClick={()=>setHidden(true)}>{t('hidden')} {cards.length-shownCount}</button>}
   <button disabled={shownCount<2} onClick={()=>setSync(true)}>{t('sync')}</button>
  </div></header>
  {err&&<p role="alert" className="notice">{err}<button onClick={()=>setErr('')}>{t('close')}</button></p>}
  <div className={'wall-body '+(collapse&&picked?'collapsed':'')}>
   {!(collapse&&picked)&&<aside className="surface discovery">
    <h2>{t('addRoom')}</h2>
    <form className="button-row" onSubmit={e=>{
     e.preventDefault()
     void api<{rooms:RoomCard[]}>('/discovery/rooms'+query({source:'room',room_id:input})).then(r=>{if(r.rooms[0])add(r.rooms[0]);setInput('')}).catch(report)
    }}><input placeholder={t('room')} aria-label={t('room')} value={input} onChange={e=>setInput(e.target.value)}/><button className="icon" aria-label={t('addRoom')} disabled={!input.trim()}><Plus size={18}/></button></form>
    <select aria-label={t('source')} value={source} onChange={e=>{setSource(e.target.value);setPages({page:1,more:false})}}>
     {([['configured','channels'],['followed','followedLive'],['recommended','recommended'],['roster','rosters']] as [string,Key][]).map(([k,label])=><option key={k} value={k}>{t(label)}</option>)}
    </select>
    {source==='recommended'&&<input type="number" min={1} aria-label={t('category')} value={parent} onChange={e=>{setParent(e.target.value);setPages({page:1,more:false})}}/>}
    {source==='roster'&&<><select aria-label={t('rosters')} value={group} onChange={e=>{setGroup(e.target.value);setPages({page:1,more:false})}}>{(groups?.groups||['vtbs']).map(name=><option key={name} value={name}>{name==='vtbs'?t('directory'):groups?.labels?.[name]||name}</option>)}</select>
     {auth.can_control&&<details><summary>{t('save')} · {t('rosters')}</summary>
      <input aria-label={t('title')} value={groupName} onChange={e=>setGroupName(e.target.value)}/>
      <textarea aria-label="UID" value={groupIDs} onChange={e=>setGroupIDs(e.target.value)}/>
      <button disabled={!groups||!groupName.trim()||!groupIDs.trim()} onClick={()=>void api('/discovery/rosters','POST',{expected_revision:groups!.revision,name:groupName,uids:groupIDs.split(/[\s,，]+/).filter(Boolean)})
       .then(()=>api<{revision:number;groups:string[];labels?:Record<string,string>}>('/discovery/rosters')).then(v=>{setGroups(v);setGroup(groupName);setPages({page:1,more:false});setGroupIDs('')}).catch(report)}>{t('save')}</button>
     </details>}
    </>}
    <div className="discovery-results">{discover.map(c=><button className="channel-card" key={c.room_id} onClick={()=>add(c)}><Avatar name={c.name} url={c.avatar} size={30}/><span><strong>{c.name}</strong><small>{c.title||c.room_id}</small></span>{c.live&&<i className="live-dot"/>}<Plus size={15}/></button>)}
     {!discover.length&&<p className="subtle">{t('noData')}</p>}</div>
    {source!=='configured'&&<div className="button-row"><button disabled={pages.page<2} onClick={()=>setPages(v=>({...v,page:v.page-1}))}>{t('previous')}</button><span>{pages.page}</span><button disabled={!pages.more} onClick={()=>setPages(v=>({...v,page:v.page+1}))}>{t('next')}</button></div>}
   </aside>}
   <div className="wall-content">
    {!shownCount?<Empty title={cards.length?t('allHidden'):t('addRoom')}>{cards.length>0&&<button onClick={()=>setCards(prev=>prev.map(v=>({...v,hidden:false})))}>{t('restore')}</button>}</Empty>:
     <div className={'wall-grid '+layout+(picked?' spotlight':'')} ref={grid} style={{'--wall-cols':fixed===1?1:fixed===2||fixed===4?2:fixed>=6?3:shownCount===1?1:shownCount<=4?2:3} as React.CSSProperties}>
      {active.map((tile,i)=>{
       const id=tile.room.room_id
       return <div className={'tile-slot '+(picked?.room.room_id===id?'is-spotlight':'')} key={id} onDragOver={e=>e.preventDefault()} onDrop={e=>{e.preventDefault();reorder(id)}}>
        <LiveTile tile={tile} index={i} active={shownCount} t={t} gen={auth.account_gen} selection={solo} select={v=>setSolo(k=>k===v?'':v)}
         focus={()=>setFocus(focus===id?'':id)} selected={focus===id} hide={()=>setTile(id,{hidden:true})} toggleDanmaku={()=>setTile(id,{danmaku:tile.danmaku===false})} chat={chat[id]||[]} layout={layout}
         register={(id,el)=>{if(el)videos.set(id,el);else videos.delete(id)}} drag={(id,e)=>{dragging.current=id;e.dataTransfer.setData('text/plain',id)}}
         reposition={move} global={global}/>
       </div>
      })}
     </div>}
   </div>
   {picked&&<aside className="surface wall-chat">
    <div className="section-title"><h2>{picked.room.name} · {t('chat')}</h2><button className="icon" aria-label={t('close')} onClick={()=>setFocus('')}><X size={17}/></button></div>
    <button onClick={()=>setCollapse(!collapse)}>{collapse?t('restore'):t('minimize')} · {t('channels')}</button>
    <div className="chat-feed">{(chat[focus]||[]).slice(-100).map(e=>e.type==='DANMU_MSG'?<p className="chat-line" key={e.seq}><strong>{e.name}</strong> {e.text}</p>:e.type==='room_capacity'?<p key={e.seq}>{t('chatFull')}</p>:null)}</div>
    <Composer key={focus} room={focus} auth={auth} t={t}/>
   </aside>}
  </div>
  {hidden&&<Modal t={t} title={t('hidden')} onClose={()=>setHidden(false)}>{cards.filter(v=>v.hidden).map(tile=><div className="section-title" key={tile.room.room_id}><strong>{tile.room.name}</strong>
   <div className="button-row"><button onClick={()=>setTile(tile.room.room_id,{hidden:false})}>{t('restore')}</button><button onClick={()=>setCards(prev=>prev.filter(v=>v.room.room_id!==tile.room.room_id))}>{t('remove')}</button></div></div>)}</Modal>}
  {sync&&<Modal t={t} title={t('sync')} onClose={()=>setSync(false)}><Sync rooms={active} videos={videos} t={t}/></Modal>}
 </main>
}
export type {Tile}
