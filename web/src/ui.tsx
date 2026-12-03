import { useEffect,useRef,useState,type ReactNode } from 'react'
import {createPortal} from 'react-dom'
import {Radio, X} from 'lucide-react'
import {APIError} from './api'
import type{T} from './i18n'

export function stored<T>(key:string,initial:T):T{
  try {const value=localStorage.getItem('echocast-'+key);return value===null?initial:JSON.parse(value) as T}
  catch {return initial}
}
export function save<T>(key:string,value:T){try{localStorage.setItem('echocast-'+key,JSON.stringify(value))}catch{}}
export function errorText(e:unknown,t:T):string{
  if(e instanceof APIError){
    switch(e.code){
      case 'lyrics_unavailable':
      case 'archive_unavailable':
      case 'weibo_unavailable':
        return t('unavailable')
      case 'bilibili_login_required':
        return t('loginRequired')
      case 'bilibili_csrf_required':
        return t('csrfRequired')
      case 'ffmpeg_unavailable':
        return t('ffmpegMissing')
      case 'empty_catalog':
        return t('emptyCatalog')
      case 'invalid_channel':
        return t('errInvalidChannel')
      case 'room_not_configured':
        return t('errRoomNotConfigured')
      case 'recording_capacity':
        return t('errRecordingCapacity')
      case 'send_interval':
        return t('errSendInterval')
      case 'emoticon_locked':
        return t('errEmoticonLocked')
      case 'destination_forbidden':
        return t('errDestinationForbidden')
      case 'invalid_playlist_input':
        return t('errInvalidPlaylist')
      case 'channel_not_found':
      case 'resource_unavailable':
      case 'program_unavailable':
      case 'root_not_found':
      case 'not_found':
        return t('errNotFound')
      case 'revision_conflict':
      case 'revision_or_interval_conflict':
      case 'invalid_queue_transition':
        return t('stale')
    }
    if(e.status===403)return t('denied')
    if(e.status===429)return t('cooldownError')
    if(e.upstream!==undefined)return t('error')+' (B 站 '+e.upstream+')'
  }
  if(e instanceof Error&&e.message==='not_found')return t('errNotFound')
  return t('error')
}
export function Mark({className=''}:{className?:string}){
  return <svg className={className} aria-hidden="true" width="37" height="37" viewBox="0 0 40 40" fill="none">
    <rect x="1" y="1" width="38" height="38" rx="11" fill="currentColor" fillOpacity=".13"/>
    <path d="M11 11a13 13 0 0 0 0 18m18-18a13 13 0 0 1 0 18M15 15a7 7 0 0 0 0 10m10-10a7 7 0 0 1 0 10" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round"/>
    <circle cx="20" cy="20" r="2.6" fill="currentColor"/>
  </svg>
}
export function Avatar({name,url,size=36}:{name:string;url?:string;size?:number}){
  const [attempt,setAttempt]=useState(0)
  useEffect(()=>setAttempt(0),[url])
  return <span className="avatar" style={{width:size,height:size}}>
    {url&&attempt<2 ? <img alt="" src={url+(attempt===1?(url.includes('?')?'&':'?')+'retry=1':'')} onError={()=>setAttempt(n=>n+1)}/> : [...name][0]||'E'}
  </span>
}
export function Empty({title,detail,icon,children}:{title:string;detail?:string;icon?:ReactNode;children?:ReactNode}){
  return <div className="empty"><div className="empty-mark">{icon??<Radio size={24}/>}</div><h3>{title}</h3>{detail&&<p>{detail}</p>}{children&&<div className="empty-actions">{children}</div>}</div>
}
export function Modal({title,onClose,children,t,dismissible=true}:{title:string;onClose:()=>void;children:ReactNode;t:T;dismissible?:boolean}){
  const dialog=useRef<HTMLDialogElement>(null)
  useEffect(()=>{
    const element=dialog.current
    const trigger=document.activeElement
    element?.showModal()
    return ()=>{
      element?.close()
      if(trigger instanceof HTMLElement&&trigger.isConnected)trigger.focus({preventScroll:true})
    }
  },[])
  return createPortal(<dialog ref={dialog} onCancel={event=>{event.preventDefault();if(dismissible)onClose()}} onClick={event=>{if(dismissible&&event.target===event.currentTarget)onClose()}}>
    <section className="modal-content"><header><h2>{title}</h2>{dismissible&&<button className="icon" aria-label={t('close')} onClick={onClose}><X size={20}/></button>}</header>{children}</section>
  </dialog>,document.getElementById('portal')!)
}
