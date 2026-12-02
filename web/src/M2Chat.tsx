import {useRef,useState} from 'react'
import {Send,Smile} from 'lucide-react'
import {api,query} from './api'
import {Modal,errorText} from './ui'
import type {T} from './i18n'
import type {Emoji,Status} from './types'

export function Composer({room,auth,t}:{room:string;auth:Status;t:T}){
 const [text,setText]=useState('')
 const [error,setError]=useState('')
 const [emojis,setEmojis]=useState<Emoji[]>()
 const [busy,setBusy]=useState(false)
 const input=useRef<HTMLInputElement>(null)
 const able=auth.logged_in&&auth.can_control
 const send=async(emoji='')=>{
  if(!able||busy||!emoji&&!text.trim())return
  const body=text
  setBusy(true);setError('')
  try{
   await api('/live/send','POST',{room_id:room,text:emoji?'':body,emoticon:emoji})
   setText(current=>current===body&&!emoji?'':current);setEmojis(undefined)
   input.current?.focus()
  }catch(e){setError(errorText(e,t))}finally{setBusy(false)}
 }
 return <div className="chat-compose">
  <form className="button-row" onSubmit={e=>{e.preventDefault();void send()}}>
   <input ref={input} disabled={!able} aria-label={t('chatText')} placeholder={t('chatText')} value={text} onChange={e=>setText([...e.target.value].slice(0,30).join(''))}/>
   <button className="icon" type="button" disabled={!able} aria-label={t('emoji')} onClick={()=>void api<Emoji[]>('/live/emoticons'+query({room_id:room})).then(setEmojis).catch(e=>setError(errorText(e,t)))}><Smile size={17}/></button>
   <button className="icon primary" disabled={!able||busy||!text.trim()} aria-label={t('send')}><Send size={17}/></button>
  </form>
  <small>{able?[...text].length+'/30':t('loginRequired')}</small>
  {error&&<p role="alert">{error}</p>}
  {emojis&&<Modal title={t('emoji')} t={t} onClose={()=>setEmojis(undefined)}>
   {emojis.length===0&&<p>{t('noData')}</p>}
   <div className="emoji-grid">{emojis.map(e=><button title={e.emoji} key={e.emoticon_unique} disabled={e.perm!==1||busy} onClick={()=>void send(e.emoticon_unique)}>
     {e.url?<img src={e.url} alt={e.emoji}/>:e.emoji}{e.perm!==1&&<span>🔒</span>}
   </button>)}</div>
  </Modal>}
 </div>
}
