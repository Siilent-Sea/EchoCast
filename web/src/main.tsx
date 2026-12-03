import {StrictMode,useEffect,useMemo,useRef,useState} from 'react'
import {createRoot} from 'react-dom/client'
import {createPortal} from 'react-dom'
import {Activity, ChevronDown, Ellipsis, Globe2, Keyboard, Moon, Plus, ScanLine, Sun} from 'lucide-react'
import {api,APIError,query,status as loadStatus} from './api'
import {translator,type Locale,type T} from './i18n'
import {useEvents} from './events'
import {formatKeyCode} from './roomInput'
import {Guide} from './Guide'
import {UpdateDialog} from './UpdateDialog'
import {WorkspaceNav} from './WorkspaceNav'
import {Playlist} from './Playlist'
import {Wall,restoreWall,saveWall,type RoomCard,type Tile} from './Wall'
import {Dashboard} from './Dashboard'
import {Recorder} from './Recorder'
import {Social,StatusDrawer} from './Social'
import {Insights} from './Insights'
import {Live,type ChatEntry} from './Live'
import {Welcome,AddChannel,QR} from './Onboarding'
import {Radio,type RadioEdit,type RadioResume} from './Radio'
import {About,Diagnostics,LocalBrowser,Settings,shortcutActions,views} from './Settings'
import {Avatar,Empty,Mark,Modal,errorText,save,stored} from './ui'
import type {Controls} from './Player'
import type {Capabilities,Channel,ChatEvent,Profile,Revision,Room,Settings as Config,Status,Update,View} from './types'
import './style.css'

declare const __ECHOCAST_BUILD_TIME__:string
type Screen=View|'onboarding'
type Overlay='add'|'import'|'qr'|'qrImport'|'local'|'diagnostics'|'update'|'shortcutHelp'|null
const hashView=()=>views.find(v=>'#'+v===location.hash)
const independentViews=['playlist','wall','dashboard','recorder','insights','settings','about'] as const
const availableWithoutChannel=(view:View)=>independentViews.some(item=>item===view)
const pairAtLoad=new URLSearchParams(location.hash.slice(1)).get('pair')||''
if(pairAtLoad)history.replaceState(null,'',location.pathname+location.search)

function Switcher({channels,active,mode,liveByUID,t,onPick,onBrowse,onAdd,canAdd,open,setOpen}:{
 channels:Channel[];active:string[];mode:Config['switcher'];liveByUID:Record<string,boolean>;t:T;onPick:(uid:string,isolate:boolean)=>void;
 onBrowse:()=>void;onAdd?:()=>void;canAdd?:boolean;open:boolean;setOpen:(value:boolean)=>void
}){
 const anchor=useRef<HTMLButtonElement>(null)
 const panel=useRef<HTMLDivElement>(null)
 const [pos,setPos]=useState({x:0,y:0})
 const [blend,setBlend]=useState(active.length>1)
 useEffect(()=>{if(active.length>1)setBlend(true)},[active.length])
 const display=()=>{const r=anchor.current?.getBoundingClientRect();if(r)setPos({x:r.left,y:r.bottom});setOpen(true)}
 useEffect(()=>{
  if(!open)return
  const raf=requestAnimationFrame(()=>panel.current?.querySelector<HTMLElement>('button')?.focus())
  const click=(e:PointerEvent)=>{if(!panel.current?.contains(e.target as Node)&&!anchor.current?.contains(e.target as Node))setOpen(false)}
  const update=()=>{const r=anchor.current?.getBoundingClientRect();if(r)setPos({x:r.left,y:r.bottom})}
  window.addEventListener('pointerdown',click);window.addEventListener('resize',update)
  return()=>{cancelAnimationFrame(raf);window.removeEventListener('pointerdown',click);window.removeEventListener('resize',update)}
 },[open])
 const current=channels.find(c=>c.uid===active[0])
 return <div className="switcher">
  <button type="button" ref={anchor} className="switcher-trigger" aria-label={t('switcher')} aria-expanded={open}
    onClick={()=>{if(open)setOpen(false);else display()}}>
   {mode==='dots'?<span className="dot-strip">{channels.slice(0,8).map(c=><i key={c.uid} className={'channel-dot '+(active.includes(c.uid)?'active':'')} style={{backgroundColor:c.accent}}/>)}</span>:current&&<Avatar name={current.alias} url={current.face} size={22}/>}
   <span className="switcher-label">{current?.alias||t('onboarding')}</span>
   {current&&liveByUID[current.uid]&&<span className="live-dot" aria-label={t('liveNow')}/>}
   {active.length>1&&<span className="tag">+{active.length-1}</span>}
   <ChevronDown size={15} aria-hidden="true"/>
  </button>
  {open&&createPortal(<div ref={panel} className={'switcher-panel '+mode} style={{left:Math.max(8,Math.min(pos.x,innerWidth-(mode==='grid'?384:285))),top:pos.y+6}}
    onKeyDown={e=>{if(e.key==='Escape'){e.preventDefault();e.stopPropagation();setOpen(false);anchor.current?.focus()}}}>
   {channels.length>1&&<div className="switcher-head" style={{gridColumn:'1/-1',display:'flex',justifyContent:'space-between',alignItems:'center',gap:'.35rem'}}>
    <button type="button" className="compact" aria-pressed={blend} onClick={()=>{
     if(blend&&active.length>1)onPick(active[0],true)
     setBlend(v=>!v)
    }}>{t('blendMode')}{active.length>1?' · '+active.length:''}</button>
   </div>}
   {channels.map(c=><button type="button" key={c.uid} className={'channel-card '+(active.includes(c.uid)?'selected':'')}
    onClick={()=>{
     if(blend){onPick(c.uid,false)}
     else{onPick(c.uid,true);setOpen(false);anchor.current?.focus()}
    }} onContextMenu={e=>{e.preventDefault();onPick(c.uid,true);setBlend(false);setOpen(false);anchor.current?.focus()}} aria-pressed={active.includes(c.uid)}>
    {mode==='dots'?<i className="channel-dot" style={{backgroundColor:c.accent}}/>:<Avatar name={c.alias} url={c.face} size={30}/>}
    <strong>{c.alias}</strong>{liveByUID[c.uid]&&<span className="live-dot" aria-label={t('liveNow')}/>}
   </button>)}
   <div className="switcher-actions">
    {canAdd&&onAdd&&<button type="button" className="primary" onClick={()=>{setOpen(false);onAdd()}}><Plus size={15}/>{t('add')}</button>}
    <button type="button" className="switcher-browse" onClick={()=>{setOpen(false);onBrowse()}}>{t('onboarding')}</button>
   </div>
  </div>,document.getElementById('portal')!)}
 </div>
}

function App(){
 const [locale,setLocale]=useState<Locale>(()=>document.documentElement.lang==='zh-Hant'?'zh-Hant':'zh-Hans')
 const [theme,setTheme]=useState<'light'|'dark'>(()=>document.documentElement.dataset.theme==='light'?'light':'dark')
 const t=useMemo(()=>translator(locale),[locale])
 const [auth,setAuth]=useState<Status>()
 const [pairRequired,setPairRequired]=useState(false)
 const [token,setToken]=useState(pairAtLoad)
 const [settings,setSettings]=useState<Config>()
 const [channels,setChannels]=useState<Channel[]>([])
 const [capability,setCapability]=useState<Capabilities>()
 const [screen,setScreen]=useState<Screen>('onboarding')
 const [welcome,setWelcome]=useState(true)
 const [ready,setReady]=useState(false)
 const [uids,setUIDs]=useState<string[]>(()=>{try{return JSON.parse(sessionStorage.getItem('echo-uids')||'[]')}catch{return []}})
 const [latest,setLatest]=useState<{uids:string;value:Revision}>()
 const [pinned,setPinned]=useState<{uids:string;value:Revision}>()
 const [jump,setJump]=useState<RadioEdit>()
 const [overlay,setOverlay]=useState<Overlay>(null)
 const overlayRef=useRef<Overlay>(null)
 overlayRef.current=overlay
 const [switchOpen,setSwitchOpen]=useState(false)
 const [more,setMore]=useState(false)
 const [stopped,setStopped]=useState(false)
 const [theater,setTheater]=useState(false)
 const [left,setLeft]=useState(true)
 const [right,setRight]=useState(true)
 const [chatOpen,setChatOpen]=useState(()=>stored('chat-open',true))
 const [annotationOpen,setAnnotation]=useState(false)
 const [banner,setBanner]=useState('')
 const [revisionTick,refreshRevision]=useState(0)
 const [checking,setChecking]=useState(true)
 const [cooldown,setCooldown]=useState(0)
 const [update,setUpdate]=useState<Update>()
 const [updateError,setUpdateError]=useState('')
 const [liveRooms,setLiveRooms]=useState<Record<string,Room>>({})
 const [liveByUID,setLiveByUID]=useState<Record<string,boolean>>({})
 const [liveError,setLiveError]=useState('')
 const [liveTick,setLiveTick]=useState(0)
 const [chat,setChat]=useState<ChatEntry[]>([])
 const [wall,setWall]=useState<Tile[]>([])
 const [wallFocus,setWallFocus]=useState('')
 const [roomFeed,setRoomFeed]=useState<Record<string,ChatEntry[]>>({})
 const [chosenRoom,setChosenRoom]=useState('')
 const [pendingRecorderRoom,setPendingRecorderRoom]=useState('')
 const [pendingPlaylistURL,setPendingPlaylistURL]=useState('')
 const [recorderChange,setRecorderChange]=useState(0)
 const [catalogPending,setCatalogPending]=useState<string[]>([])
 const [drawer,setDrawer]=useState(false)
 const [stopPending,setStopPending]=useState(false)
 const seq=useRef(0)
 const statusSequence=useRef(0)
 const capabilitiesRequest=useRef<Promise<Capabilities>|null>(null)
 const refreshingTools=useRef(false)
 const shortcutTrigger=useRef<HTMLButtonElement>(null)
 const reloadSequence=useRef(0)
 const updateChecked=useRef(false)
 const updateRequest=useRef(0)
 const header=useRef<HTMLElement>(null)
 const controls=useRef<Controls|null>(null)
 const mark=useRef<(()=>void)|null>(null)
 const resync=useRef<(()=>void)|null>(null)
 const radioResume=useRef(new Map<string,RadioResume>())
 const random=useRef<(()=>void)|null>(null)
 const authGeneration=useRef(-1)
 const report=(err:unknown)=>setBanner(errorText(err,t))
 const applyAuth=(s:Status)=>{
  if(authGeneration.current!==s.account_gen){
   authGeneration.current=s.account_gen
   setWall(restoreWall(s.account_gen));setWallFocus('');setChosenRoom('');setPendingRecorderRoom('');setPendingPlaylistURL('')
   setChat([]);setRoomFeed({});radioResume.current.clear()
  }
  setAuth(s);setPairRequired(false);setCooldown(Math.max(s.main_cooldown_sec,s.live_cooldown_sec))
 }
 useEffect(()=>{
  if(auth)saveWall(auth.account_gen,wall)
 },[auth?.account_gen,wall])
 const refreshStatus=async(silent=false)=>{
  const request=++statusSequence.current
  if(!silent)setChecking(true)
  try{
   const s=await loadStatus()
   if(request!==statusSequence.current)return
   applyAuth(s)
  }catch(e){
   if(request!==statusSequence.current)return
   if(e instanceof APIError&&e.status===401){setPairRequired(true);setAuth(undefined)}else report(e)
  }finally{if(request===statusSequence.current&&!silent)setChecking(false)}
 }
 const reload=async(refreshTools=false)=>{
  if(!capabilitiesRequest.current||refreshTools){
   capabilitiesRequest.current=api<Capabilities>('/capabilities').catch(error=>{capabilitiesRequest.current=null;throw error})
  }
  const request=++reloadSequence.current
  const [cfg,list,cap]=await Promise.all([api<Config>('/settings'),api<Channel[]>('/channels'),capabilitiesRequest.current])
  if(request!==reloadSequence.current)return
  setSettings(cfg);setChannels(list);setCapability(cap)
  setUIDs(current=>{
   const selected=current.filter(uid=>list.some(c=>c.uid===uid))
   return selected.length?selected:list.length?[list.find(c=>c.uid===cfg.default_channel)?.uid||list[0].uid]:[]
  })
  if(!list.length){
   setScreen(v=>['radio','live','epg','social'].includes(v)?'onboarding':v)
   setPinned(undefined)
  }
 }
 useEffect(()=>{void refreshStatus()},[])
 useEffect(()=>{
  if(!auth)return
  const timer=setInterval(()=>void refreshStatus(true),30_000)
  const countdown=setInterval(()=>setCooldown(v=>Math.max(0,v-1)),1000)
  return()=>{clearInterval(timer);clearInterval(countdown)}
 },[!!auth])
 useEffect(()=>{
  if(!auth)return
  void reload().then(()=>setReady(true)).catch(report)
 },[auth?.account_gen])
 useEffect(()=>{
  if(!ready||!settings||!welcome)return
  const hash=hashView()
  const manualWelcome=sessionStorage.getItem('echo-welcome')==='1'
  const next=hash||(!manualWelcome&&channels.length>0?settings.startup_view:undefined)
  if(next&&(channels.length||availableWithoutChannel(next))){
   setWelcome(false);setScreen(next)
   if(!hash)history.replaceState(null,'',location.pathname+location.search+'#'+next)
  }
 },[ready,channels.length,settings?.startup_view,welcome])
 useEffect(()=>{
  if(!header.current)return
  const observer=new ResizeObserver(entries=>document.documentElement.style.setProperty('--echocast-header-h',(entries[0].borderBoxSize?.[0]?.blockSize||header.current?.offsetHeight||68)+'px'))
  observer.observe(header.current)
  return()=>observer.disconnect()
 },[ready,pairRequired])
 useEffect(()=>{
  const jumpHash=()=>{const next=hashView();if(next){
   setScreen(channels.length||availableWithoutChannel(next)?next:'onboarding')
   setWelcome(false);setTheater(false);setAnnotation(false)
  }}
  window.addEventListener('hashchange',jumpHash)
  return()=>window.removeEventListener('hashchange',jumpHash)
 },[channels.length])
 const channel=channels.find(c=>c.uid===uids[0])||channels[0]
 useEffect(()=>{
  document.documentElement.dataset.theme=theme
  localStorage.setItem('echocast-theme',theme)
  const accent=channel?(theme==='dark'?channel.dark_accent:channel.light_accent):(theme==='dark'?'#53ddc2':'#0f766e')
  document.documentElement.style.setProperty('--channel-accent',accent)
  document.documentElement.style.setProperty('--accent',accent)
 },[theme,channel?.uid,channel?.dark_accent,channel?.light_accent])
 useEffect(()=>{document.documentElement.lang=locale;localStorage.setItem('echocast-locale',locale)},[locale])
 useEffect(()=>{document.title=screen==='onboarding'?'EchoCast · '+t('brand'):(channel?.alias||'EchoCast')+' - '+t(screen)},[locale,channel?.alias,screen])
 const signature=uids.join(',')
 useEffect(()=>{
  sessionStorage.setItem('echo-uids',JSON.stringify(uids))
 },[signature])
 useEffect(()=>{
  setPinned(undefined)
 },[signature,settings?.revision,auth?.account_gen])
 useEffect(()=>{
  if(!ready||!signature)return
  const controller=new AbortController()
  const load=()=>void api<Revision>('/radio/schedule'+query({uids:signature}),'GET',undefined,controller.signal)
   .then(value=>{if(!controller.signal.aborted)setLatest(previous=>previous?.uids===signature&&previous.value.revision_id===value.revision_id?previous:{uids:signature,value})})
   .catch(e=>{if(!controller.signal.aborted)report(e)})
  load()
  const timer=setInterval(load,60_000)
  return()=>{clearInterval(timer);controller.abort()}
 },[ready,signature,revisionTick,settings?.revision,auth?.account_gen])
 const roomId=channel?.room_id
 const liveView=screen==='live'&&roomId&&roomId!=='0'
 useEffect(()=>{setChat([])},[liveView,roomId,auth?.account_gen])
 useEffect(()=>{
  setLiveError('')
  if(!auth||!liveView||!roomId)return
  const ctl=new AbortController()
  let timer=0
  const load=async()=>{
   try{
    const room=await api<Room>('/live/status'+query({room_id:roomId}),'GET',undefined,ctl.signal)
    if(!ctl.signal.aborted){setLiveRooms(previous=>({...previous,[roomId]:room}));setLiveError('')}
   }catch(e){
    if(!ctl.signal.aborted){
     setLiveError(errorText(e,t))
     if(e instanceof APIError&&e.code==='cooldown')void refreshStatus(true)
    }
   }
   if(!ctl.signal.aborted)timer=window.setTimeout(load,25_000)
  }
  void load()
  return()=>{ctl.abort();clearTimeout(timer)}
 },[liveView,roomId,auth?.account_gen,liveTick])
 const channelSignature=channels.map(c=>c.uid).join(',')
 useEffect(()=>{
  if(!auth||!channelSignature)return
  const ctl=new AbortController()
  const load=()=>void api<Record<string,boolean>>('/live/status','GET',undefined,ctl.signal)
   .then(v=>{if(!ctl.signal.aborted)setLiveByUID(v)})
   .catch(e=>{if(!ctl.signal.aborted&&e instanceof APIError&&e.code==='cooldown')void refreshStatus(true)})
  load()
  const timer=setInterval(load,45_000)
  return()=>{ctl.abort();clearInterval(timer)}
 },[channelSignature,auth?.account_gen])
 const dashboardRoom=chosenRoom||channel?.room_id||''
 const wallTopics=screen==='wall'?wall.filter(tile=>!tile.hidden).map(tile=>(wallFocus===tile.room.room_id?'danmaku:':tile.danmaku===false?'room_status:':'overlay:')+tile.room.room_id):[]
 const topics=Array.from(new Set(['catalog','jobs','account','live_status','recorder','media_tools',...wallTopics,
  ...(liveView?[(chatOpen?'danmaku:':'room_status:')+roomId]:[]),
  ...(screen==='dashboard'&&dashboardRoom&&dashboardRoom!=='0'?['danmaku:'+dashboardRoom]:[]),
  ...(drawer&&roomId&&roomId!=='0'&&!liveView?['room_status:'+roomId]:[])]))
 const topicRooms=wallTopics.join(',')
 useEffect(()=>{
  if(screen!=='wall'&&screen!=='dashboard'){setRoomFeed({});return}
  const keep=new Set(screen==='wall'?wall.filter(x=>!x.hidden).map(x=>x.room.room_id):[dashboardRoom])
  setRoomFeed(previous=>Object.fromEntries(Object.entries(previous).filter(([id])=>keep.has(id))))
 },[topicRooms,screen,dashboardRoom])
 useEvents(Boolean(auth)&&!stopped,topics,event=>{
  if(event.topic==='media_tools'){refreshTools();return}
  if(event.topic==='recorder'){setRecorderChange(n=>n+1);return}
  if(screen==='wall'&&(event.topic.startsWith('overlay:')||event.topic.startsWith('room_status:'))||event.topic.startsWith('danmaku:')&&(screen==='wall'||screen==='dashboard')){
   const room=event.topic.split(':')[1]
   const data=event.data as ChatEvent
   const entry={...data,seq:++seq.current}
   setRoomFeed(v=>({...v,[room]:[...(v[room]||[]).slice(-249),entry]}))
  }
  if(event.topic==='live_status'){
   const data=event.data as {room_id:string;live_status:boolean}
   const configured=channels.find(c=>c.room_id===data.room_id)
   if(configured)setLiveByUID(v=>({...v,[configured.uid]:data.live_status}))
   setLiveRooms(v=>{
    const previous=v[data.room_id]||{room_id:data.room_id,title:'',live_status:0,area_name:'',online:0}
    return {...v,[data.room_id]:{...previous,live_status:data.live_status?1:0}}
   })
  }
  if(event.topic==='catalog'){
   refreshRevision(n=>n+1)
   const data=event.data as {state:string}
   const uid=(event.data as {uid:string}).uid
   setCatalogPending(v=>v.filter(value=>value!==uid))
   if(data.state==='failed'&&uids.includes(uid))setBanner(t('refreshFailed'))
  }else if(event.topic==='account'){setLatest(undefined);setPinned(undefined);void refreshStatus()}
  else if(roomId&&(event.topic==='danmaku:'+roomId||event.topic==='room_status:'+roomId)){
   const data=event.data as ChatEvent
   if(data.type==='LIVE'||data.type==='PREPARING'){
    setLiveRooms(v=>({...v,[roomId]:{...(v[roomId]??{room_id:roomId,title:'',area_name:'',online:0,live_status:0}),live_status:data.type==='LIVE'?1:0}}))
    void api<Room>('/live/status'+query({room_id:roomId})).then(room=>setLiveRooms(v=>({...v,[roomId]:room}))).catch(()=>{})
   }
   if(data.type==='WATCHED_CHANGE'||data.type==='popularity'){
    setLiveRooms(v=>{
     const room=v[roomId]
     if(!room)return v
     return {...v,[roomId]:{...room,...(data.type==='WATCHED_CHANGE'?{watched:data.count}:{popularity:data.count})}}
    })
   }
   if(chatOpen)setChat(v=>[...v.slice(-249),{...data,seq:++seq.current}])
  }
 })
 const refreshCatalog=(fresh:boolean)=>{
  const targets=[...uids]
  setCatalogPending(targets)
  void Promise.all(targets.map(uid=>api('/channels/'+uid+'/refresh'+query({fresh:fresh?1:0}),'POST',{}))).catch(e=>{
   setCatalogPending(v=>v.filter(x=>!targets.includes(x)));report(e)
  })
 }
 const pendingKey=catalogPending.join(',')
 useEffect(()=>{
  if(!pendingKey)return
  const ctl=new AbortController()
  const reconcile=()=>void Promise.all(pendingKey.split(',').map(async uid=>({uid,...await api<{state:string}>('/channels/'+uid+'/refresh','GET',undefined,ctl.signal)})))
   .then(rows=>{
    if(ctl.signal.aborted)return
    const complete=rows.filter(v=>v.state==='ready'||v.state==='failed'||v.state==='superseded')
    if(complete.length){
     refreshRevision(n=>n+1)
     setCatalogPending(v=>v.filter(id=>!complete.some(row=>row.uid===id)))
     if(complete.some(x=>x.state==='failed'))setBanner(t('refreshFailed'))
    }
   }).catch(()=>{})
  const timer=setInterval(reconcile,1800)
  return()=>{clearInterval(timer);ctl.abort()}
 },[pendingKey])
 const navigate=(view:View)=>{
  setScreen(view);setWelcome(false);setTheater(false);setAnnotation(false);setMore(false)
  history.replaceState(null,'','#'+view)
  sessionStorage.removeItem('echo-welcome')
  if(channel&&!stored('last-uid',''))save('last-uid',channel.uid)
 }
 const pick=(uid:string,isolate=false)=>{
  const next=isolate?[uid]:uids.includes(uid)?uids.length>1?uids.filter(v=>v!==uid):uids:[...uids,uid]
  if(next[0])save('last-uid',next[0])
  setChosenRoom('')
  if(next.join(',')!==signature){setPinned(undefined);setUIDs(next)}
 }
 const goWelcome=()=>{history.replaceState(null,'',location.pathname+location.search);sessionStorage.setItem('echo-welcome','1');setScreen('onboarding');setWelcome(true);setTheater(false);setAnnotation(false)}
 const edit=async(patch:Partial<Config>)=>{
  if(!settings)return
  await api('/settings','PATCH',{...patch,expected_revision:settings.revision})
  await reload(Boolean(patch.ffmpeg_path!==undefined||patch.ffprobe_path!==undefined||patch.tray_enabled!==undefined))
 }
 const saveRoomAsChannel=async(room:RoomCard)=>{
  const probeValue=room.uid||'https://live.bilibili.com/'+room.room_id
  const probed=await api<{options:Profile[]}>('/channels/probe','POST',{value:probeValue})
  const picked=probed.options.find(p=>p.room_id===room.room_id||p.uid===room.uid)||probed.options[0]
  if(!picked)throw new APIError(404,'not_found')
  const latestCfg=await api<Config>('/settings')
  await api('/channels','POST',{uid:picked.uid,alias:picked.alias||picked.name,accent:picked.accent,source:picked.source,expected_revision:latestCfg.revision})
  await reload()
 }
 const openDashboardRoom=(id:string)=>{setChosenRoom(id);navigate('dashboard')}
 const openRecorderRoom=(id:string)=>{setPendingRecorderRoom(/^https?:\/\//i.test(id)?id:'https://live.bilibili.com/'+id);navigate('recorder')}
 const openLiveUID=(uid:string)=>{pick(uid,true);navigate('live')}
 const addRoomToWall=(room:RoomCard)=>{
  setWall(prev=>{
   if(prev.some(v=>v.room.room_id===room.room_id))return prev.map(v=>v.room.room_id===room.room_id?{...v,hidden:false}:v)
   if(prev.length>=9)return prev
   const i=prev.length
   return [...prev,{room,hidden:false,danmaku:true,x:(i%3)*33.333,y:Math.floor(i/3)*33.333,w:33.333,h:33.333}]
  })
  navigate('wall')
 }
 const openRoomIdInWall=(roomId:string)=>{
  const existing=channels.find(c=>c.room_id===roomId)
  addRoomToWall({
   room_id:roomId,
   uid:existing?.uid||'',
   name:existing?.alias||roomId,
   title:liveRooms[roomId]?.title||'',
   avatar:existing?.face||'',
   live:Boolean(existing&&liveByUID[existing.uid])||liveRooms[roomId]?.live_status===1,
  })
 }
 const addToPlaylist=(url:string)=>{setPendingPlaylistURL(url);navigate('playlist')}
 const refreshTools=()=>{
  if(refreshingTools.current)return
  refreshingTools.current=true
  void reload(true).catch(report).finally(()=>{refreshingTools.current=false})
 }
 const checkUpdate=async(automatic=false)=>{
  const request=++updateRequest.current
  if(!automatic){setUpdate(undefined);setUpdateError('');setOverlay('update')}
  try{
   const result=await api<Update>('/updates/check')
   if(request!==updateRequest.current)return
   setUpdate(result)
   if(automatic&&result.available&&overlayRef.current===null)setOverlay('update')
  }catch(e){
   if(request!==updateRequest.current)return
   if(!automatic)setUpdateError(errorText(e,t))
  }
 }
 useEffect(()=>{
  if(!settings?.auto_update||updateChecked.current||Date.now()<stored('update-snooze',0)||stored('update-muted',false))return
  updateChecked.current=true
  void checkUpdate(true)
 },[settings?.auto_update])
 const toggleTheater=()=>setTheater(v=>!v)
 useEffect(()=>{
  const shortcuts=(e:KeyboardEvent)=>{
   if(e.isComposing||e.keyCode===229||e.ctrlKey||e.metaKey||e.altKey||e.defaultPrevented||e.code==='Tab'||document.querySelector('dialog[open]'))return
   if(e.target instanceof HTMLElement){
    if(e.target.closest('input,textarea,select,[role="slider"],[contenteditable]:not([contenteditable="false"])'))return
    if((e.code==='Space'||e.code==='Enter')&&e.target.closest('button,a[href],summary,[role="button"]'))return
   }
   if(e.code==='Slash'&&e.shiftKey){
    e.preventDefault()
    shortcutTrigger.current?.focus()
    setOverlay('shortcutHelp')
    return
   }
   if(e.code==='Escape'){
    if(switchOpen)setSwitchOpen(false)
    else if(more)setMore(false)
    else if(annotationOpen)setAnnotation(false)
    else if(theater)setTheater(false)
    return
   }
   if(e.code==='KeyM'&&annotationOpen&&mark.current){e.preventDefault();mark.current();return}
   const action=shortcutActions.find(a=>settings?.shortcuts?.[a]===e.code)
   if(!action)return
   e.preventDefault()
   switch(action){
   case 'play': controls.current?.play();break
   case 'mute': controls.current?.mute();break
   case 'volumeUp':controls.current?.volume(.1);break
   case 'volumeDown':controls.current?.volume(-.1);break
   case 'seekBack':case 'seekForward':
    if(screen==='live')setBanner(t('liveSeek'))
    else controls.current?.seekSeconds(action==='seekBack'?-10:10)
    break
   case 'theater':if(screen==='radio'||screen==='live')toggleTheater();break
   case 'fullscreen':controls.current?.fullscreen();break
   case 'random':random.current?.();break
   case 'radio':case 'live':if(channels.length)navigate(action);break
   }
  }
  window.addEventListener('keydown',shortcuts)
  return()=>window.removeEventListener('keydown',shortcuts)
 })
 const appearance=<><button className="icon" aria-label={t('theme')} title={t('theme')} onClick={()=>setTheme(theme==='dark'?'light':'dark')}>{theme==='dark'?<Sun size={19}/>:<Moon size={19}/>}</button>
  <button className="icon language" aria-label={t('language')} title={t('language')} onClick={()=>setLocale(locale==='zh-Hans'?'zh-Hant':'zh-Hans')}><Globe2 size={17}/>{locale==='zh-Hans'?'繁':'简'}</button></>
 const settingsAppearance=<><div className="segmented" role="group" aria-label={t('theme')}>
  <button type="button" className={theme==='dark'?'selected':''} onClick={()=>setTheme('dark')}>{t('dark')}</button>
  <button type="button" className={theme==='light'?'selected':''} onClick={()=>setTheme('light')}>{t('light')}</button>
 </div><div className="segmented" role="group" aria-label={t('language')}>
  <button type="button" className={locale==='zh-Hans'?'selected':''} onClick={()=>setLocale('zh-Hans')}>简体中文</button>
  <button type="button" className={locale==='zh-Hant'?'selected':''} onClick={()=>setLocale('zh-Hant')}>繁體中文</button>
 </div></>
 const pair=()=>{
  setBanner('')
  void api('/auth/lan-unlock','POST',{token}).then(()=>{setToken('');void refreshStatus()}).catch(report)
 }
 const stop=async()=>{
  setStopPending(true)
  try{
   await api('/lifecycle/shutdown','POST',{})
   for(let i=0;i<48;i++){
    await new Promise(resolve=>setTimeout(resolve,250))
    try{await api('/health')}catch(e){if(e instanceof TypeError){setStopped(true);return}}
   }
   setBanner(t('error'))
  }catch(e){report(e)}finally{setStopPending(false)}
 }
 const revision=latest?.uids===signature?latest.value:undefined
 const pinnedRevision=pinned?.uids===signature?pinned.value:undefined
 const epgRevision=pinnedRevision||revision
 const stale=Boolean(capability&&capability.build_time!==__ECHOCAST_BUILD_TIME__)
 const tabs=channels.length>0?views:independentViews
 return <>
  <header className="topbar" ref={header}>
   <button className="brand" aria-label="EchoCast" onClick={goWelcome}><Mark/><span><strong>EchoCast</strong><small>{t('brand')}</small></span></button>
   {ready&&channels.length>0&&settings&&<Switcher channels={channels} active={uids} liveByUID={liveByUID} mode={settings.switcher} t={t}
    onPick={(uid,isolate)=>{pick(uid,isolate);if(screen==='onboarding')navigate(hashView()||settings.startup_view)}}
    onBrowse={goWelcome} onAdd={()=>setOverlay('add')} canAdd={Boolean(auth?.can_control)} open={switchOpen} setOpen={setSwitchOpen}/>}
   {auth&&ready&&channel&&screen!=='onboarding'&&!theater&&<button type="button" className="floating-status topbar-status-btn" aria-label={t('channelStatus')} title={channel.alias+' · '+t('channelStatus')} onClick={()=>setDrawer(true)}>
    {liveByUID[channel.uid]?<span className="live-dot" aria-hidden="true"/>:<Activity size={17} aria-hidden="true"/>}<span>{t('channelStatus')}</span>
   </button>}
   {auth&&ready&&<WorkspaceNav views={tabs} screen={screen} navigate={navigate} t={t}/>}
   <div className="flex-spacer"/>
   <div className="utilities">
    {auth&&(cooldown>0||checking)&&<span className={'status-pill '+(cooldown?'warn':'')}><i/>{cooldown?t('cooldown')+' '+cooldown+'s':t('check')}</span>}
    <div className="utility-wide">{appearance}</div>
    {auth&&<button ref={shortcutTrigger} className="icon shortcut-trigger" title={t('shortcuts')} aria-label={t('shortcuts')} onClick={()=>setOverlay('shortcutHelp')}><Keyboard size={18}/></button>}
    {auth?.owner&&<button className="icon" title={auth.name||t('qr')} aria-label={auth.name||t('qr')} onClick={()=>setOverlay('qr')}>{auth.logged_in?<Avatar name={auth.name||'B'} url={auth.face} size={25}/>:<ScanLine size={20}/>}</button>}
    <button className="icon mobile-more" aria-label={t('settings')} aria-expanded={more} onClick={()=>setMore(v=>!v)}><Ellipsis size={20}/></button>
    {more&&<div className="utility-menu">{appearance}</div>}
   </div>
  </header>
  {stopped?<Empty title={t('stopped')}/>:pairRequired?<main className="pairing surface">
   <Mark/><h1>{t('pairing')}</h1><p className="subtle">{t('pairHint')}</p><form className="fields" onSubmit={e=>{e.preventDefault();pair()}}>
    <label>{t('pairToken')}<input autoFocus required type="password" value={token} onChange={e=>setToken(e.target.value)}/></label><button className="primary">{t('pair')}</button>
   </form>{banner&&<p role="alert">{banner}</p>}
  </main>:auth&&ready&&settings?<>
   {auth.insecure_lan&&<p className="global-note">{t('insecure')}</p>}
   {!auth.can_control&&<p className="global-note">{t('readOnly')}</p>}
   {catalogPending.some(uid=>uids.includes(uid))&&<p role="status" className="global-note catalog-progress">{t('refreshStarted')}</p>}
   {banner&&<div className="global-note" role="status">{banner}<button className="quiet" onClick={()=>setBanner('')}>{t('close')}</button></div>}
   {screen==='onboarding'&&<Welcome channels={channels} last={stored('last-uid','')} t={t} liveByUID={liveByUID} onBrowseWall={()=>navigate('wall')}
    onChoose={c=>{pick(c.uid,true);navigate(hashView()||settings.startup_view)}} onAdd={()=>setOverlay('add')} onQR={()=>setOverlay('qr')} onImport={()=>setOverlay(auth.logged_in?'import':'qrImport')} canAdd={auth.can_control} owner={auth.owner}/>}
   {screen==='radio'&&channel&&<Radio key={auth.account_gen+':'+signature} t={t} uids={uids} revision={revision} jump={jump} clearJump={()=>setJump(undefined)}
    theater={theater} onTheater={toggleTheater} controls={controls} mark={mark} onPin={id=>{if(jump?.revision.revision_id===id)setPinned({uids:signature,value:jump.revision});else if(revision?.revision_id===id)setPinned({uids:signature,value:revision})}}
    resume={radioResume} resync={resync} random={random} left={left} right={right} setLeft={setLeft} setRight={setRight}
    annotationOpen={annotationOpen} setAnnotation={setAnnotation} defaultMuted={settings.default_muted} canEdit={auth.can_control}
    capability={capability} owner={auth.owner} onToolsInstalled={refreshTools} skip={settings.skip_silence} onSkip={v=>{void edit({skip_silence:v}).catch(report)}}
    onRefresh={refreshCatalog} channelLive={Boolean(liveByUID[channel.uid])} catalogLoading={catalogPending.some(uid=>uids.includes(uid))}
    onOpenLive={()=>navigate('live')} onAddToPlaylist={addToPlaylist}
    roots={auth.owner?(settings.roots||[]):[]} configRevision={settings.revision} onSettings={()=>void reload().catch(report)}/>}
   {screen==='live'&&liveError&&<div className="global-note" role="alert">{liveError}<button type="button" className="quiet" onClick={()=>{setLiveTick(n=>n+1);void refreshStatus(true)}}>{t('refreshStatus')}</button></div>}
   {screen==='live'&&channel&&<Live key={channel.room_id+':'+auth.account_gen} channel={channel} room={liveRooms[channel.room_id]} chat={chat} auth={auth} t={t}
    right={chatOpen} setRight={v=>{setChatOpen(v);save('chat-open',v)}} theater={theater} onTheater={toggleTheater} controls={controls} muted={settings.default_muted} refreshStatus={()=>void refreshStatus()}
    liveHint={Boolean(liveByUID[channel.uid])} liveError={liveError} onOpenWall={addRoomToWall} onOpenDashboard={openDashboardRoom} onOpenRecorder={openRecorderRoom} onOpenRadio={()=>navigate('radio')}/>}
   {screen==='epg'&&<Guide revision={epgRevision} t={t} onRefresh={()=>{setPinned(undefined);refreshRevision(n=>n+1)}} jump={part=>{if(epgRevision){setJump({part,revision:epgRevision,uids});navigate('radio')}}}/>}
   {screen==='playlist'&&<Playlist key={auth.account_gen} t={t} auth={auth} muted={settings.default_muted} controls={controls} initialImportURL={pendingPlaylistURL} clearInitialImport={()=>setPendingPlaylistURL('')}/>}
   {screen==='wall'&&<Wall key={auth.account_gen} cards={wall} setCards={setWall} chat={roomFeed} auth={auth} t={t} focus={wallFocus} setFocus={setWallFocus} channels={channels} onAddChannel={()=>setOverlay('add')} onSaveChannel={saveRoomAsChannel}
    onOpenDashboard={openDashboardRoom} onOpenRecorder={openRecorderRoom} onOpenLive={openLiveUID}/>}
   {screen==='dashboard'&&<Dashboard key={dashboardRoom+':'+auth.account_gen} room={dashboardRoom==='0'?'':dashboardRoom} setRoom={setChosenRoom} channels={channels} auth={auth} t={t} events={roomFeed[dashboardRoom]||[]}
    onSaveChannel={roomId=>saveRoomAsChannel({room_id:roomId,uid:'',name:roomId,title:'',avatar:'',live:false})} onOpenWall={openRoomIdInWall} onOpenRecorder={openRecorderRoom}/>}
   {screen==='recorder'&&<Recorder auth={auth} t={t} roots={settings.roots||[]} cap={capability} changes={recorderChange} muted={settings.default_muted} tray={settings.tray_enabled} setTray={v=>void edit({tray_enabled:v}).catch(report)} onSettings={()=>void reload().catch(report)} channels={channels}
    initialRoom={pendingRecorderRoom} clearInitialRoom={()=>setPendingRecorderRoom('')} onBrowseLocal={()=>setOverlay('local')} onOpenDashboard={openDashboardRoom} onOpenLive={openLiveUID} onOpenWall={openRoomIdInWall}/>}
   {screen==='social'&&<Social key={channel?.uid||'none'} channel={channel} auth={auth} t={t} configRevision={settings.revision} reload={()=>void reload().catch(report)}/>}
   {screen==='insights'&&<Insights channel={channel} channels={channels} auth={auth} t={t} onAccount={()=>setOverlay('qr')} onAddChannel={()=>setOverlay('add')}/>}
   {drawer&&<StatusDrawer key={channel?.uid} channel={channel} status={roomId?liveRooms[roomId]:undefined} auth={auth} t={t} catalogVersion={revisionTick} onClose={()=>setDrawer(false)} onNavigate={(v:View)=>{setDrawer(false);navigate(v)}}/>}
   {screen==='settings'&&<Settings value={settings} channels={channels} auth={auth} capability={capability} t={t} locale={locale} edit={edit} reload={reload} onAccount={()=>setOverlay('qr')}
    onAdd={()=>setOverlay('add')} onBrowse={()=>setOverlay('local')} onUpdate={()=>void checkUpdate()} onStop={()=>{if(!stopPending&&window.confirm(t('stop')+'？'))void stop()}} stale={stale} appearance={settingsAppearance} onToolsInstalled={refreshTools}/>}
   {screen==='about'&&<About t={t} capability={capability} revision={epgRevision} channels={channels} onUpdate={()=>void checkUpdate()} onDiagnostics={()=>setOverlay('diagnostics')} stale={stale}/>}
   {(overlay==='add'||overlay==='import')&&<AddChannel initialImport={overlay==='import'} existingUIDs={channels.map(c=>c.uid)} revision={settings.revision} auth={auth} t={t} onClose={()=>setOverlay(null)}
    onChanged={added=>{const had=channels.length>0;void reload().then(()=>{if(added&&!had&&screen==='onboarding'&&settings)navigate(hashView()||settings.startup_view)}).catch(report)}}/>}
   {(overlay==='qr'||overlay==='qrImport')&&auth.owner&&<QR initialScan={overlay==='qrImport'} status={auth} t={t} locale={locale} onClose={()=>setOverlay(null)} onSigned={()=>setOverlay(overlay==='qrImport'?'import':null)} onChecked={value=>{
    if(value.account_gen<authGeneration.current)return
    statusSequence.current++
    applyAuth(value);setChecking(false)
   }}/>}
   {overlay==='local'&&auth.owner&&<LocalBrowser roots={settings.roots||[]} t={t} onClose={()=>setOverlay(null)} capability={capability} onToolsInstalled={refreshTools} defaultMuted={settings.default_muted}/>}
   {overlay==='diagnostics'&&<Diagnostics t={t} onClose={()=>setOverlay(null)} owner={auth.owner} view={screen} theme={theme} locale={locale}/>}
   {overlay==='shortcutHelp'&&<Modal title={t('shortcuts')} t={t} onClose={()=>setOverlay(null)}>
    <dl className="shortcut-help">{shortcutActions.map(action=><div key={action}><dt>{t(action)}</dt><dd><kbd>{formatKeyCode(settings.shortcuts[action]||'',t)}</kbd></dd></div>)}
     <div><dt>{t('mark')}</dt><dd><kbd>M</kbd></dd></div><div><dt>{t('close')}</dt><dd><kbd>Esc</kbd></dd></div></dl>
   </Modal>}
   {overlay==='update'&&<UpdateDialog update={update} checkError={updateError} owner={auth.owner} t={t}
    check={()=>void checkUpdate()} close={()=>setOverlay(null)}
    snooze={()=>{save('update-snooze',Date.now()+86_400_000);setOverlay(null)}}
    mute={()=>{save('update-muted',true);setOverlay(null);if(auth.can_control)void edit({auto_update:false}).catch(report)}}/>}
  </>:<main className="workbench">{banner?<><p role="alert">{banner}</p><button onClick={()=>{void refreshStatus();if(auth)void reload().then(()=>setReady(true)).catch(report)}}>{t('retry')}</button></>:<p role="status">{t('check')}</p>}</main>}
 </>
}
createRoot(document.getElementById('root')!).render(<StrictMode><App/></StrictMode>)
