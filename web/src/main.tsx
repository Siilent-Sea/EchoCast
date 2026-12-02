import {StrictMode,useEffect,useRef,useState} from 'react'
import {createRoot} from 'react-dom/client'
import {createPortal} from 'react-dom'
import {Activity, ChartNoAxesCombined, HardDrive, LayoutGrid, ListMusic, MessageSquare, CalendarDays, ChevronDown, CircleHelp, Ellipsis, Globe2, Moon, Radio as RadioIcon, ScanLine, Settings as SettingsIcon, Sun, Waves} from 'lucide-react'
import {api,APIError,query,status as loadStatus} from './api'
import {translator,type Locale,type T} from './i18n'
import {useEvents} from './events'
import {Guide} from './Guide'
import {Playlist} from './Playlist'
import {Wall,type Tile} from './Wall'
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
import type {Capabilities,Channel,ChatEvent,Revision,Room,Settings as Config,Status,Update,View} from './types'
import './style.css'

declare const __ECHOCAST_BUILD_TIME__:string
type Screen=View|'onboarding'
type Overlay='add'|'qr'|'local'|'diagnostics'|'update'|'shortcutHelp'|null
const hashView=()=>views.find(v=>'#'+v===location.hash)
const pairAtLoad=new URLSearchParams(location.hash.slice(1)).get('pair')||''
if(pairAtLoad)history.replaceState(null,'',location.pathname+location.search)
const icons={radio:Waves,live:RadioIcon,epg:CalendarDays,settings:SettingsIcon,about:CircleHelp,playlist:ListMusic,wall:LayoutGrid,dashboard:MessageSquare,recorder:HardDrive,social:Activity,insights:ChartNoAxesCombined}

function Switcher({channels,active,mode,liveByUID,t,onPick,onBrowse,open,setOpen}:{
 channels:Channel[];active:string[];mode:Config['switcher'];liveByUID:Record<string,boolean>;t:T;onPick:(uid:string,isolate:boolean)=>void;
 onBrowse:()=>void;open:boolean;setOpen:(value:boolean)=>void
}){
 const anchor=useRef<HTMLButtonElement>(null)
 const panel=useRef<HTMLDivElement>(null)
 const timer=useRef(0)
 const [pos,setPos]=useState({x:0,y:0})
 const display=()=>{clearTimeout(timer.current);const r=anchor.current?.getBoundingClientRect();if(r)setPos({x:r.left,y:r.bottom});setOpen(true)}
 const delayed=()=>{timer.current=window.setTimeout(()=>setOpen(false),200)}
 useEffect(()=>{
  if(!open)return
  const click=(e:PointerEvent)=>{if(!panel.current?.contains(e.target as Node)&&!anchor.current?.contains(e.target as Node))setOpen(false)}
  const update=()=>{const r=anchor.current?.getBoundingClientRect();if(r)setPos({x:r.left,y:r.bottom})}
  window.addEventListener('pointerdown',click);window.addEventListener('resize',update)
  return()=>{window.removeEventListener('pointerdown',click);window.removeEventListener('resize',update)}
 },[open])
 useEffect(()=>()=>clearTimeout(timer.current),[])
 const current=channels.find(c=>c.uid===active[0])
 return <div className="switcher">
  <button ref={anchor} className="switcher-trigger" aria-label={t('switcher')} aria-expanded={open}
    onPointerEnter={e=>{if(mode==='dots'&&e.pointerType==='mouse')display()}} onPointerLeave={e=>{if(mode==='dots'&&e.pointerType==='mouse')delayed()}}
    onClick={()=>{if(open){clearTimeout(timer.current);setOpen(false)}else display()}}>
   {mode==='dots'?<span className="dot-strip">{channels.slice(0,8).map(c=><i key={c.uid} className={'channel-dot '+(active.includes(c.uid)?'active':'')} style={{backgroundColor:c.accent}}/>)}</span>:current&&<Avatar name={current.alias} url={current.face} size={22}/>}
   <span className="switcher-label">{current?.alias||t('onboarding')}</span><ChevronDown size={15}/>
  </button>
  {open&&createPortal(<div ref={panel} className={'switcher-panel '+mode} style={{left:Math.max(8,Math.min(pos.x,innerWidth-(mode==='grid'?384:285))),top:pos.y+6}}
    onPointerEnter={()=>clearTimeout(timer.current)} onPointerLeave={e=>{if(mode==='dots'&&e.pointerType==='mouse')delayed()}}>
   {channels.map(c=><button key={c.uid} className={'channel-card '+(active.includes(c.uid)?'selected':'')}
    onClick={()=>onPick(c.uid,false)} onContextMenu={e=>{e.preventDefault();onPick(c.uid,true);setOpen(false)}} aria-pressed={active.includes(c.uid)}>
    {mode==='dots'?<i className="channel-dot" style={{backgroundColor:c.accent}}/>:<Avatar name={c.alias} url={c.face} size={30}/>}
    <strong>{c.alias}</strong>{liveByUID[c.uid]&&<span className="live-dot" aria-label="LIVE"/>}
   </button>)}
   <button className="switcher-browse" onClick={()=>{setOpen(false);onBrowse()}}>{t('onboarding')}</button>
  </div>,document.getElementById('portal')!)}
 </div>
}

function App(){
 const [locale,setLocale]=useState<Locale>(()=>document.documentElement.lang==='zh-Hant'?'zh-Hant':'zh-Hans')
 const [theme,setTheme]=useState<'light'|'dark'>(()=>document.documentElement.dataset.theme==='light'?'light':'dark')
 const t=translator(locale)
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
 const [pinned,setPinned]=useState<Revision>()
 const [jump,setJump]=useState<RadioEdit>()
 const [overlay,setOverlay]=useState<Overlay>(null)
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
 const [installing,setInstalling]=useState(false)
 const [restart,setRestart]=useState(false)
 const [liveRooms,setLiveRooms]=useState<Record<string,Room>>({})
 const [liveByUID,setLiveByUID]=useState<Record<string,boolean>>({})
 const [liveError,setLiveError]=useState(false)
 const [chat,setChat]=useState<ChatEntry[]>([])
 const [wall,setWall]=useState<Tile[]>([])
 const [wallFocus,setWallFocus]=useState('')
 const [roomFeed,setRoomFeed]=useState<Record<string,ChatEntry[]>>({})
 const [chosenRoom,setChosenRoom]=useState('')
 const [recorderChange,setRecorderChange]=useState(0)
 const [catalogPending,setCatalogPending]=useState<string[]>([])
 const [drawer,setDrawer]=useState(false)
 const [stopPending,setStopPending]=useState(false)
 const seq=useRef(0)
 const statusSequence=useRef(0)
 const capabilitiesRequest=useRef<Promise<Capabilities>|null>(null)
 const shortcutTrigger=useRef<HTMLButtonElement>(null)
 const reloadSequence=useRef(0)
 const updateChecked=useRef(false)
 const header=useRef<HTMLElement>(null)
 const nav=useRef<HTMLElement>(null)
 const controls=useRef<Controls|null>(null)
 const mark=useRef<(()=>void)|null>(null)
 const resync=useRef<(()=>void)|null>(null)
 const radioResume=useRef(new Map<string,RadioResume>())
 const random=useRef<(()=>void)|null>(null)
 const authGeneration=useRef(-1)
 const report=(err:unknown)=>setBanner(errorText(err,t))
 const refreshStatus=async()=>{
  const request=++statusSequence.current
  setChecking(true)
  try{
   const s=await loadStatus()
   if(request!==statusSequence.current)return
   if(authGeneration.current!==s.account_gen){
    authGeneration.current=s.account_gen
    setChat([]);setRoomFeed({});radioResume.current.clear()
   }
   setAuth(s);setPairRequired(false);setCooldown(Math.max(s.main_cooldown_sec,s.live_cooldown_sec))
  }catch(e){
   if(request!==statusSequence.current)return
   if(e instanceof APIError&&e.status===401){setPairRequired(true);setAuth(undefined)}else report(e)
  }finally{if(request===statusSequence.current)setChecking(false)}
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
   return selected.length?selected:list.length?[cfg.default_channel||list[0].uid]:[]
  })
  if(!list.length){
   setScreen(v=>['radio','live','epg','dashboard','social'].includes(v)?'onboarding':v)
   setPinned(undefined)
  }
 }
 useEffect(()=>{void refreshStatus()},[])
 useEffect(()=>{
  if(!auth)return
  const timer=setInterval(()=>void refreshStatus(),30_000)
  const countdown=setInterval(()=>setCooldown(v=>Math.max(0,v-1)),1000)
  return()=>{clearInterval(timer);clearInterval(countdown)}
 },[!!auth])
 useEffect(()=>{
  if(!auth)return
  void reload().then(()=>setReady(true)).catch(report)
 },[auth?.account_gen])
 useEffect(()=>{
  if(!ready||!settings||!channels.length||!welcome)return
  const hash=hashView()
  const visited=sessionStorage.getItem('echo-visited')==='1'
  if(hash||visited){
   setWelcome(false);setScreen(hash||settings.startup_view)
  }
 },[ready,channels.length,settings?.startup_view,welcome])
 useEffect(()=>{
  if(!header.current)return
  const observer=new ResizeObserver(entries=>document.documentElement.style.setProperty('--echocast-header-h',(entries[0].borderBoxSize?.[0]?.blockSize||header.current?.offsetHeight||68)+'px'))
  observer.observe(header.current)
  return()=>observer.disconnect()
 },[ready,pairRequired])
 useEffect(()=>{
  const jumpHash=()=>{const next=hashView();if(next){setScreen(next);setWelcome(false);setTheater(false);setAnnotation(false)}}
  window.addEventListener('hashchange',jumpHash)
  return()=>window.removeEventListener('hashchange',jumpHash)
 },[])
 const channel=channels.find(c=>c.uid===uids[0])||channels[0]
 useEffect(()=>{
  document.documentElement.dataset.theme=theme
  localStorage.setItem('echocast-theme',theme)
  document.documentElement.style.setProperty('--accent',channel?(theme==='dark'?channel.dark_accent:channel.light_accent):(theme==='dark'?'#53ddc2':'#126c5e'))
 },[theme,channel?.uid,channel?.dark_accent,channel?.light_accent])
 useEffect(()=>{document.documentElement.lang=locale;localStorage.setItem('echocast-locale',locale)},[locale])
 useEffect(()=>{nav.current?.querySelector('[aria-current="page"]')?.scrollIntoView({block:'nearest',inline:'nearest'})},[screen,ready])
 useEffect(()=>{document.title=screen==='onboarding'?'EchoCast · '+t('brand'):(channel?.alias||'EchoCast')+' - '+t(screen)},[locale,channel?.alias,screen])
 const signature=uids.join(',')
 useEffect(()=>{
  sessionStorage.setItem('echo-uids',JSON.stringify(uids))
 },[signature])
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
 useEffect(()=>{
  setChat([]);setLiveError(false)
  if(!auth||!liveView||!roomId)return
  const ctl=new AbortController()
  let timer=0
  const load=async()=>{
   try{
    const room=await api<Room>('/live/status'+query({room_id:roomId}),'GET',undefined,ctl.signal)
    if(!ctl.signal.aborted){setLiveRooms(previous=>({...previous,[roomId]:room}));setLiveError(false)}
   }catch(e){if(!ctl.signal.aborted)setLiveError(true)}
   if(!ctl.signal.aborted)timer=window.setTimeout(load,25_000)
  }
  void load()
  return()=>{ctl.abort();clearTimeout(timer)}
 },[liveView,roomId,auth?.account_gen])
 const channelSignature=channels.map(c=>c.uid).join(',')
 useEffect(()=>{
  if(!auth||!channelSignature)return
  const ctl=new AbortController()
  const load=()=>void api<Record<string,boolean>>('/live/status','GET',undefined,ctl.signal).then(v=>{if(!ctl.signal.aborted)setLiveByUID(v)}).catch(()=>{})
  load()
  const timer=setInterval(load,45_000)
  return()=>{ctl.abort();clearInterval(timer)}
 },[channelSignature,auth?.account_gen])
 const dashboardRoom=chosenRoom||channel?.room_id||''
 const wallTopics=screen==='wall'?wall.filter(tile=>!tile.hidden).map(tile=>(wallFocus===tile.room.room_id?'danmaku:':'overlay:')+tile.room.room_id):[]
 const topics=Array.from(new Set(['catalog','jobs','account','live_status','recorder',...wallTopics,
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
  if(event.topic==='recorder'){setRecorderChange(n=>n+1);return}
  if(event.topic.startsWith('overlay:')||event.topic.startsWith('danmaku:')&&(screen==='wall'||screen==='dashboard')){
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
 const refreshCatalog=()=>{
  const targets=[...uids]
  setCatalogPending(targets)
  void Promise.all(targets.map(uid=>api('/channels/'+uid+'/refresh','POST',{}))).catch(e=>{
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
  sessionStorage.setItem('echo-visited','1')
  if(channel&&!stored('last-uid',''))save('last-uid',channel.uid)
 }
 const pick=(uid:string,isolate=false)=>{
  const next=isolate?[uid]:uids.includes(uid)?uids.length>1?uids.filter(v=>v!==uid):uids:[...uids,uid]
  if(next[0])save('last-uid',next[0])
  if(next.join(',')!==signature){setPinned(undefined);setUIDs(next)}
 }
 const goWelcome=()=>{history.replaceState(null,'',location.pathname+location.search);sessionStorage.removeItem('echo-visited');setScreen('onboarding');setWelcome(true);setTheater(false);setAnnotation(false)}
 const edit=async(patch:Partial<Config>)=>{
  if(!settings)return
  await api('/settings','PATCH',{...patch,expected_revision:settings.revision})
  await reload(Boolean(patch.ffmpeg_path!==undefined||patch.ffprobe_path!==undefined||patch.tray_enabled!==undefined))
 }
 const checkUpdate=async(automatic=false)=>{
  setUpdate(undefined);setUpdateError('')
  if(!automatic)setOverlay('update')
  try{const result=await api<Update>('/updates/check');setUpdate(result);if(automatic&&result.available)setOverlay('update')}
  catch(e){if(!automatic)setUpdateError(errorText(e,t))}
 }
 useEffect(()=>{
  if(!settings?.auto_update||updateChecked.current||Date.now()<stored('update-snooze',0)||stored('update-muted',false))return
  updateChecked.current=true
  void checkUpdate(true)
 },[settings?.auto_update])
 const install=async()=>{
  const version=update?.releases[0]?.version
  if(!version||installing)return
  setInstalling(true);setUpdateError('')
  try{
   await api('/updates/install','POST',{version})
   setRestart(true)
   const deadline=Date.now()+25_000
   while(Date.now()<deadline){
    await new Promise(resolve=>setTimeout(resolve,600))
    try{
     const health=await api<{version:string}>('/health')
     if(health.version===version||health.version==='v'+version){location.reload();return}
    }catch{}
   }
   setRestart(false);setUpdateError(t('error'))
  }catch(e){setUpdateError(e instanceof APIError&&e.code==='update_recording_active'?t('updateRecording'):errorText(e,t))}
  finally{setInstalling(false)}
 }
 const toggleTheater=()=>setTheater(v=>!v)
 useEffect(()=>{
  const shortcuts=(e:KeyboardEvent)=>{
   if(e.isComposing||e.keyCode===229||e.ctrlKey||e.metaKey||e.altKey||e.defaultPrevented||document.querySelector('dialog[open]'))return
   if(e.target instanceof HTMLElement&&e.target.closest('input,textarea,select,[role="slider"],[contenteditable]:not([contenteditable="false"])'))return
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
    else controls.current?.seek(action==='seekBack'?-.1:.1)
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
 const epgRevision=pinned||revision
 const stale=Boolean(capability&&capability.build_time!==__ECHOCAST_BUILD_TIME__)
 const active=Boolean(channel)&&screen!=='onboarding'
 const tabs=active?views:['playlist','wall','recorder','insights','settings','about'] as const
 return <>
  <header className="topbar" ref={header}>
   <button className="brand" aria-label="EchoCast" onClick={goWelcome}><Mark/><span><strong>EchoCast</strong><small>{t('brand')}</small></span></button>
   {ready&&channels.length>0&&settings&&<Switcher channels={channels} active={uids} liveByUID={liveByUID} mode={settings.switcher} t={t} onPick={pick}
    onBrowse={goWelcome} open={switchOpen} setOpen={setSwitchOpen}/>}
   {auth&&ready&&<nav ref={nav} className="tabs" aria-label="EchoCast">{tabs.map(view=>{
    const Icon=icons[view]
    return <button key={view} className={screen===view?'current':''} aria-current={screen===view?'page':undefined} onFocus={e=>e.currentTarget.scrollIntoView({block:'nearest',inline:'nearest'})} onClick={()=>navigate(view)}><Icon size={17}/>{t(view)}</button>
   })}</nav>}
   <div className="flex-spacer"/>
   <div className="utilities">
    {auth&&<span className={'status-pill '+(cooldown?'warn':'')}><i/>{cooldown?t('cooldown')+' '+cooldown+'s':checking?t('check'):t('normal')}</span>}
    <div className="utility-wide">{appearance}</div>
    {auth&&<button ref={shortcutTrigger} className="icon shortcut-trigger" title={t('shortcuts')} aria-label={t('shortcuts')} onClick={()=>setOverlay('shortcutHelp')}><CircleHelp size={18}/></button>}
    {auth?.owner&&<button className="icon" title={auth.name||t('qr')} aria-label={auth.name||t('qr')} onClick={()=>setOverlay('qr')}>{auth.logged_in?<Avatar name={auth.name||'B'} url={auth.face} size={25}/>:<ScanLine size={20}/>}</button>}
    <button className="icon mobile-more" aria-label={t('settings')} aria-expanded={more} onClick={()=>setMore(v=>!v)}><Ellipsis size={20}/></button>
    {more&&<div className="utility-menu">{appearance}</div>}
   </div>
  </header>
  {stopped?<Empty title={t('stopped')}/>:pairRequired?<main className="pairing surface">
   <Mark/><h1>{t('pairing')}</h1><form className="fields" onSubmit={e=>{e.preventDefault();pair()}}>
    <label>{t('pairToken')}<input autoFocus required type="password" value={token} onChange={e=>setToken(e.target.value)}/></label><button className="primary">{t('pair')}</button>
   </form>{banner&&<p role="alert">{banner}</p>}
  </main>:auth&&ready&&settings?<>
   {auth.insecure_lan&&<p className="global-note">{t('insecure')}</p>}
   {!auth.can_control&&<p className="global-note">{t('readOnly')}</p>}
   {catalogPending.some(uid=>uids.includes(uid))&&<p role="status" className="global-note catalog-progress">{t('refreshStarted')}</p>}
   {banner&&<div className="global-note" role="status">{banner}<button className="quiet" onClick={()=>setBanner('')}>{t('close')}</button></div>}
   {screen==='onboarding'&&<Welcome channels={channels} last={stored('last-uid','')} t={t}
    onChoose={c=>{pick(c.uid,true);navigate(hashView()||settings.startup_view)}} onAdd={()=>setOverlay('add')} onQR={()=>setOverlay('qr')} canAdd={auth.can_control} owner={auth.owner}/>}
   {screen==='radio'&&channel&&<Radio key={auth.account_gen+':'+signature} t={t} uids={uids} revision={revision} jump={jump} clearJump={()=>setJump(undefined)}
    theater={theater} onTheater={toggleTheater} controls={controls} mark={mark} onPin={id=>{if(jump?.revision.revision_id===id)setPinned(jump.revision);else if(revision?.revision_id===id)setPinned(revision)}}
    resume={radioResume} resync={resync} random={random} left={left} right={right} setLeft={setLeft} setRight={setRight}
    annotationOpen={annotationOpen} setAnnotation={setAnnotation} defaultMuted={settings.default_muted} canEdit={auth.can_control}
    ffmpeg={Boolean(capability?.ffmpeg)} skip={settings.skip_silence} onSkip={v=>{void edit({skip_silence:v}).catch(report)}}
    onRefresh={refreshCatalog}
    roots={auth.owner?(settings.roots||[]):[]} exportAvailable={auth.owner&&Boolean(capability?.ffmpeg)} configRevision={settings.revision} onSettings={()=>void reload().catch(report)}/>}
   {screen==='live'&&channel&&<Live key={channel.room_id+':'+auth.account_gen} channel={channel} room={liveRooms[channel.room_id]} chat={chat} auth={auth} t={t}
    right={chatOpen} setRight={v=>{setChatOpen(v);save('chat-open',v)}} theater={theater} onTheater={toggleTheater} controls={controls} muted={settings.default_muted} refreshStatus={()=>void refreshStatus()}/>}
   {screen==='live'&&liveError&&<p className="global-note" role="status">{t('error')}</p>}
   {screen==='epg'&&<Guide revision={epgRevision} t={t} jump={part=>{if(epgRevision){setJump({part,revision:epgRevision,uids});navigate('radio')}}}/>}
   {screen==='playlist'&&<Playlist key={auth.account_gen} t={t} auth={auth} muted={settings.default_muted} controls={controls}/>}
   {screen==='wall'&&<Wall cards={wall} setCards={setWall} chat={roomFeed} auth={auth} t={t} focus={wallFocus} setFocus={setWallFocus}/>}
   {screen==='dashboard'&&<Dashboard key={dashboardRoom+':'+auth.account_gen} room={dashboardRoom==='0'?'':dashboardRoom} setRoom={setChosenRoom} channels={channels} auth={auth} t={t} events={roomFeed[dashboardRoom]||[]}/>}
   {screen==='recorder'&&<Recorder auth={auth} t={t} roots={settings.roots||[]} cap={capability} changes={recorderChange} muted={settings.default_muted} tray={settings.tray_enabled} setTray={v=>void edit({tray_enabled:v}).catch(report)} onSettings={()=>void reload().catch(report)}/>}
   {screen==='social'&&<Social channel={channel} auth={auth} t={t} configRevision={settings.revision} reload={()=>void reload().catch(report)}/>}
   {screen==='insights'&&<Insights channel={channel} channels={channels} auth={auth} t={t}/>}
   {channel&&screen!=='onboarding'&&!theater&&<button className="icon floating-status" aria-label={t('live')} title={t('live')} onClick={()=>setDrawer(true)}><Activity size={20}/></button>}
   {drawer&&<StatusDrawer key={channel?.uid} channel={channel} status={roomId?liveRooms[roomId]:undefined} auth={auth} t={t} onClose={()=>setDrawer(false)}/>}
   {screen==='settings'&&<Settings value={settings} channels={channels} auth={auth} capability={capability} t={t} edit={edit} reload={reload}
    onAdd={()=>setOverlay('add')} onBrowse={()=>setOverlay('local')} onUpdate={()=>void checkUpdate()} onStop={()=>{if(!stopPending&&window.confirm(t('stop')+'？'))void stop()}} stale={stale} appearance={appearance}/>}
   {screen==='about'&&<About t={t} capability={capability} revision={epgRevision} channels={channels} onUpdate={()=>void checkUpdate()} onDiagnostics={()=>setOverlay('diagnostics')} stale={stale}/>}
   {overlay==='add'&&<AddChannel revision={settings.revision} auth={auth} t={t} onClose={()=>setOverlay(null)} onChanged={()=>void reload().catch(report)}/>}
   {overlay==='qr'&&auth.owner&&<QR status={auth} t={t} onClose={()=>setOverlay(null)} onSigned={()=>void refreshStatus()}/>}
   {overlay==='local'&&auth.owner&&<LocalBrowser roots={settings.roots||[]} t={t} onClose={()=>setOverlay(null)} ffmpeg={Boolean(capability?.ffmpeg)} defaultMuted={settings.default_muted}/>}
   {overlay==='diagnostics'&&<Diagnostics t={t} onClose={()=>setOverlay(null)} owner={auth.owner} view={screen} theme={theme} locale={locale}/>}
   {overlay==='shortcutHelp'&&<Modal title={t('shortcuts')} t={t} onClose={()=>setOverlay(null)}>
    <dl className="shortcut-help">{shortcutActions.map(action=><div key={action}><dt>{t(action)}</dt><dd><kbd>{settings.shortcuts[action]||'—'}</kbd></dd></div>)}
     <div><dt>{t('mark')}</dt><dd><kbd>M</kbd></dd></div><div><dt>{t('close')}</dt><dd><kbd>Esc</kbd></dd></div></dl>
   </Modal>}
   {overlay==='update'&&<Modal title={t('updates')} onClose={()=>setOverlay(null)} t={t}>
    {restart?<p role="status">{t('restartUpdate')}</p>:updateError?<div className="stack"><p role="alert">{updateError}</p><button onClick={()=>void checkUpdate()}>{t('retry')}</button></div>:!update?<p>{t('check')}</p>:update.available?
     <div className="release-list"><h3>{t('releases')}</h3>{update.releases.map(r=><article key={r.version}><strong>{r.version}</strong><p>{r.body}</p></article>)}</div>:<p>{t('noUpdate')}</p>}
    <div className="button-row">{update?.verified_install&&<button className="primary" disabled={installing||restart} onClick={()=>void install()}>{t('installUpdate')}</button>}{update?.available&&<a className="button primary" href={update.download_url} target="_blank" rel="noreferrer">{t('download')}</a>}
     <button onClick={()=>setOverlay(null)}>{t('later')}</button>
     <button onClick={()=>{save('update-snooze',Date.now()+86_400_000);setOverlay(null)}}>{t('snooze')}</button>
     <button onClick={()=>{save('update-muted',true);setOverlay(null);if(auth.can_control)void edit({auto_update:false}).catch(report)}}>{t('muteUpdates')}</button></div>
   </Modal>}
  </>:<main className="workbench">{banner?<><p role="alert">{banner}</p><button onClick={()=>{void refreshStatus();if(auth)void reload().then(()=>setReady(true)).catch(report)}}>{t('retry')}</button></>:<p role="status">{t('check')}</p>}</main>}
 </>
}
createRoot(document.getElementById('root')!).render(<StrictMode><App/></StrictMode>)
