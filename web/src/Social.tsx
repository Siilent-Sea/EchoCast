import {useEffect,useRef,useState} from 'react'
import {Activity,ExternalLink,Radio,Tv} from 'lucide-react'
import {api,query} from './api'
import {Avatar,Empty,Modal,errorText} from './ui'
import type {Channel,Room,Status,View} from './types'
import type {T} from './i18n'
type Post={id:string;text:string;created_at:string;images:string[];link?:string;reservation?:string}
type ReplayUpload={title:string;published_at:number;link:string}
type Feed={posts:Post[];more?:boolean;offset?:string;state?:'visitor'|'logged'}
export function Social({channel,auth,t,configRevision,reload}:{channel?:Channel;auth:Status;t:T;configRevision:number;reload:()=>void}){
 const [provider,setProvider]=useState('bili')
 const [host,setHost]=useState('weibo.com')
 const [feed,setFeed]=useState<Feed>()
 const [busy,setBusy]=useState(false)
 const [loading,setLoading]=useState(false)
 const request=useRef<AbortController|null>(null)
 const [error,setError]=useState('')
 const [binding,setBinding]=useState(channel?.weibo_uid||'')
 const [cookie,setCookie]=useState('')
 const [modal,setModal]=useState(false)
 const [tick,setTick]=useState(0)
 useEffect(()=>{
  setFeed(undefined);setError('');setBinding(channel?.weibo_uid||'')
  setLoading(false)
  if(!channel||provider==='weibo'&&!channel.weibo_uid)return
  const ctl=new AbortController()
  request.current=ctl
  setLoading(true)
  const route='/dynamics/'+channel.uid+(provider==='weibo'?'/weibo'+query({host}):'')
  void api<Feed>(route,'GET',undefined,ctl.signal).then(v=>{if(!ctl.signal.aborted)setFeed(v)})
   .catch(e=>{if(!ctl.signal.aborted)setError(errorText(e,t))}).finally(()=>{if(!ctl.signal.aborted)setLoading(false)})
  return()=>ctl.abort()
 },[channel?.uid,channel?.weibo_uid,provider,host,tick,auth.account_gen])
 const doAction=(work:()=>Promise<unknown>)=>{
  setBusy(true);setError('')
  void work().catch(e=>setError(errorText(e,t))).finally(()=>setBusy(false))
 }
 const nextPage=async()=>{
  const signal=request.current?.signal
  if(!channel||!feed?.offset||!signal||signal.aborted)return
  setLoading(true);setError('')
  try{
   const next=await api<Feed>('/dynamics/'+channel.uid+query({offset:feed.offset}),'GET',undefined,signal)
   if(!signal.aborted)setFeed({...next,posts:[...new Map([...feed.posts,...next.posts].map(p=>[p.id,p])).values()]})
  }catch(e){if(!signal.aborted)setError(errorText(e,t))}
  finally{if(!signal.aborted)setLoading(false)}
 }
 const unboundWeibo=Boolean(channel&&provider==='weibo'&&!channel.weibo_uid)
 return <main className="workbench">
  <header className="workspace-head"><h1><Activity size={26}/>{t('social')}</h1>
   <div className="button-row"><div className="segmented"><button className={provider==='bili'?'selected':''} onClick={()=>setProvider('bili')}>{t('biliPlatform')}</button>
    <button className={provider==='weibo'?'selected':''} onClick={()=>setProvider('weibo')}>{t('weibo')}</button></div>
    {provider==='weibo'&&<select aria-label={t('weibo')} value={host} onChange={e=>setHost(e.target.value)}><option value="weibo.com">weibo.com</option><option value="m.weibo.cn">m.weibo.cn</option></select>}
    {provider==='weibo'&&auth.owner&&channel&&<button onClick={()=>setModal(true)}>{t('settings')}</button>}
    <button disabled={busy||loading} onClick={()=>setTick(n=>n+1)}>{t('refreshData')}</button></div>
  </header>
  {error&&<p role="alert" className="notice">{error}</p>}
  {(busy||loading)&&<p role="status">{t('check')}</p>}
  {provider==='weibo'&&feed?.state&&<p className="tag">{t(feed.state==='logged'?'logged':'guest')}</p>}
  {channel&&<div className="profile-row"><Avatar name={channel.alias} url={channel.face}/><strong>{channel.alias}</strong></div>}
  <div className="social-grid">{feed?.posts.map(post=><article className="surface" key={post.id}>
   <div className="section-title"><time>{new Date(post.created_at).toLocaleString()}</time>{post.link&&<a aria-label={t('openBili')} href={post.link} target="_blank" rel="noreferrer"><ExternalLink size={17}/></a>}</div>
   <p className="post-text">{post.text}</p>
   {post.reservation&&<div className="notice">{t('reservation')} · {post.reservation}</div>}
   {post.images.length>0&&<div className="post-images">{post.images.map((src,i)=><img key={i} src={src} loading="lazy" alt=""/>)}</div>}
  </article>)}</div>
  {!busy&&!loading&&!feed?.posts.length&&(unboundWeibo?
   <Empty icon={<Activity size={24}/>} title={t('weiboUnbound')}>
    {auth.owner&&<button className="primary" onClick={()=>setModal(true)}>{t('weiboBindAction')}</button>}
   </Empty>:
   <Empty icon={<Activity size={24}/>} title={t('noData')}>
    <button type="button" onClick={()=>setTick(n=>n+1)}>{t('refreshData')}</button>
    {channel&&provider==='bili'&&<a className="button" href={'https://space.bilibili.com/'+encodeURIComponent(channel.uid)+'/dynamic'} target="_blank" rel="noreferrer"><ExternalLink size={15}/>{t('openBili')}</a>}
   </Empty>)}
  {feed?.more&&feed.offset&&<button disabled={busy||loading} onClick={()=>void nextPage()}>{t('loadMore')}</button>}
  {modal&&channel&&<Modal title={t('weibo')} t={t} onClose={()=>{setModal(false);setCookie('')}}>
   <form className="fields" onSubmit={e=>{e.preventDefault();doAction(async()=>{
    await api('/channels/'+channel.uid,'PATCH',{expected_revision:configRevision,weibo_uid:binding})
    reload()
    setTick(n=>n+1)
   })}}>
    <label>{t('weiboBinding')}<input value={binding} placeholder="https://weibo.com/u/1234567890" onChange={e=>setBinding(e.target.value)}/></label>
    <button className="primary" disabled={busy}>{t('save')}</button>
   </form>
   <details className="advanced-box">
    <summary>{t('weiboAdvancedCookie')}</summary>
    <form className="fields" onSubmit={e=>{e.preventDefault();doAction(async()=>{
     await api('/auth/weibo/credentials','POST',{host,uid:binding,cookie});setCookie('');setTick(n=>n+1)
    })}}>
     <label>{host} · Cookie<input autoComplete="off" type="password" value={cookie} onChange={e=>setCookie(e.target.value)}/></label>
     <div className="button-row"><button className="primary" disabled={busy||!cookie||!binding}>{t('verifySession')}</button>
      <button type="button" className="danger" disabled={busy} onClick={()=>doAction(async()=>{await api('/auth/weibo/credentials','POST',{host,uid:'',cookie:''});setTick(n=>n+1)})}>{t('signOut')}</button></div>
    </form>
   </details>
   {error&&<p role="alert">{error}</p>}
  </Modal>}
 </main>
}

export function StatusDrawer({channel,status,auth,t,catalogVersion,onClose,onNavigate}:{
 channel?:Channel;status?:Room;auth:Status;t:T;catalogVersion:number;onClose:()=>void;onNavigate?:(view:View)=>void
}){
 const [last,setLast]=useState<Room>()
 const [offline,setOffline]=useState(false)
 const [replay,setReplay]=useState<ReplayUpload|null>()
 const [replayError,setReplayError]=useState(false)
 const [dynamic,setDynamic]=useState<Post|null>()
 const [dynamicError,setDynamicError]=useState(false)
 useEffect(()=>{if(status)setLast(status)},[status])
 useEffect(()=>{
  if(!channel?.room_id||channel.room_id==='0')return
  const ctl=new AbortController()
  const refresh=()=>void api<Room>('/live/status'+query({room_id:channel.room_id}),'GET',undefined,ctl.signal)
   .then(room=>{if(!ctl.signal.aborted){setLast(room);setOffline(false)}})
   .catch(()=>{if(!ctl.signal.aborted)setOffline(true)})
  if(!status)refresh()
  const fallback=setInterval(refresh,30_000)
  return()=>{ctl.abort();clearInterval(fallback)}
 },[channel?.room_id,auth.account_gen])
 const uid=channel?.uid
 useEffect(()=>{
  setReplay(undefined);setReplayError(false)
  if(!uid)return
  const ctl=new AbortController()
  void api<{replay:ReplayUpload|null}>('/channels/'+uid+'/latest-replay','GET',undefined,ctl.signal)
   .then(result=>{if(!ctl.signal.aborted)setReplay(result.replay)})
   .catch(()=>{if(!ctl.signal.aborted)setReplayError(true)})
  return()=>ctl.abort()
 },[uid,catalogVersion,auth.account_gen])
 useEffect(()=>{
  setDynamic(undefined);setDynamicError(false)
  if(!uid)return
  const ctl=new AbortController()
  void api<Feed>('/dynamics/'+uid,'GET',undefined,ctl.signal)
   .then(feed=>{
    if(!ctl.signal.aborted)setDynamic(feed.posts.reduce<Post|null>((latest,post)=>!latest||post.created_at>latest.created_at?post:latest,null))
   }).catch(()=>{if(!ctl.signal.aborted)setDynamicError(true)})
  return()=>ctl.abort()
 },[uid,auth.account_gen])
 const hasRoom=Boolean(channel?.room_id&&channel.room_id!=='0')
 return <Modal title={channel?.alias||t('live')} t={t} onClose={onClose}>
  {channel&&<div className="profile-row"><Avatar name={channel.alias} url={channel.face} size={50}/><div><strong>{last?.title||channel.alias}</strong>
   <p>{last?(last.live_status===1?<span className="live-badge"><i/>{t('liveNow')}</span>:t('offline')):t('check')}</p></div></div>}
  {last&&<p className="time-code">{t('online')} {last.online.toLocaleString()}{last.area_name?' · '+last.area_name:''}</p>}
  {offline&&<p role="status">{t('unavailable')}</p>}
  {hasRoom&&<div className="button-row">
   {onNavigate&&<button type="button" className="primary" onClick={()=>onNavigate('live')}><Tv size={15}/>{t('openInLive')}</button>}
   <a className="button" href={'https://live.bilibili.com/'+channel!.room_id} target="_blank" rel="noreferrer"><ExternalLink size={15}/>{t('openBili')}</a>
  </div>}
  {channel&&<div className="status-updates">
   <section>
    <h3>{t('latestReplay')}</h3>
    {replay?<><a href={replay.link} target="_blank" rel="noreferrer">{replay.title}</a>
     <time dateTime={new Date(replay.published_at*1000).toISOString()}>{new Date(replay.published_at*1000).toLocaleString()}</time>
     {onNavigate&&<div><button type="button" onClick={()=>onNavigate('radio')}><Radio size={15}/>{t('openInRadio')}</button></div>}</>:
     <p className="subtle">{t(replayError?'unavailable':replay===null?'noData':'check')}</p>}
   </section>
   <section>
    <h3>{t('latestDynamic')}</h3>
    {dynamic?<><p className="status-dynamic">{dynamic.text||dynamic.reservation}</p>
     <time dateTime={dynamic.created_at}>{new Date(dynamic.created_at).toLocaleString()}</time>
     <div className="button-row">
      {onNavigate&&<button type="button" onClick={()=>onNavigate('social')}><Activity size={15}/>{t('openInSocial')}</button>}
      {dynamic.link&&<a className="button" href={dynamic.link} target="_blank" rel="noreferrer"><ExternalLink size={15}/>{t('openBili')}</a>}
     </div></>:
     <p className="subtle">{t(dynamicError?'unavailable':dynamic===null?'noData':'check')}</p>}
   </section>
  </div>}
 </Modal>
}
