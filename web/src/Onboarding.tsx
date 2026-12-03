import {useEffect,useRef,useState} from 'react'
import {ArrowRight,LayoutGrid,Plus,Radio,ScanLine,Search} from 'lucide-react'
import {api,APIError,query} from './api'
import {Avatar,Mark,Modal,errorText} from './ui'
import type {Channel,Profile,Status} from './types'
import type {Locale,T} from './i18n'

export function AccountKeepalive({status,locale,t}:{status:Status;locale:Locale;t:T}){
 const label=status.session_expired?'sessionExpired':status.account_unavailable?'accountUnavailable':status.keepalive_enabled?'keepaliveEnabled':status.logged_in?'keepaliveLegacy':'guest'
 const times=[['keepaliveLastRefresh',status.last_refreshed_at],['keepaliveLastCheck',status.last_refresh_check_at]] as const
 return <div className={'account-keepalive'+(status.session_expired?' notice':'')} role="status">
  <strong>{t(label)}</strong>
  {times.map(([key,value])=>value&&<small key={key}>{t(key)} · <time dateTime={value}>{new Date(value).toLocaleString(locale)}</time></small>)}
 </div>
}

export function QR({onClose,onSigned,onChecked,status,locale,t,initialScan=false}:{onClose:()=>void;onSigned:(account:Status)=>void;onChecked:(status:Status)=>void;status:Status;locale:Locale;t:T;initialScan?:boolean}){
 const [qr,setQR]=useState<{id:string;image:string}>()
 const [feedback,setFeedback]=useState('')
 const [hint,setHint]=useState<'qrDetail'|'qrConfirm'|'qrReconnect'>('qrDetail')
 const hasAccount=status.logged_in||status.session_expired||status.keepalive_enabled||status.account_unavailable
 const [generation,setGeneration]=useState(initialScan||!hasAccount?1:0)
 const [expectedAccount,setExpectedAccount]=useState<number>()
 const [verifyAttempt,setVerifyAttempt]=useState(0)
 const [checking,setChecking]=useState(false)
 const [checkFailed,setCheckFailed]=useState(false)
 const scanning=generation>0
 const start=()=>{
  setQR(undefined);setFeedback('');setHint('qrDetail');setExpectedAccount(undefined);setGeneration(n=>n+1)
 }
 useEffect(()=>{
  if(!scanning)return
  const controller=new AbortController()
  let timer=0
  const generate=async()=>{
   try{
    const value=await api<{id:string;image:string}>('/auth/qr/generate','POST',{},controller.signal)
    if(controller.signal.aborted)return
    setQR(value)
    let failures=0
    const poll=async()=>{
     try{
      const result=await api<{code:number;account_gen?:number}>('/auth/qr/poll'+query({id:value.id}),'GET',undefined,controller.signal)
      if(controller.signal.aborted)return
      failures=0
      if(result.code===0){setQR(undefined);setExpectedAccount(result.account_gen??status.account_gen+1);return}
      if(result.code===86038){setQR(undefined);setFeedback(t('qrExpired'));return}
      if(result.code!==86090&&result.code!==86101){setQR(undefined);setFeedback(t('error')+' (B 站 '+result.code+')');return}
      setHint(result.code===86090?'qrConfirm':'qrDetail')
      timer=window.setTimeout(poll,1800)
     }catch(e){
      if(controller.signal.aborted)return
      if(e instanceof APIError&&e.code==='qr_credentials_incomplete')setFeedback(t('qrIncomplete'))
      else if(e instanceof APIError&&e.code==='qr_expired')setFeedback(t('qrExpired'))
      else if((!(e instanceof APIError)||e.code==='operation_failed'||e.code==='qr_busy')&&++failures<=3){
       setHint('qrReconnect');timer=window.setTimeout(poll,1800*failures);return
      }else setFeedback(errorText(e,t))
      setQR(undefined)
     }
    }
    timer=window.setTimeout(poll,1800)
   }catch(e){if(!controller.signal.aborted)setFeedback(errorText(e,t))}
  }
  void generate()
  return()=>{controller.abort();clearTimeout(timer)}
 },[generation])
 useEffect(()=>{
  if(expectedAccount===undefined)return
  const controller=new AbortController()
  setFeedback('')
  void api<Status>('/auth/status','GET',undefined,controller.signal).then(account=>{
   if(controller.signal.aborted)return
   onChecked(account)
   if(account.account_gen===expectedAccount&&account.logged_in){onClose();onSigned(account)}
   else if(account.account_gen!==expectedAccount){setExpectedAccount(undefined);setFeedback(t('stale'))}
   else setFeedback(t('qrUnverified'))
  }).catch(()=>{if(!controller.signal.aborted)setFeedback(t('qrUnverified'))})
  return()=>controller.abort()
 },[expectedAccount,verifyAttempt])
 const check=async()=>{
  setChecking(true);setCheckFailed(false)
  try{onChecked(await api<Status>('/auth/keepalive/check','POST'))}
  catch{setCheckFailed(true)}
  finally{setChecking(false)}
 }
 const logout=async()=>{
  try{await api('/auth/logout','POST',{});onChecked(await api<Status>('/auth/status'));onClose()}
  catch(e){setFeedback(errorText(e,t))}
 }
 return <Modal title={t(scanning?'qr':'biliAccount')} onClose={onClose} t={t}>
  {hasAccount&&!scanning&&<div className="stack">
   {status.logged_in&&<div className="profile-row"><Avatar name={status.name||'B'} url={status.face} size={48}/><strong>{status.name||'Bilibili'}</strong><span>UID {status.uid}</span>{!!status.vip&&<span className="tag">VIP</span>}</div>}
   <AccountKeepalive status={status} locale={locale} t={t}/>
   <div className="button-row">
    {(status.keepalive_enabled||status.session_expired)&&<button type="button" disabled={checking} onClick={()=>void check()}>{t(checking?'keepaliveChecking':'keepaliveCheck')}</button>}
    <button type="button" onClick={start}>{t('qr')}</button>
    <button type="button" onClick={()=>void logout()}>{t('signOut')}</button>
   </div>
   {checkFailed&&<p className="notice" role="alert">{t('keepaliveCheckFailed')}</p>}
  </div>}
  {scanning&&!feedback&&<div className="qr-body">
   <p role="status">{t(expectedAccount!==undefined?'qrSaved':qr?hint:'check')}</p>
   {qr&&<img alt={t('qr')} src={qr.image}/>}
   {qr&&<div className="stack"><small className="subtle">{t('qrPrivacyHint')}</small><small className="subtle">{t('qrWifiHint')}</small></div>}
  </div>}
  {feedback&&<div role="alert">{feedback} {expectedAccount!==undefined&&<button onClick={()=>setVerifyAttempt(n=>n+1)}>{t('qrVerify')}</button>}
   <button onClick={start}>{t(expectedAccount!==undefined?'qr':'retry')}</button></div>}
 </Modal>
}
const channelSubtitle=(c:Channel,t:T)=>{
 if(c.source){
  const matched=c.sources?.find(s=>s.kind+':'+s.id===c.source)
  if(matched?.name)return matched.name
 }
 return t('space')
}
export function Welcome({channels,last,t,onChoose,onAdd,onQR,onImport,canAdd,owner,liveByUID={},onBrowseWall}:{
 channels:Channel[];last:string;onChoose:(c:Channel)=>void;onAdd:()=>void;onQR:()=>void;onImport:()=>void;t:T;canAdd:boolean;owner:boolean;
 liveByUID?:Record<string,boolean>;onBrowseWall?:()=>void
}){
 const previous=channels.find(c=>c.uid===last)
 if(channels.length>0){
  return <main className="welcome-workspace">
   <section className="welcome-channels">
    <div className="section-title">
     <div className="button-row">
      <h1>{t('myChannels')}</h1>
      <span className="counter">{channels.length}</span>
     </div>
     <div className="button-row">
      {previous&&<button className="primary" onClick={()=>onChoose(previous)}>{t('continue')}<ArrowRight size={17}/></button>}
      {canAdd&&<button onClick={onAdd}><Plus size={18}/>{t('add')}</button>}
      {owner&&canAdd&&<button onClick={onImport}>{t('followImport')}</button>}
      {onBrowseWall&&<button onClick={onBrowseWall}><LayoutGrid size={17}/>{t('browseWallFirst')}</button>}
      {owner&&<button onClick={onQR}><ScanLine size={18}/>{t('qr')}</button>}
     </div>
    </div>
    <div className="channel-grid">
     {channels.map(c=><button className="channel-card" key={c.uid} onClick={()=>onChoose(c)}>
      <Avatar name={c.alias} url={c.face} size={48}/>
      <span><strong>{c.alias}</strong><small>{channelSubtitle(c,t)}</small></span>
      {liveByUID[c.uid]&&<span className="live-badge"><i aria-hidden="true"/>{t('liveNow')}</span>}
      <ArrowRight size={18}/>
     </button>)}
     {canAdd&&<button className="channel-card add-card" onClick={onAdd}><Plus size={23}/>{t('add')}</button>}
    </div>
   </section>
  </main>
 }
 return <main className="welcome-workspace">
  <section className="welcome-intro">
   <div className="echo-orbits" aria-hidden="true"><i/><i/><i/><i/><Mark/></div>
   <div className="intro-content">
    <p className="kicker"><Radio size={16}/> EchoCast · {t('brand')}</p>
    <h1>{t('welcome').split('，').map((phrase,i)=><span key={phrase}>{i===0?phrase+'，':phrase}</span>)}</h1>
    <p className="intro-detail">{t('welcomeDetail')}</p>
    <div className="button-row">
     {canAdd&&<button className="primary" onClick={onAdd}><Plus size={18}/>{t('add')}</button>}
     {owner&&canAdd&&<button onClick={onImport}>{t('followImport')}</button>}
     {owner&&<button onClick={onQR}><ScanLine size={18}/>{t('qr')}</button>}
     {onBrowseWall&&<button onClick={onBrowseWall}><LayoutGrid size={17}/>{t('browseWallFirst')}</button>}
    </div>
   </div>
  </section>
  <section className="welcome-channels">
   <div className="channel-grid">
    <article className="surface"><h3>1 · {t('qr')}</h3><p className="subtle">{t('qrPrivacyHint')}</p></article>
    <article className="surface"><h3>2 · {t('add')}</h3><p className="subtle">{t('uid')}</p></article>
    <article className="surface"><h3>3 · {t('radio')} / {t('wall')}</h3><p className="subtle">{t('wallAddHint')}</p></article>
   </div>
  </section>
 </main>
}
export function AddChannel({onClose,onChanged,revision,auth,t,initialImport=false,existingUIDs=[]}:{initialImport?:boolean;onClose:()=>void;onChanged:(added?:boolean)=>void;revision:number;auth:Status;t:T;existingUIDs?:string[]}){
 const [mode,setMode]=useState<'single'|'import'>(initialImport&&auth.logged_in?'import':'single')
 const [value,setValue]=useState('')
 const [profiles,setProfiles]=useState<Profile[]>([])
 const [uid,setUID]=useState('')
 const [accent,setAccent]=useState('#35c9ad')
 const [alias,setAlias]=useState('')
 const [source,setSource]=useState('')
 const [note,setNote]=useState('')
 const [error,setError]=useState('')
 const [busy,setBusy]=useState(false)
 const [follow,setFollow]=useState<Channel[]>([])
 const [page,setPage]=useState(1)
 const [total,setTotal]=useState(0)
 const [search,setSearch]=useState('')
 const [pages,setPages]=useState<Record<number,Channel[]>>({})
 const pageCache=useRef<Record<number,Channel[]>>({})
 const [searchPage,setSearchPage]=useState(1)
 const [searched,setSearched]=useState(0)
 const searchActive=search.trim().length>0
 const [selected,setSelected]=useState<string[]>([])
 const grid=useRef<HTMLDivElement>(null)
 const [selection,setSelection]=useState<{x:number;y:number;w:number;h:number}>()
 const down=useRef<{x:number;y:number;selected:string[]}|null>(null)
 const suppress=useRef(false)
 const probeSequence=useRef(0)
 const probeController=useRef<AbortController|null>(null)
 useEffect(()=>()=>probeController.current?.abort(),[])
 const report=(e:unknown)=>setError(errorText(e,t))
 const select=(p:Profile)=>{setUID(p.uid);setAccent(p.accent);setAlias(p.alias);setSource(p.source)}
 const probe=async()=>{
  probeController.current?.abort()
  const controller=new AbortController()
  probeController.current=controller
  const request=++probeSequence.current
  setBusy(true);setError('');setProfiles([]);setUID('');setNote('')
  try{
   const r=await api<{options:Profile[];note:string}>('/channels/probe','POST',{value},controller.signal)
   if(controller.signal.aborted||request!==probeSequence.current)return
   setProfiles(r.options);setNote(r.note)
   if(r.options.length===1)select(r.options[0])
  }catch(e){if(!controller.signal.aborted&&request===probeSequence.current)report(e)}
  finally{if(request===probeSequence.current)setBusy(false)}
 }
 useEffect(()=>{
  if(mode!=='import')return
  const controller=new AbortController()
  setBusy(true);setError('')
  void api<{items:Channel[];total:number}>('/channels/followings'+query({page}),'GET',undefined,controller.signal)
    .then(r=>{
    if(controller.signal.aborted)return
    setFollow(r.items)
    pageCache.current={...pageCache.current,[page]:r.items}
    setPages(pageCache.current)
    if(page===1)setTotal(r.total)
    setBusy(false)
   })
   .catch(e=>{if(!controller.signal.aborted){report(e);setBusy(false)}})
  return()=>controller.abort()
 },[mode,page,auth.account_gen])
 useEffect(()=>{
  pageCache.current={}
  setPages({});setTotal(0);setFollow([]);setSelected([]);setPage(1)
 },[auth.account_gen])
 useEffect(()=>setSearchPage(1),[search])
 useEffect(()=>{
  if(!searchActive||mode!=='import'||total===0)return
  const controller=new AbortController()
  const count=Math.ceil(total/50)
  const load=async()=>{
   for(let current=1;current<=count&&!controller.signal.aborted;current++){
    if(!pageCache.current[current]){
     try{
      const result=await api<{items:Channel[]}>('/channels/followings'+query({page:current}),'GET',undefined,controller.signal)
      if(controller.signal.aborted)return
      pageCache.current={...pageCache.current,[current]:result.items}
      setPages(pageCache.current)
     }catch(e){if(!controller.signal.aborted)report(e);return}
     await new Promise(resolve=>setTimeout(resolve,400))
    }
    if(!controller.signal.aborted)setSearched(current)
   }
  }
  void load()
  return()=>{controller.abort();setSearched(0)}
 },[searchActive,mode,total,auth.account_gen])
 const committedResults=searchActive
  ?Array.from(new Map(Object.values(pages).flat().map(c=>[c.uid,c])).values()).filter(c=>(c.name+' '+c.uid).toLowerCase().includes(search.trim().toLowerCase()))
  :follow
 const displayed=searchActive?committedResults.slice((searchPage-1)*50,searchPage*50):follow
 const existingSet=new Set(existingUIDs)
 const commit=async()=>{
  setBusy(true);setError('')
  try{
   if(mode==='single')await api('/channels','POST',{uid,alias,accent,source,expected_revision:revision})
   else{
    let base=revision
    for(let from=0;from<selected.length;from+=80){
     const result=await api<{revision:number}>('/channels/batch-import','POST',{uids:selected.slice(from,from+80),expected_revision:base})
     base=result.revision
    }
   }
   onChanged(true);onClose()
  }catch(e){onChanged(false);report(e)}finally{setBusy(false)}
 }
 const profile=profiles.find(c=>c.uid===uid)
 return <Modal title={t('add')} onClose={onClose} t={t}>
  {auth.logged_in&&<div className="segmented">
   <button className={mode==='single'?'selected':''} onClick={()=>setMode('single')}>{t('probe')}</button>
   <button className={mode==='import'?'selected':''} onClick={()=>setMode('import')}>{t('import')}</button>
  </div>}
  {mode==='single'?<>
   <form className="button-row" onSubmit={e=>{e.preventDefault();void probe()}}>
    <input aria-label={t('uid')} placeholder={t('uid')} value={value} onChange={e=>{
     probeController.current?.abort();probeSequence.current++
     setValue(e.target.value);setUID('');setProfiles([]);setNote('');setError('');setBusy(false)
    }} required/>
    <button className="primary" disabled={busy}><Search size={17}/>{t('probe')}</button>
   </form>
   {note&&<p role="status">{t('resolved')}</p>}
   {profiles.length>1&&<p>{t('choose')}</p>}
   {profiles.map(c=><button className={'channel-card '+(uid===c.uid?'selected':'')} key={c.uid} onClick={()=>select(c)}>
    <Avatar name={c.name} url={c.face}/><span><strong>{c.name}</strong><small>UID {c.uid} · {c.room_id||'—'}</small></span>
   </button>)}
   {profile&&<div className="fields">
    <label>{t('alias')}<input value={alias} onChange={e=>setAlias(e.target.value)}/></label>
    <label>{t('source')}<select value={source} onChange={e=>setSource(e.target.value)}><option value="">{t('space')}</option>{profile.sources?.map(s=><option key={s.kind+s.id} value={s.kind+':'+s.id}>{s.name}</option>)}</select></label>
    <label>{t('accent')}<input type="color" value={accent} onChange={e=>setAccent(e.target.value)}/></label>
    <div className="swatches">{profile.palette.map(sw=><button key={sw.hex} aria-label={sw.hex} title={sw.coverage.toFixed(1)+'%'} className={sw.hex===accent?'selected':''} style={{backgroundColor:sw.hex}} onClick={()=>setAccent(sw.hex)}/>)}</div>
   </div>}
  </>:<>
   <input aria-label={t('search')} placeholder={t('search')} value={search} onChange={e=>setSearch(e.target.value)}/>
   <p className="subtle">{t('importHint')}</p>
   <div className="following-grid" ref={grid} onPointerDown={e=>{
    if(e.pointerType!=='mouse'||e.button!==0)return
    down.current={x:e.clientX,y:e.clientY,selected}
    suppress.current=false
   }} onPointerMove={e=>{
    const a=down.current,g=grid.current
    if(!a||!g||!e.buttons)return
    if(Math.abs(e.clientX-a.x)+Math.abs(e.clientY-a.y)<8&&!suppress.current)return
    if(!suppress.current)g.setPointerCapture(e.pointerId)
    suppress.current=true
    const box={x:Math.min(a.x,e.clientX),y:Math.min(a.y,e.clientY),w:Math.abs(a.x-e.clientX),h:Math.abs(a.y-e.clientY)}
    const ids=Array.from(g.querySelectorAll<HTMLElement>('[data-uid]')).filter(el=>{
     const r=el.getBoundingClientRect()
     return !existingSet.has(el.dataset.uid||'')&&r.left<box.x+box.w&&r.right>box.x&&r.top<box.y+box.h&&r.bottom>box.y
    }).map(el=>el.dataset.uid!)
    setSelected(Array.from(new Set([...a.selected,...ids])))
    setSelection(box)
   }} onPointerUp={()=>{down.current=null;setSelection(undefined)}} onPointerCancel={()=>{down.current=null;setSelection(undefined)}}>
    {displayed.map(c=>{
     const exists=existingSet.has(c.uid)
     return <button type="button" data-uid={c.uid} disabled={exists} className={'channel-card '+(selected.includes(c.uid)?'selected':'')} key={c.uid} onClick={()=>{
      if(suppress.current||exists)return
      setSelected(ids=>ids.includes(c.uid)?ids.filter(x=>x!==c.uid):[...ids,c.uid])
     }}><Avatar name={c.name} url={c.face}/><span><strong>{c.name}</strong><small>UID {c.uid}</small></span>{exists&&<span className="tag">{t('alreadyAdded')}</span>}</button>
    })}
    {selection&&<div className="selection-box" style={{left:selection.x,top:selection.y,width:selection.w,height:selection.h}}/>}
   </div>
   {!busy&&!displayed.length&&<p className="subtle">{searchActive?t('noFollowMatch'):t('noData')}</p>}
   {searchActive&&searched<Math.ceil(total/50)&&<p className="subtle" role="status">{t('check')} · {searched} / {Math.ceil(total/50)}</p>}
   <div className="button-row"><button disabled={busy||(searchActive?searchPage:page)<=1} onClick={()=>searchActive?setSearchPage(p=>p-1):setPage(p=>p-1)}>{t('previous')}</button>
    <span>{searchActive?searchPage:page} / {Math.max(1,Math.ceil((searchActive?committedResults.length:total)/50))}</span>
    <button disabled={busy||(searchActive?searchPage*50>=committedResults.length:page*50>=total)} onClick={()=>searchActive?setSearchPage(p=>p+1):setPage(p=>p+1)}>{t('next')}</button>
    <span>{t('selected')} {selected.length}</span></div>
  </>}
  {busy&&<p role="status">{t('check')}</p>}
  {error&&<p role="alert">{error}</p>}
  <div className="button-row"><button className="primary" disabled={busy||(mode==='single'?!uid:!selected.length)} onClick={()=>void commit()}>{mode==='single'?t('add'):t('import')}</button></div>
 </Modal>
}
