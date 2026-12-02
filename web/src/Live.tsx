import {useEffect,useRef,useState,type RefObject} from 'react'
import {ChevronRight, ExternalLink, MessageSquare, Radio, Send, Smile} from 'lucide-react'
import {api,query} from './api'
import {preferNativeHLS} from './media'
import {Player,type Controls} from './Player'
import {Empty,Modal,errorText,save,stored} from './ui'
import type {Channel,ChatEvent,Emoji,Plan,Room,Status} from './types'
import type {T} from './i18n'

export interface ChatEntry extends ChatEvent {seq:number}
export function Live({channel,room,chat,auth,t,right,setRight,theater,onTheater,controls,muted,refreshStatus}:{
 channel:Channel;room?:Room;chat:ChatEntry[];auth:Status;t:T;right:boolean;setRight:(v:boolean)=>void;theater:boolean;
 onTheater:()=>void;controls:RefObject<Controls|null>;muted:boolean;refreshStatus:()=>void
}){
 const [text,setText]=useState('')
 const [notice,setNotice]=useState('')
 const [emoji,setEmoji]=useState<Emoji[]|null>(null)
 const [phrases,setPhrases]=useState<string[]>(()=>stored('phrases',[]))
 const [popup,setPopup]=useState<'repeat'|'csrf'|'phrases'|null>(null)
 const [csrf,setCSRF]=useState('')
 const [interval,setInterval]=useState(2)
 const [count,setCount]=useState(3)
 const [remaining,setRemaining]=useState(0)
 const [busy,setBusy]=useState(false)
 const video=useRef<HTMLVideoElement>(null)
 const input=useRef<HTMLInputElement>(null)
 const scroller=useRef<HTMLDivElement>(null)
 const stick=useRef(true)
 const repeat=useRef<AbortController|null>(null)
 const mounted=useRef(false)
 const id=channel.room_id
 const eventError=[...chat].reverse().find(e=>e.type==='room_capacity'||e.type==='connection_error'||e.type==='DANMU_MSG')
 const messages=chat.filter(e=>e.type==='DANMU_MSG'||e.type==='SUPER_CHAT_MESSAGE')
 const report=(e:unknown)=>setNotice(errorText(e,t))
 useEffect(()=>{
  mounted.current=true
  return()=>{mounted.current=false;repeat.current?.abort()}
 },[])
 useEffect(()=>{if(stick.current&&scroller.current)scroller.current.scrollTop=scroller.current.scrollHeight},[chat,right])
 const send=(str:string,key='',signal?:AbortSignal)=>api('/live/send','POST',{room_id:id,text:str,emoticon:key},signal)
 const sendOnce=async(key='')=>{
  if((!text.trim()&&!key)||busy||remaining)return
  setBusy(true);setNotice('')
  const sent=text
  try{
   await send(key?'':sent,key)
   if(!mounted.current)return
   if(!key)setText(current=>current===sent?'':current)
   setEmoji(null);input.current?.focus()
  }catch(e){if(mounted.current)report(e)}finally{if(mounted.current)setBusy(false)}
 }
 const loadEmoji=async()=>{
  setEmoji([])
  try{setEmoji(await api<Emoji[]>('/live/emoticons'+query({room_id:id})))}
  catch(e){setEmoji(null);report(e)}
 }
 const repeatStart=()=>{
  if(!text.trim()||remaining||busy||interval<1||interval>60||interval*2%1!==0||!Number.isInteger(count)||count<1||count>200)return
  const ctl=new AbortController()
  repeat.current=ctl
  const content=text
  let attempted=0,failures=0,timer=0
  setRemaining(count);setPopup(null);setNotice('')
  ctl.signal.addEventListener('abort',()=>clearTimeout(timer),{once:true})
  const iterate=async()=>{
   if(ctl.signal.aborted)return
   try{await send(content,'',ctl.signal);failures=0}
   catch(e){if(ctl.signal.aborted)return;failures++;report(e)}
   if(ctl.signal.aborted)return
   attempted++
   if(attempted>=count||failures>=3){setRemaining(0);repeat.current=null;return}
   setRemaining(count-attempted)
   timer=window.setTimeout(iterate,interval*1000)
  }
  void iterate()
 }
 const live=room?.live_status===1
 const disabled=!auth.can_control||!auth.logged_in
 const title=room?.title||channel.alias
 return <main className={'workbench '+(theater?'theater':'')}>
  {!theater&&<div className="workspace-head">
   <div><p className="kicker"><Radio size={17}/>{t('live')} · {channel.alias}</p><h1>{title}</h1></div>
   <div className="button-row">{!!id&&id!=='0'&&<a className="button" href={'https://live.bilibili.com/'+encodeURIComponent(id)} target="_blank" rel="noreferrer"><ExternalLink size={17}/>{t('openBili')}</a>}</div>
  </div>}
  {!id||id==='0'?<Empty title={t('noRoom')}/>:<div className={'stage-grid '+(right?'has-right':'')}>
   <div className="stage-main">
    <Player t={t} heading={title} live defaultMuted={muted} theater={theater} onTheater={onTheater} video={video} controls={controls}
     subtitle={live?'LIVE':undefined} offline={room?(live?undefined:t('offline')):t('check')}
     source={live?{key:id+':'+auth.account_gen,offset:0,load:(signal,qn)=>api<Plan>('/live/playplan'+query({room_id:id,qn,native_hls:preferNativeHLS()?1:0}),'GET',undefined,signal)}:undefined}/>
    <div className="stage-actions button-row">
     <span className="tag">{room?.area_name||t('live')}</span>
     {room&&<span className="time-code">{t('online')} {(room.online||0).toLocaleString()}</span>}
     {room?.watched!==undefined&&<span className="time-code">{t('watched')} {room.watched.toLocaleString()}</span>}
     <span className="subtle">{t('qualityHint')}</span>
     {!right&&<button onClick={()=>setRight(true)}><MessageSquare size={17}/>{t('chat')}</button>}
    </div>
   </div>
   {right&&<section className="rail-panel live-rail">
    <div className="section-title"><h2><MessageSquare size={18}/>{t('chat')}</h2><button className="icon" aria-label={t('close')} onClick={()=>setRight(false)}><ChevronRight size={19}/></button></div>
    <div className="chat-feed" ref={scroller} onScroll={({currentTarget:e})=>{stick.current=e.scrollHeight-e.clientHeight-e.scrollTop<48}} role="log" aria-live="off">
     {eventError?.type==='room_capacity'&&<p role="alert">{t('chatFull')}</p>}
     {eventError?.type==='connection_error'&&<p role="status">{t('chatDown')}</p>}
     {!messages.length&&<p className="subtle">{t('noChat')}</p>}
     {messages.map(e=><div className="chat-line" key={e.seq}>{e.medal&&<span className="tag">{e.medal}</span>}<strong>{e.name||e.uid}</strong>
      {e.image&&<img src={e.image} alt={e.text||''}/>}<span>{e.text}</span></div>)}
    </div>
    <div className="chat-compose">
     <form className="button-row" onSubmit={e=>{e.preventDefault();void sendOnce()}}>
      <input ref={input} aria-label={t('chatText')} placeholder={t('chatText')} value={text} onChange={e=>setText([...e.target.value].slice(0,30).join(''))} disabled={disabled}/>
      <button className="icon primary" title={t('send')} aria-label={t('send')} disabled={disabled||busy||!!remaining||!text.trim()}><Send size={18}/></button>
     </form>
     <div className="button-row small">
      <button className="icon" aria-label={t('emoji')} title={t('emoji')} onClick={()=>void loadEmoji()} disabled={disabled}><Smile size={19}/></button>
      <span className="time-code">{[...text].length}/30</span>
      <button disabled={disabled} onClick={()=>setPopup('phrases')}>{t('phrases')}</button>
      {remaining?<button onClick={()=>{repeat.current?.abort();repeat.current=null;setRemaining(0)}}>{t('stopRepeat')} · {remaining}</button>:<button disabled={disabled} onClick={()=>setPopup('repeat')}>{t('repeat')}</button>}
      {auth.owner&&auth.logged_in&&<button onClick={()=>setPopup('csrf')}>{t('csrf')}</button>}
     </div>
     {!auth.logged_in&&<p className="subtle">{t('loginRequired')}</p>}
     {notice&&<p role="alert">{notice}</p>}
    </div>
   </section>}
  </div>}
  {emoji&&<Modal title={t('emoji')} onClose={()=>setEmoji(null)} t={t}>
   <div className="emoji-grid">{emoji.map(e=><button title={e.perm===1?e.emoji:'🔒 '+e.emoji} disabled={e.perm!==1||!!remaining||busy} key={e.emoticon_unique} onClick={()=>void sendOnce(e.emoticon_unique)}>
    {e.url?<img src={e.url} alt={e.emoji}/>:e.emoji}{e.perm!==1&&<span>🔒</span>}
   </button>)}</div>
  </Modal>}
  {popup==='phrases'&&<Modal title={t('phrases')} onClose={()=>setPopup(null)} t={t}>
   <div className="chip-row">{phrases.map(s=><span className="tag" key={s}><button onClick={()=>{setText(s);setPopup(null);queueMicrotask(()=>input.current?.focus())}}>{s}</button>
    <button aria-label={t('remove')} onClick={()=>{const next=phrases.filter(p=>p!==s);setPhrases(next);save('phrases',next)}}>×</button></span>)}</div>
   <button disabled={!text.trim()||phrases.includes(text.trim())||phrases.length>=24} onClick={()=>{const next=[...phrases,text.trim()];setPhrases(next);save('phrases',next)}}>{t('addPhrase')}</button>
  </Modal>}
  {popup==='repeat'&&<Modal title={t('repeat')} onClose={()=>setPopup(null)} t={t}>
   <p>{t('repeatPolicy')}</p><p>{text}</p>
   <form className="fields" onSubmit={e=>{e.preventDefault();repeatStart()}}>
    <label>{t('interval')}<input type="number" min={1} max={60} step={.5} value={interval} onChange={e=>setInterval(+e.target.value)}/></label>
    <label>{t('count')}<input type="number" min={1} max={200} value={count} onChange={e=>setCount(+e.target.value)}/></label>
    <button className="primary" disabled={!text.trim()}>{t('start')}</button></form>
  </Modal>}
  {popup==='csrf'&&<Modal title={t('csrf')} onClose={()=>{setCSRF('');setPopup(null)}} t={t}>
   <form className="fields" onSubmit={e=>{
    e.preventDefault()
    void api('/auth/csrf','POST',{bili_jct:csrf}).then(()=>{setCSRF('');setPopup(null);refreshStatus()}).catch(report)
   }}>
    <label>{t('csrfDetail')}<input type="password" value={csrf} autoComplete="off" required pattern="[a-fA-F0-9]{32}" onChange={e=>setCSRF(e.target.value)}/></label>
    <button className="primary">{t('save')}</button>
    {notice&&<p role="alert">{notice}</p>}
   </form>
  </Modal>}
 </main>
}
