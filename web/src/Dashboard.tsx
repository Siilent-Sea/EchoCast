import {useEffect,useRef,useState,type ReactNode} from 'react'
import {CircleDollarSign,Gift,HardDrive,LayoutGrid,ListMusic,MessageSquare,Plus,Users} from 'lucide-react'
import {APIError,api,query} from './api'
import {Composer} from './M2Chat'
import {parseRoomInput} from './roomInput'
import {Avatar,Empty,errorText} from './ui'
import type {T,Key} from './i18n'
import type {Channel,ChatEvent,Status} from './types'
import type {ChatEntry} from './Live'

type Paid=ChatEvent&{read:boolean;yuan:number}
type Request={id:string;song:string;by:string;state:'pending'|'approved'|'playing'|'played'|'skipped'}
type Board={
 state:{revision:number;summary:{danmaku:number;superchats:number;paid_gifts:number};chat:ChatEvent[];superchats:Paid[];gifts:Paid[];entries:ChatEvent[];requests:Request[];gift_gold:number;watched:number;online:number}
 title:string;live_status:number;online:number;backfill_unavailable:boolean
}
type Ranked={uid:number|string;uname:string;face:string;score:string;guard_level:number}
const guardLabel=(level:number,t:T)=>level===1?t('guardGovernor'):level===2?t('guardAdmiral'):level===3?t('guardCaptain'):''
const utf8=new TextEncoder()
function clampUTF8(raw:string,maxBytes:number){
 if(utf8.encode(raw).length<=maxBytes)return raw
 let out='',bytes=0
 for(const ch of raw){
  const n=utf8.encode(ch).length
  if(bytes+n>maxBytes)break
  out+=ch;bytes+=n
 }
 return out
}
function Panel({title,icon,tools,children,footer}:{title:string;icon:ReactNode;tools?:ReactNode;children:ReactNode;footer?:ReactNode}){
 return <section className="surface dashboard-panel">
  <div className="section-title"><h2>{icon}{title}</h2>{tools}</div>
  <div className="dashboard-content">{children}</div>
  {footer&&<div className="dashboard-footer">{footer}</div>}
 </section>
}
export function Dashboard({room,setRoom,channels,auth,t,events,onSaveChannel,onOpenWall,onOpenRecorder}:{
 room:string;setRoom:(v:string)=>void;channels:Channel[];auth:Status;t:T;events:ChatEntry[];
 onSaveChannel?:(roomId:string)=>Promise<void>;onOpenWall?:(roomId:string)=>void;onOpenRecorder?:(roomId:string)=>void
}){
 const [board,setBoard]=useState<Board>()
 const [notice,setNotice]=useState('')
 const [roomInput,setRoomInput]=useState('')
 const [switching,setSwitching]=useState(false)
 const [savingChannel,setSavingChannel]=useState(false)
 const lookup=useRef<AbortController|null>(null)
 const [chatFilter,setChatFilter]=useState('all')
 const [onlyUnread,setOnlyUnread]=useState(false)
 const [giftFilter,setGiftFilter]=useState('all')
 const [audience,setAudience]=useState('online')
 const [rank,setRank]=useState<Ranked[]>([])
 const [rankError,setRankError]=useState('')
 const [song,setSong]=useState('')
 const [busy,setBusy]=useState(false)
 const feed=useRef<HTMLDivElement>(null)
 const sticky=useRef(true)
 const route='/live/dashboard/'+encodeURIComponent(room)
 const state=board?.state
 const report=(err:unknown)=>setNotice(errorText(err,t))
 const snapshotRequest=useRef(0)
 const refresh=async(signal?:AbortSignal)=>{
  const request=++snapshotRequest.current
  const value=await api<Board>(route+'/state','GET',undefined,signal)
  if(request===snapshotRequest.current&&!signal?.aborted)setBoard(value)
 }
 useEffect(()=>{
  setBoard(undefined);setNotice('');sticky.current=true
  if(!room)return
  const ctl=new AbortController()
  const load=()=>void refresh(ctl.signal).catch(e=>{if(!ctl.signal.aborted)report(e)})
  load()
  const interval=setInterval(load,5000)
  return()=>{clearInterval(interval);ctl.abort()}
 },[room,auth.account_gen])
 useEffect(()=>{
  setRank([]);setRankError('')
  if(!room||audience==='entries')return
  const ctl=new AbortController()
  const load=()=>void api<Ranked[]>(route+'/audience'+query({kind:audience==='guards'?'guard':audience}),'GET',undefined,ctl.signal).then(v=>{if(!ctl.signal.aborted){setRank(v);setRankError('')}})
   .catch(e=>{if(!ctl.signal.aborted)setRankError(errorText(e,t))})
  load()
  const timer=setInterval(load,35_000)
  return()=>{ctl.abort();clearInterval(timer)}
 },[room,audience,auth.account_gen])
 const fromWS=events.filter(e=>e.type==='DANMU_MSG')
 const chat=(fromWS.length?fromWS:state?.chat||[]).filter(e=>chatFilter==='all'||chatFilter==='members'&&e.guard||chatFilter==='fans'&&e.medal)
 useEffect(()=>{if(sticky.current&&feed.current)feed.current.scrollTop=feed.current.scrollHeight},[chat.length,events.at(-1)?.seq])
 const mutate=(path:string,values:object,onSaved?:()=>void)=>{
  if(busy)return
  setBusy(true)
  void api(route+path,'POST',values).then(()=>{onSaved?.();return refresh()}).catch(async e=>{
   report(e)
   if(e instanceof APIError&&e.status===409)await refresh().catch(report)
  }).finally(()=>setBusy(false))
 }
 const sendQueue=(action:string,id='',title='',by='',onSaved?:()=>void)=>mutate('/queue',{action,id,song:clampUTF8(title,512),by:clampUTF8(by,160),expected_revision:state?.revision||0},onSaved)
 const select=(value:string,change:(v:string)=>void,opts:Key[],label:Key)=><select aria-label={t(label)} value={value} onChange={e=>change(e.target.value)}>{opts.map(k=><option value={k} key={k}>{t(k)}</option>)}</select>
 useEffect(()=>()=>lookup.current?.abort(),[])
 const parsedRoomInput=parseRoomInput(roomInput)
 const openRoom=async()=>{
  const value=parsedRoomInput
  if(!value||switching)return
  setNotice('');setSwitching(true)
  const controller=new AbortController()
  lookup.current=controller
  try{
   const {rooms}=await api<{rooms:{room_id:string}[]}>('/discovery/rooms'+query({source:'room',room_id:value}),'GET',undefined,controller.signal)
   if(!rooms.length){setNotice(t('errRoomNotConfigured'));return}
   setRoomInput('')
   setRoom(rooms[0].room_id)
  }catch(error){if(!controller.signal.aborted)report(error)}
  finally{if(!controller.signal.aborted)setSwitching(false)}
 }
 const saveChannel=async()=>{
  if(!room||!onSaveChannel||savingChannel)return
  setSavingChannel(true);setNotice('')
  try{await onSaveChannel(room)}
  catch(e){report(e)}
  finally{setSavingChannel(false)}
 }
 const roomOptions=channels.filter(c=>c.room_id&&c.room_id!=='0')
 const savedAsChannel=Boolean(room&&roomOptions.some(c=>c.room_id===room))
 const visibleSuperchats=(state?.superchats||[]).filter(e=>!onlyUnread||!e.read)
 const visibleGifts=(state?.gifts||[]).filter(e=>giftFilter==='all'||(e.type==='GUARD_BUY')===(giftFilter==='members'))
 return <main className="workbench">
  <header className="workspace-head dashboard-head">
   <div><h1><MessageSquare size={27}/>{t('dashboard')}</h1>
    {board&&<p className="subtle">{board.title} · {t('online')} {state?.online||board.online} · {t('watched')} {state?.watched||0}</p>}
    <div className="dashboard-summary" aria-label={t('dashboard')}>
     <span className="tag">{t('chat')} <strong>{state?.summary.danmaku.toLocaleString()??'—'}</strong></span>
     <span className="tag">{t('superchat')} <strong>{state?.summary.superchats.toLocaleString()??'—'}</strong></span>
     <span className="tag">{t('giftsOnly')} <strong>{state?.summary.paid_gifts.toLocaleString()??'—'}</strong> · ¥{((state?.gift_gold||0)/1000).toFixed(2)}</span>
    </div>
   </div>
   <div className="stack">
    <form className="button-row dashboard-room-switch" onSubmit={event=>{event.preventDefault();void openRoom()}}>
     <select aria-label={t('room')} value={room} onChange={e=>{lookup.current?.abort();setSwitching(false);setRoom(e.target.value)}}>
      {!room&&<option value="">—</option>}
      {room&&!savedAsChannel&&<option value={room}>{t('roomNumber')} {room}</option>}
      {roomOptions.map(c=><option key={c.uid} value={c.room_id}>{c.alias}</option>)}
     </select>
     <input type="text" aria-label={t('roomNumber')} placeholder={t('roomOrLink')} autoComplete="off"
      value={roomInput} onChange={e=>setRoomInput(e.target.value)}/>
     <button type="submit" className="primary" disabled={switching||!parsedRoomInput}>{t('switchRoom')}</button>
    </form>
    {room&&(onSaveChannel||onOpenWall||onOpenRecorder)&&<div className="button-row">
     {onSaveChannel&&auth.can_control&&<button type="button" disabled={savedAsChannel||savingChannel} onClick={()=>void saveChannel()}>
      <Plus size={15}/>{savedAsChannel?t('savedChannel'):savingChannel?t('savingChannel'):t('saveAsChannel')}</button>}
     {onOpenWall&&<button type="button" onClick={()=>onOpenWall(room)}><LayoutGrid size={15}/>{t('openInWall')}</button>}
     {onOpenRecorder&&<button type="button" onClick={()=>onOpenRecorder(room)}><HardDrive size={15}/>{t('openInRecorder')}</button>}
    </div>}
   </div>
  </header>
  {notice&&<p className="notice" role="alert">{notice}<button onClick={()=>setNotice('')}>{t('close')}</button></p>}
  {!room?<Empty icon={<MessageSquare size={24}/>} title={t('noRoom')} detail={t('roomOrLink')}>
   {roomOptions.map(c=><button key={c.uid} type="button" className="primary" onClick={()=>setRoom(c.room_id)}>{c.alias}</button>)}
  </Empty>:<div className="dashboard-grid">
   <Panel title={t('chat')} icon={<MessageSquare size={17}/>} tools={select(chatFilter,setChatFilter,['all','members','fans'],'chat')}
    footer={<><Composer key={room} room={room} auth={auth} t={t}/>{!auth.logged_in&&!auth.owner&&<p className="subtle">{t('lanLoginRequired')}</p>}</>}>
    <div className="dashboard-scroll" ref={feed} onScroll={e=>{const v=e.currentTarget;sticky.current=v.scrollHeight-v.scrollTop-v.clientHeight<50}}>
     {events.at(-1)?.type==='room_capacity'&&<p>{t('chatFull')}</p>}
     {chat.map((e,i)=><div className="chat-line" key={'seq'in e?String(e.seq):e.id||i}>{e.medal&&<small className="tag">{e.medal}</small>}<strong>{e.name||e.uid}</strong>
      {e.image&&<img src={e.image} alt=""/>}{e.text}{auth.can_control&&e.text&&<button className="quiet compact" aria-label={t('requests')} title={t('requests')} onClick={()=>sendQueue('add','',e.text,e.name||e.uid)}>＋</button>}</div>)}
     {!chat.length&&<p className="subtle">{t('noChat')}</p>}
    </div>
   </Panel>
   <Panel title={t('superchat')} icon={<CircleDollarSign size={17}/>} tools={<button aria-pressed={onlyUnread} onClick={()=>setOnlyUnread(v=>!v)}>{t('unread')}</button>}
    footer={<button disabled={busy||!auth.can_control||!state?.superchats.some(e=>!e.read)} onClick={()=>mutate('/superchat',{all:true})}>{t('markAllRead')}</button>}>
    {board?.backfill_unavailable&&<p className="subtle">{t('unavailable')}</p>}
    {visibleSuperchats.map(e=><div className="event-row" key={e.id}>
     <strong>{e.name}</strong><span>¥{e.yuan.toFixed(2)}</span><p>{e.text}</p>
     {!e.read&&<button disabled={!auth.can_control||busy} onClick={()=>mutate('/superchat',{id:e.id})}>{t('markRead')}</button>}
    </div>)}
    {!visibleSuperchats.length&&<p className="subtle">{t('noData')}</p>}
   </Panel>
   <Panel title={t('requests')} icon={<ListMusic size={17}/>} tools={<button disabled={busy||!auth.can_control} onClick={()=>sendQueue('next')}>{t('nextRequest')}</button>}
    footer={<form className="button-row" onSubmit={e=>{e.preventDefault();sendQueue('add','',song,'',()=>setSong(current=>current===song?'':current))}}>
     <input aria-label={t('song')} placeholder={t('song')} value={song} onChange={e=>setSong(clampUTF8(e.target.value,512))}/><button className="primary" aria-label={t('requests')} disabled={!auth.can_control||busy||!song.trim()}>＋</button>
     <button type="button" className="danger" disabled={!auth.can_control||busy||!state?.requests.length} onClick={()=>{if(window.confirm(t('clearQueue')+'?'))sendQueue('clear')}}>{t('clearQueue')}</button>
    </form>}>
    {state?.requests.map(e=><div className="event-row" key={e.id}><strong>{e.song}</strong><small>{t(e.state)}</small><p>{e.by}</p>
     <div className="button-row">{e.state==='pending'&&<button className="primary" disabled={!auth.can_control||busy} onClick={()=>sendQueue('approve',e.id)}>{t('approve')}</button>}
      {!['played','skipped'].includes(e.state)&&<button disabled={!auth.can_control||busy} onClick={()=>sendQueue('skip',e.id)}>{t('skip')}</button>}</div></div>)}
    {!state?.requests.length&&<p className="subtle">{t('noData')}</p>}
   </Panel>
   <Panel title={t('gifts')} icon={<Gift size={17}/>} tools={select(giftFilter,setGiftFilter,['all','members','giftsOnly'],'gifts')}
    footer={<p className="time-code">¥{((state?.gift_gold||0)/1000).toFixed(2)}</p>}>
    <small>{t('giftHistory')}</small>
    {visibleGifts.map(e=>
     <div className="event-row" key={e.id}><strong>{e.name||e.uid}</strong><span>¥{e.yuan.toFixed(2)}</span><p>{e.text||t('members')} × {e.count||1}</p></div>)}
    {!visibleGifts.length&&<p className="subtle">{t('noData')}</p>}
   </Panel>
   <Panel title={t('audience')} icon={<Users size={17}/>} tools={select(audience,setAudience,['online','entries','guards'],'audience')}>
    {audience==='entries'?(state?.entries.length?state.entries.map(e=><div key={e.uid+':'+e.timestamp} className="event-row"><strong>{e.name||e.uid}</strong><span>{e.action===2?t('followedLive'):t('entries')}</span></div>):<p className="subtle">{t('noData')}</p>):
     (rankError?<p role="alert">{rankError}</p>:rank.length?rank.map(r=>{
      const guard=guardLabel(r.guard_level,t)
      return <div className="profile-row audience-row" key={r.uid}><Avatar name={r.uname} url={r.face} size={27}/><strong>{r.uname}</strong>{guard&&<span className="tag">{guard}</span>}{r.score&&<small>{r.score}</small>}</div>
     }):<p className="subtle">{t('noData')}</p>)}
   </Panel>
  </div>}
 </main>
}
