import {useEffect,useRef,useState,type ReactNode} from 'react'
import {CircleDollarSign,Gift,ListMusic,MessageSquare,Users} from 'lucide-react'
import {api,query} from './api'
import {Composer} from './M2Chat'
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
function Panel({title,icon,tools,children,footer}:{title:string;icon:ReactNode;tools?:ReactNode;children:ReactNode;footer?:ReactNode}){
 return <section className="surface dashboard-panel">
  <div className="section-title"><h2>{icon}{title}</h2>{tools}</div>
  <div className="dashboard-content">{children}</div>
  {footer&&<div className="dashboard-footer">{footer}</div>}
 </section>
}
export function Dashboard({room,setRoom,channels,auth,t,events}:{room:string;setRoom:(v:string)=>void;channels:Channel[];auth:Status;t:T;events:ChatEntry[]}){
 const [board,setBoard]=useState<Board>()
 const [notice,setNotice]=useState('')
 const [roomInput,setRoomInput]=useState('')
 const [switching,setSwitching]=useState(false)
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
 const refresh=(signal?:AbortSignal)=>api<Board>(route+'/state','GET',undefined,signal).then(v=>{if(!signal?.aborted)setBoard(v)})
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
 const mutate=(path:string,values:object)=>{
  if(busy)return
  setBusy(true)
  void api(route+path,'POST',values).then(()=>refresh()).catch(report).finally(()=>setBusy(false))
 }
 const sendQueue=(action:string,id='',title='',by='')=>mutate('/queue',{action,id,song:title,by,expected_revision:state?.revision||0})
 const select=(value:string,change:(v:string)=>void,opts:Key[],label:Key)=><select aria-label={t(label)} value={value} onChange={e=>change(e.target.value)}>{opts.map(k=><option value={k} key={k}>{t(k)}</option>)}</select>
 useEffect(()=>()=>lookup.current?.abort(),[])
 const openRoom=async()=>{
  const value=roomInput.trim()
  if(!/^[1-9][0-9]{0,19}$/.test(value)||switching)return
  setNotice('');setSwitching(true)
  const controller=new AbortController()
  lookup.current=controller
  try{
   const {rooms}=await api<{rooms:{room_id:string}[]}>('/discovery/rooms'+query({source:'room',room_id:value}),'GET',undefined,controller.signal)
   if(!rooms.length){setNotice(t('noRoom'));return}
   setRoomInput('')
   setRoom(rooms[0].room_id)
  }catch(error){if(!controller.signal.aborted)report(error)}
  finally{if(!controller.signal.aborted)setSwitching(false)}
 }
 const roomOptions=channels.filter(c=>c.room_id&&c.room_id!=='0')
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
   <form className="button-row dashboard-room-switch" onSubmit={event=>{event.preventDefault();void openRoom()}}>
    <select aria-label={t('room')} value={room} onChange={e=>{lookup.current?.abort();setSwitching(false);setRoom(e.target.value)}}>
     {!room&&<option value="">—</option>}
     {room&&!roomOptions.some(c=>c.room_id===room)&&<option value={room}>{t('roomNumber')} {room}</option>}
     {roomOptions.map(c=><option key={c.uid} value={c.room_id}>{c.alias}</option>)}
    </select>
    <input type="text" aria-label={t('roomNumber')} placeholder={t('roomNumber')} autoComplete="off" inputMode="numeric" maxLength={20}
     value={roomInput} onChange={e=>setRoomInput(e.target.value)}/>
    <button type="submit" disabled={switching||!/^[1-9][0-9]{0,19}$/.test(roomInput.trim())}>{t('switchRoom')}</button>
   </form>
  </header>
  {notice&&<p className="notice" role="alert">{notice}<button onClick={()=>setNotice('')}>{t('close')}</button></p>}
  {!room?<Empty title={t('noRoom')}/>:<div className="dashboard-grid">
   <Panel title={t('chat')} icon={<MessageSquare size={17}/>} tools={select(chatFilter,setChatFilter,['all','members','fans'],'chat')}
    footer={<Composer key={room} room={room} auth={auth} t={t}/>}>
    <div className="dashboard-scroll" ref={feed} onScroll={e=>{const v=e.currentTarget;sticky.current=v.scrollHeight-v.scrollTop-v.clientHeight<50}}>
     {events.at(-1)?.type==='room_capacity'&&<p>{t('chatFull')}</p>}
     {chat.map((e,i)=><div className="chat-line" key={'seq'in e?String(e.seq):e.id||i}>{e.medal&&<small className="tag">{e.medal}</small>}<strong>{e.name||e.uid}</strong>
      {e.image&&<img src={e.image} alt=""/>}{e.text}{auth.can_control&&e.text&&<button className="quiet compact" title={t('requests')} onClick={()=>sendQueue('add','',e.text,e.name||e.uid)}>＋</button>}</div>)}
     {!chat.length&&<p>{t('noChat')}</p>}
    </div>
   </Panel>
   <Panel title={t('superchat')} icon={<CircleDollarSign size={17}/>} tools={<button aria-pressed={onlyUnread} onClick={()=>setOnlyUnread(v=>!v)}>{t('unread')}</button>}
    footer={<button disabled={busy||!auth.can_control||!state?.superchats.some(e=>!e.read)} onClick={()=>mutate('/superchat',{all:true})}>{t('markAllRead')}</button>}>
    {board?.backfill_unavailable&&<p className="subtle">{t('unavailable')}</p>}
    {state?.superchats.filter(e=>!onlyUnread||!e.read).map(e=><div className="event-row" key={e.id}>
     <strong>{e.name}</strong><span>¥{e.yuan.toFixed(2)}</span><p>{e.text}</p>
     {!e.read&&<button disabled={!auth.can_control||busy} onClick={()=>mutate('/superchat',{id:e.id})}>{t('markRead')}</button>}
    </div>)}
    {!state?.superchats.length&&<p>{t('noData')}</p>}
   </Panel>
   <Panel title={t('requests')} icon={<ListMusic size={17}/>} tools={<button disabled={busy||!auth.can_control} onClick={()=>sendQueue('next')}>{t('nextRequest')}</button>}
    footer={<form className="button-row" onSubmit={e=>{e.preventDefault();sendQueue('add','',song);setSong('')}}>
     <input aria-label={t('song')} placeholder={t('song')} value={song} onChange={e=>setSong(e.target.value)}/><button disabled={!auth.can_control||busy||!song.trim()}>＋</button>
     <button type="button" disabled={!auth.can_control||busy||!state?.requests.length} onClick={()=>{if(window.confirm(t('clearQueue')+'?'))sendQueue('clear')}}>{t('clearQueue')}</button>
    </form>}>
    {state?.requests.map(e=><div className="event-row" key={e.id}><strong>{e.song}</strong><small>{t(e.state)}</small><p>{e.by}</p>
     <div className="button-row">{e.state==='pending'&&<button disabled={!auth.can_control||busy} onClick={()=>sendQueue('approve',e.id)}>{t('approve')}</button>}
      {!['played','skipped'].includes(e.state)&&<button disabled={!auth.can_control||busy} onClick={()=>sendQueue('skip',e.id)}>{t('skip')}</button>}</div></div>)}
    {!state?.requests.length&&<p>{t('noData')}</p>}
   </Panel>
   <Panel title={t('gifts')} icon={<Gift size={17}/>} tools={select(giftFilter,setGiftFilter,['all','members','giftsOnly'],'gifts')}
    footer={<p className="time-code">¥{((state?.gift_gold||0)/1000).toFixed(2)}</p>}>
    <small>{t('giftHistory')}</small>
    {state?.gifts.filter(e=>giftFilter==='all'||(e.type==='GUARD_BUY')===(giftFilter==='members')).map(e=>
     <div className="event-row" key={e.id}><strong>{e.name||e.uid}</strong><span>¥{e.yuan.toFixed(2)}</span><p>{e.text||t('members')} × {e.count||1}</p></div>)}
   </Panel>
   <Panel title={t('audience')} icon={<Users size={17}/>} tools={select(audience,setAudience,['online','entries','guards'],'audience')}>
    {audience==='entries'?state?.entries.map(e=><div key={e.uid+':'+e.timestamp} className="event-row"><strong>{e.name||e.uid}</strong><span>{e.action===2?t('followedLive'):t('entries')}</span></div>):
     (rankError?<p role="alert">{rankError}</p>:rank.map(r=><div className="profile-row audience-row" key={r.uid}><Avatar name={r.uname} url={r.face} size={27}/><strong>{r.uname}</strong><small>{r.score||r.guard_level||''}</small></div>))}
   </Panel>
  </div>}
 </main>
}
