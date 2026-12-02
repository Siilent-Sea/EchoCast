import {useEffect,useRef,useState} from 'react'
import {FolderOpen,HardDrive,Radio,Settings2} from 'lucide-react'
import {api,query} from './api'
import {Player,type Controls} from './Player'
import {Empty,Modal,errorText,save,stored} from './ui'
import {timestamp,type Capabilities,type Plan,type Root,type Status} from './types'
import type {T,Key} from './i18n'

type Room={room_id:string;uid:string;name:string;title?:string;state:string;started_at:string;reason?:string;auto:boolean;quality:number}
type File={container?:string;file_id:string;name:string;room_id:string;duration_ms:number;state:string;sidecar_status:string;bytes:number;interruption_reason?:string;started_at:string}
type RecSettings={root_id:string;auto_record:boolean;keep_alive_for_auto_record:boolean;custom_template:boolean;template:string;
 max_concurrent:number;reserve_mb:number;low_mb:number;split_mb:number;split_sec:number;split_title:boolean;cover:boolean;webhook_url:string;webhook_version:number;allow_private_webhooks:boolean;skip_pattern:string}
type SettingsResult={revision:number;settings:RecSettings}
type Log={at:string;room_id:string;event:string}
type Bullet={time_ms:number;text:string}
const tabs=['rooms','recordedFiles','runtimeLogs','settings'] as const
function Replay({file,t,onClose,muted}:{file:File;t:T;onClose:()=>void;muted:boolean}){
 const [offset,setOffset]=useState(0)
 const [origin,setOrigin]=useState(0)
 const [now,setNow]=useState(0)
 const [chat,setChat]=useState<Bullet[]>([])
 const [failed,setFailed]=useState('')
 const [overlay,setOverlay]=useState(true)
 const [preparing,setPreparing]=useState(false)
 const [duration,setDuration]=useState(file.duration_ms/1000)
 const video=useRef<HTMLVideoElement>(null)
 const controls=useRef<Controls|null>(null)
 const local=file.state==='local'||file.container==='mp4'
 const safari=/iPhone|iPad|iPod/.test(navigator.userAgent)||navigator.vendor==='Apple Computer, Inc.'
 const route='/api/v1/recorder/replay/'+file.file_id
 useEffect(()=>{
  if(local)return
  const ctl=new AbortController()
  void api<Bullet[]>('/recorder/danmaku/'+file.file_id,'GET',undefined,ctl.signal).then(setChat).catch(()=>{})
  return()=>ctl.abort()
 },[file.file_id])
 const prepare=async(signal:AbortSignal):Promise<Plan>=>{
  const address=route+query({start:offset,format:safari&&!local?'mp4':'flv'})
  setPreparing(true);setFailed('')
  try{
   const response=await fetch(address,{method:'HEAD',signal})
   if(!response.ok)throw new Error('unavailable')
   const start=Number(response.headers.get('X-EchoCast-Origin-MS')||0)/1000
   if(!signal.aborted){setOrigin(start);setNow(start)}
   const media_handle=address
   return {plan_id:address,generation:0,container:local||safari?'mp4':'flv',transport:local||safari?'http':'http-flv',media_handle,
    seek_model:local?'range':'keyframe',fallbacks:[],degraded:false,quality:0}
  }catch(e){if(!signal.aborted)setFailed(t('streamError'));throw e}
  finally{if(!signal.aborted)setPreparing(false)}
 }
 const active=chat.filter(e=>e.time_ms/1000<=now&&e.time_ms/1000>now-7).slice(-16)
 return <Modal title={file.name} t={t} onClose={onClose}>
  <Player t={t} heading={file.name} defaultMuted={muted} theater={false} video={video} controls={controls}
   source={{key:file.file_id+':'+offset,offset:local?offset:0,load:prepare}} onTime={seconds=>{
    if(local&&video.current&&Number.isFinite(video.current.duration))setDuration(video.current.duration)
    setNow(seconds+(local?0:origin))
   }}>
   {!local&&overlay&&<div className="floating-chat replay-chat" aria-hidden="true">{active.map((row,i)=><span key={row.time_ms+':'+row.text} style={{top:(i%5)*13+6+'%',animation:'none',transform:'translateX('+Math.max(-100,100-(now-row.time_ms/1000)*30)+'%)'}}>{row.text}</span>)}</div>}
  </Player>
  {failed&&<p role="alert">{failed}</p>}
  {preparing&&<p>{t('check')}</p>}
  {!local&&<div className="button-row">
   <label>{t('start')} <input type="number" min={0} max={duration} step={.5} value={offset} onChange={e=>{const n=+e.target.value;if(n>=0&&n<=duration)setOffset(n)}}/></label>
   <input type="range" aria-label={t('seekForward')} min={0} max={duration||1} step={.1} defaultValue={0} onPointerUp={e=>setOffset(+e.currentTarget.value)} onKeyUp={e=>setOffset(+e.currentTarget.value)}/>
   <span className="time-code">{timestamp(now)} / {timestamp(duration)}</span>
   <button aria-pressed={overlay} onClick={()=>setOverlay(v=>!v)}>{t('chat')}</button>
  </div>}
 </Modal>
}
export function Recorder({t,auth,roots,cap,changes,muted,onSettings,tray,setTray}:{t:T;auth:Status;roots:Root[];cap?:Capabilities;changes:number;muted:boolean;onSettings:()=>void;tray:boolean;setTray:(v:boolean)=>void}){
 const [tab,setTab]=useState<typeof tabs[number]>('rooms')
 const [rooms,setRooms]=useState<Room[]>([])
 const [revision,setRevision]=useState(0)
 const [settings,setSettings]=useState<SettingsResult>()
 const [draft,setDraft]=useState<RecSettings>()
 const [files,setFiles]=useState<File[]>([])
 const [logs,setLogs]=useState<Log[]>([])
 const [input,setInput]=useState('')
 const [notice,setNotice]=useState('')
 const [template,setTemplate]=useState('')
 const [play,setPlay]=useState<File>()
 const [now,setNow]=useState(Date.now())
 const [sort,setSort]=useState(()=>stored('recorder-sort','none'))
 const [duration,setDuration]=useState(()=>stored('recorder-timers',true))
 const [showNotice,setDisplayNotice]=useState(false)
 const [jump,setJump]=useState('')
 const [busy,setBusy]=useState(false)
 const report=(e:unknown)=>setNotice(errorText(e,t))
 const load=async(signal?:AbortSignal)=>{
  const result=await api<{revision:number;rooms:Room[]}>('/recorder/rooms','GET',undefined,signal)
  if(signal?.aborted)return
  setRooms(result.rooms);setRevision(result.revision)
  if(tab==='recordedFiles')setFiles(await api<File[]>('/recorder/files','GET',undefined,signal))
  if(tab==='runtimeLogs')setLogs((await api<Log[]|null>('/recorder/logs','GET',undefined,signal))||[])
 }
 const readSettings=()=>api<SettingsResult>('/recorder/settings').then(v=>{setSettings(v);setDraft(v.settings)})
 useEffect(()=>{void readSettings().catch(report)},[])
 useEffect(()=>{
  const c=new AbortController()
  void load(c.signal).catch(e=>{if(!c.signal.aborted)report(e)})
  const timer=setInterval(()=>void load(c.signal).catch(()=>{}),5000)
  return()=>{clearInterval(timer);c.abort()}
 },[tab,changes])
 useEffect(()=>{const timer=setInterval(()=>setNow(Date.now()),1000);return()=>clearInterval(timer)},[])
 useEffect(()=>{
  if(!draft||!auth.owner||tab!=='settings')return
  const ctl=new AbortController()
  const timer=setTimeout(()=>{
   void api<{preview:string}>('/recorder/template','POST',{template:draft.template,custom_template:draft.custom_template,room_id:rooms[0]?.room_id||'',title:rooms[0]?.title||''},ctl.signal)
    .then(v=>setTemplate(v.preview)).catch(e=>{if(!ctl.signal.aborted)setTemplate(errorText(e,t))})
  },300)
  return()=>{ctl.abort();clearTimeout(timer)}
 },[draft?.template,draft?.custom_template,tab])
 const run=(action:()=>Promise<unknown>)=>{
  setNotice('');setBusy(true)
  void action().then(()=>load()).catch(report).finally(()=>setBusy(false))
 }
 const action=(id:string,action:string)=>run(async()=>{
  const values=await api<Record<string,string>>('/recorder/rooms/'+id+'/action','POST',{action})
  const failed=Object.values(values).filter(x=>x!=='accepted').length
  if(failed)setNotice(t('unavailable')+' · '+failed)
 })
 const active=rooms.filter(r=>r.state==='recording'||r.state==='finalizing').length
 const waiting=rooms.filter(r=>r.state==='waiting'||r.state==='starting').length
 const labels:Record<string,Key>={recording:'recording',starting:'check',waiting:'waiting',finalizing:'finalizing',idle:'paused'}
 const ready=cap?.ffmpeg&&auth.can_control
 const listed=[...rooms].sort((a,b)=>sort==='id'?a.room_id.localeCompare(b.room_id,undefined,{numeric:true}):sort==='state'?a.state.localeCompare(b.state):0)
 const updateDraft=(key:keyof RecSettings,v:string|number|boolean)=>setDraft(prev=>prev?{...prev,[key]:v}:prev)
 return <main className="workbench">
  <header className="workspace-head"><h1><HardDrive size={26}/>{t('recorder')}</h1><div className="button-row">
   <span className="status-pill"><i/>{active?t('recording')+' '+active:waiting?t('waiting')+' '+waiting:t('paused')}</span>
   <button aria-pressed={settings?.settings.auto_record} disabled={!auth.can_control||busy||!settings} onClick={()=>run(async()=>{
    const v=await api<SettingsResult>('/recorder/settings','PATCH',{expected_revision:revision,auto_record:!settings?.settings.auto_record})
    setSettings(v);setDraft(old=>old?{...old,auto_record:v.settings.auto_record}:old);onSettings()
   })}>{t('autoRecord')}</button>
   <button onClick={()=>run(load)}>{t('refreshData')}</button>
  </div></header>
  {!cap?.ffmpeg&&<p className="notice">{t('ffmpegMissing')}</p>}
  {notice&&<p role="alert" className="notice">{notice}<button onClick={()=>setNotice('')}>{t('close')}</button></p>}
  <div className="recorder-layout">
   <nav className="surface recorder-nav" aria-label={t('recorder')}>{tabs.map(v=><button key={v} className={tab===v?'selected':''} onClick={()=>setTab(v)}>{t(v)}</button>)}</nav>
   <section className="surface recorder-main">
    {tab==='rooms'&&<>
     <div className="button-row">
      <button disabled={!ready||busy||!rooms.length} onClick={()=>action('all','start')}>{t('startAll')}</button>
      <button disabled={!auth.can_control||busy||!rooms.length} onClick={()=>action('all','stop')}>{t('stopAll')}</button>
      {auth.owner&&<button disabled={!settings?.settings.root_id} onClick={()=>run(()=>api('/recorder/open-folder','POST',{}))}><FolderOpen size={17}/>{t('openFolder')}</button>}
      <button className="icon" aria-label={t('appearance')} onClick={()=>setDisplayNotice(v=>!v)}><Settings2 size={17}/></button>
      <select aria-label={t('rooms')} value={jump} onChange={e=>{setJump(e.target.value);document.getElementById('recorder-'+e.target.value)?.scrollIntoView({block:'nearest'})}}>
       <option value="">{t('rooms')}</option>{rooms.map(r=><option value={r.room_id} key={r.room_id}>{r.name}</option>)}</select>
     </div>
     {showNotice&&<div className="button-row"><label>{t('order')} <select value={sort} onChange={e=>{setSort(e.target.value);save('recorder-sort',e.target.value)}}><option value="none">—</option><option value="id">{t('room')}</option><option value="state">{t('recording')}</option></select></label>
      <label><input type="checkbox" checked={duration} onChange={e=>{setDuration(e.target.checked);save('recorder-timers',e.target.checked)}}/> {t('duration')}</label><small>{t('trayHint')}</small></div>}
     <form className="button-row" onSubmit={e=>{
      e.preventDefault()
      void run(async()=>{await api('/recorder/rooms','POST',{value:input,auto:false,expected_revision:revision});setInput('');onSettings()})
     }}><input aria-label={t('uid')} placeholder={t('uid')} value={input} onChange={e=>setInput(e.target.value)}/>
      <button className="primary" disabled={!auth.can_control||busy||!input.trim()}>{t('addRoom')}</button></form>
     {listed.map(room=>{
      const recording=room.state==='recording'
      return <article id={'recorder-'+room.room_id} className="record-room" key={room.room_id}>
       <div><h3><Radio size={15}/>{room.name}</h3><small>{room.room_id} · {room.title}</small></div>
       <span className="tag">{t(labels[room.state]||'paused')} {recording&&duration&&timestamp((now-Date.parse(room.started_at))/1000)}</span>
       <div className="button-row">
        <label title={t('autoRecord')}><input type="checkbox" checked={room.auto} disabled={!auth.can_control||busy} onChange={e=>run(()=>api('/recorder/rooms/'+room.room_id,'PATCH',{expected_revision:revision,auto:e.target.checked}))}/> {t('autoRecord')}</label>
        <select value={room.quality} aria-label={t('quality')} disabled={!auth.can_control||busy} onChange={e=>run(()=>api('/recorder/rooms/'+room.room_id,'PATCH',{expected_revision:revision,quality:+e.target.value}))}>
         {[0,150,250,400,10000].map(n=><option key={n} value={n}>{n||'—'}</option>)}</select>
        <button disabled={!ready||busy||recording} onClick={()=>action(room.room_id,'start')}>{t('start')}</button>
        <button disabled={!auth.can_control||busy||!recording} onClick={()=>action(room.room_id,'split')}>{t('split')}</button>
        <button disabled={!auth.can_control||busy||room.state==='idle'} onClick={()=>action(room.room_id,'stop')}>{t('stopRecording')}</button>
        <button disabled={!auth.can_control||busy} onClick={()=>{if(window.confirm(t('remove')+' '+room.name+'?'))run(()=>api('/recorder/rooms/'+room.room_id,'DELETE',{expected_revision:revision}))}}>{t('remove')}</button>
       </div>
       {room.reason&&<small>{room.reason}</small>}
      </article>
     })}
     {!rooms.length&&<p>{t('noData')}</p>}
    </>}
    {tab==='recordedFiles'&&<div className="table-scroll"><table><thead><tr><th>{t('title')}</th><th>{t('room')}</th><th>{t('duration')}</th><th>{t('chat')}</th><th>{t('play')}</th></tr></thead>
     <tbody>{files.map(f=><tr key={f.file_id}><td>{f.name}<small>　{(f.bytes/1048576).toFixed(1)} MiB</small></td><td>{f.room_id||'—'}</td><td>{timestamp(f.duration_ms/1000)}</td><td>{f.sidecar_status}</td><td><button onClick={()=>setPlay(f)}>{t('play')}</button></td></tr>)}</tbody></table>
     {!files.length&&<p>{t('noData')}</p>}</div>}
    {tab==='runtimeLogs'&&<div className="table-scroll"><table><thead><tr><th>{t('start')}</th><th>{t('room')}</th><th>{t('runtimeLogs')}</th></tr></thead>
     <tbody>{[...logs].reverse().map((item,i)=><tr key={item.at+i}><td>{new Date(item.at).toLocaleTimeString()}</td><td>{item.room_id||'—'}</td><td>{item.event}</td></tr>)}</tbody></table>
     {!logs.length&&<p>{t('noData')}</p>}</div>}
    {tab==='settings'&&(!auth.owner?<p>{t('denied')}</p>:!draft?<p>{t('check')}</p>:<form className="fields" onSubmit={e=>{
     e.preventDefault();run(async()=>{const v=await api<SettingsResult>('/recorder/settings','PATCH',{expected_revision:revision,settings:draft});setDraft(v.settings);setSettings(v);onSettings()})
    }}>
     <label>{t('tray')} {cap?.tray_available?'':t('unavailable')}<input type="checkbox" checked={tray} disabled={!cap?.tray_available} onChange={e=>setTray(e.target.checked)}/></label>
     <label>{t('chooseRoot')} <select value={draft.root_id} onChange={e=>updateDraft('root_id',e.target.value)}><option value="">—</option>
      {roots.filter(r=>r.permissions.includes('read-media')&&r.permissions.includes('create-output')).map(root=><option key={root.id} value={root.id}>{root.path}</option>)}</select></label>
     {([['keep_alive_for_auto_record','keepAlive'],['split_title','splitTitle'],['cover','cover'],['custom_template','recorderTemplate'],['allow_private_webhooks','privateWebhook']] as const).map(([key,label])=><label key={key}>{t(label)}<input type="checkbox" checked={draft[key]} onChange={e=>updateDraft(key,e.target.checked)}/></label>)}
     {draft.custom_template&&<label>{t('recorderTemplate')}<input value={draft.template} onChange={e=>updateDraft('template',e.target.value)}/></label>}
     {template&&<p className="time-code">{template}</p>}
     {([['max_concurrent','concurrency'],['reserve_mb','reserve'],['low_mb','lowSpace'],['split_mb','splitSize'],['split_sec','splitSec']] as const).map(([key,label])=><label key={key}>{t(label)}<input type="number" min={0} value={draft[key]} onChange={e=>updateDraft(key,+e.target.value)}/></label>)}
     <label>{t('skipPattern')}<input value={draft.skip_pattern} onChange={e=>updateDraft('skip_pattern',e.target.value)}/></label>
     <label>{t('webhook')}<input type="password" autoComplete="off" value={draft.webhook_url} onChange={e=>updateDraft('webhook_url',e.target.value)}/></label>
     <label>Webhook <select value={draft.webhook_version} onChange={e=>updateDraft('webhook_version',+e.target.value)}><option value={1}>v1</option><option value={2}>v2</option></select></label>
     <button className="primary" disabled={busy}>{t('save')}</button>
    </form>)}
   </section>
  </div>
  {play&&<Replay file={play} t={t} muted={muted} onClose={()=>setPlay(undefined)}/>}
 </main>
}
