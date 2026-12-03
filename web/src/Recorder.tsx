import {useEffect,useRef,useState} from 'react'
import {FolderOpen,HardDrive,LayoutGrid,MessageSquare,Radio,Settings2,Tv} from 'lucide-react'
import {api,APIError,query} from './api'
import {MediaTools} from './MediaTools'
import {Player,type Controls} from './Player'
import {OutputRootPicker,grantOutputRoot} from './OutputRootPicker'
import {Empty,Modal,errorText,save,stored} from './ui'
import {timestamp,type Capabilities,type Channel,type Plan,type Root,type Status} from './types'
import type {T,Key} from './i18n'

type Room={room_id:string;uid:string;name:string;title?:string;state:string;started_at:string;reason?:string;auto:boolean;quality:number}
type File={container?:string;file_id:string;name:string;room_id:string;duration_ms:number;state:string;sidecar_status:string;bytes:number;interruption_reason?:string;started_at:string}
type RecSettings={root_id:string;auto_record:boolean;keep_alive_for_auto_record:boolean;custom_template:boolean;template:string;
 max_concurrent:number;reserve_mb:number;low_mb:number;split_mb:number;split_sec:number;split_title:boolean;cover:boolean;webhook_url:string;webhook_version:number;allow_private_webhooks:boolean;skip_pattern:string}
type SettingsResult={revision:number;settings:RecSettings}
type Log={at:string;room_id:string;event:string}
type Bullet={time_ms:number;text:string}
const tabs=['rooms','recordedFiles','runtimeLogs','settings'] as const
const sidecarLabels:Record<string,Key>={
 available:'sidecarAvailable',complete:'sidecarAvailable',bounded:'sidecarAvailable',
 unavailable:'sidecarMissing',opening:'sidecarOpening',
 incomplete:'sidecarIncomplete',partial:'sidecarIncomplete',disconnected:'sidecarIncomplete',
 recovered:'sidecarRecovered',
}
const logEventLabels:Record<string,Key>={
 fragment_started:'recEvtStarted',fragment_finalized:'recEvtFinalized',capture_retry:'recEvtRetry',
 publish_failed:'recEvtPublishFailed',webhook_failed:'recEvtWebhookFailed',webhook_queue_full:'recEvtWebhookFull',
}
const reasonLabels:Record<string,Key>={
 stopped:'recReasonStopped',manual_split:'recReasonManualSplit',stream_ended:'recReasonStreamEnded',
 offline:'recReasonOffline',disk_pressure:'recReasonDiskPressure',title_skipped:'recReasonTitleSkipped',
 retry_exhausted:'recReasonRetryExhausted',duration_split:'recReasonDurationSplit',size_split:'recReasonSizeSplit',
 title_split:'recReasonTitleSplit',
}
const templateTokens=['name','title','roomid','uid','date','time','seq'] as const

function Replay({file,t,onClose,muted}:{file:File;t:T;onClose:()=>void;muted:boolean}){
 const [offset,setOffset]=useState(0)
 const [scrub,setScrub]=useState(0)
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
 const hasChat=!local||file.sidecar_status==='available'
 const safari=/iPhone|iPad|iPod/.test(navigator.userAgent)||navigator.vendor==='Apple Computer, Inc.'
 const route='/api/v1/recorder/replay/'+file.file_id
 useEffect(()=>{setScrub(offset)},[offset])
 useEffect(()=>{
  if(!hasChat)return
  const ctl=new AbortController()
  void api<Bullet[]>('/recorder/danmaku/'+file.file_id,'GET',undefined,ctl.signal).then(setChat).catch(()=>{})
  return()=>ctl.abort()
 },[file.file_id,hasChat])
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
  <Player t={t} audioScope="recorder" heading={file.name} defaultMuted={muted} theater={false} video={video} controls={controls}
   source={{key:file.file_id+':'+offset,offset:local?offset:0,load:prepare}} onTime={seconds=>{
    if(local&&video.current&&Number.isFinite(video.current.duration))setDuration(video.current.duration)
    setNow(seconds+(local?0:origin))
   }}>
   {hasChat&&overlay&&<div className="floating-chat replay-chat" aria-hidden="true">{active.map((row,i)=><span key={row.time_ms+':'+row.text} style={{top:(i%5)*13+6+'%',animation:'none',transform:'translateX('+Math.max(-100,100-(now-row.time_ms/1000)*30)+'%)'}}>{row.text}</span>)}</div>}
  </Player>
  {failed&&<p role="alert">{failed}</p>}
  {preparing&&<p role="status">{t('preparingReplay')}</p>}
  {(!local||hasChat)&&<div className="button-row">
   {!local&&<><label>{t('start')} <input type="number" min={0} max={duration} step={.5} value={offset} onChange={e=>{const n=+e.target.value;if(n>=0&&n<=duration)setOffset(n)}}/></label>
   <input type="range" aria-label={t('seekForward')} min={0} max={duration||1} step={.1} value={scrub}
    onChange={e=>setScrub(+e.currentTarget.value)} onPointerUp={()=>setOffset(scrub)} onKeyUp={()=>setOffset(scrub)}/>
   <span className="time-code">{timestamp(now)} / {timestamp(duration)}</span></>}
   {hasChat&&<button aria-pressed={overlay} onClick={()=>setOverlay(v=>!v)}>{t('chat')}</button>}
  </div>}
 </Modal>
}
const qualityLabel=(qn:number,t:T)=>qn===0?t('qualityAuto'):qn===10000?t('qualitySource'):qn===400?t('qualityBluRay'):qn===250?t('qualityHigh'):t('qualityFluent')
export function Recorder({t,auth,roots,cap,changes,muted,onSettings,tray,setTray,channels=[],initialRoom,clearInitialRoom,onBrowseLocal,onOpenDashboard,onOpenLive,onOpenWall,onToolsInstalled}:{
 t:T;auth:Status;roots:Root[];cap?:Capabilities;changes:number;muted:boolean;onSettings:()=>void;tray:boolean;setTray:(v:boolean)=>void;channels?:Channel[];
 initialRoom?:string;clearInitialRoom?:()=>void;onBrowseLocal?:()=>void;onOpenDashboard?:(roomId:string)=>void;onOpenLive?:(uid:string)=>void;onOpenWall?:(roomId:string)=>void;onToolsInstalled?:()=>void
}){
 const [tab,setTab]=useState<typeof tabs[number]>('rooms')
 const [rooms,setRooms]=useState<Room[]>([])
 const [revision,setRevision]=useState(0)
 const [settings,setSettings]=useState<SettingsResult>()
 const [draft,setDraft]=useState<RecSettings>()
 const [files,setFiles]=useState<File[]>([])
 const [logs,setLogs]=useState<Log[]>([])
 const [input,setInput]=useState('')
 const [roomChoices,setRoomChoices]=useState<Channel[]>([])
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
  if(!initialRoom)return
  setTab('rooms')
  setInput(initialRoom)
  setRoomChoices([])
  clearInitialRoom?.()
 },[initialRoom,clearInitialRoom])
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
 const addRoom=(value:string)=>run(async()=>{
  try{
   await api('/recorder/rooms','POST',{value,auto:false,expected_revision:revision})
   setInput('');setRoomChoices([]);onSettings()
  }catch(e){
   if(e instanceof APIError&&e.code==='choose_room'&&e.options?.length){setRoomChoices(e.options);return}
   throw e
  }
 })
 const saveSettings=()=>run(async()=>{
  if(!settings||!draft)return
  const latest=await api<SettingsResult>('/recorder/settings')
  const changed=Object.entries(draft).filter(([key,value])=>value!==settings.settings[key as keyof RecSettings])
  for(const [key,value] of changed){
   const field=key as keyof RecSettings
   if(latest.settings[field]!==settings.settings[field]&&latest.settings[field]!==value)throw new APIError(409,'revision_conflict')
  }
  const saved=await api<SettingsResult>('/recorder/settings','PATCH',{
   expected_revision:latest.revision,settings:{...latest.settings,...Object.fromEntries(changed)}
  })
  setSettings(saved);setDraft(saved.settings);onSettings()
 })
 const pickSaveFolder=()=>run(async()=>{
  let picked=''
  try{
   const result=await api<{path:string}>('/desktop/action','POST',{action:'choose-folder'})
   picked=result.path||''
  }catch{
   setTab('settings')
   setNotice(t('folderPickerUnavailable'))
   return
  }
  if(!picked)return
  const {selected}=await grantOutputRoot(picked,true)
  const latest=await api<SettingsResult>('/recorder/settings')
  const saved=await api<SettingsResult>('/recorder/settings','PATCH',{
   expected_revision:latest.revision,settings:{...latest.settings,root_id:selected.id}
  })
  setSettings(saved);setDraft(saved.settings);setRevision(saved.revision);onSettings()
 })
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
 const currentRoot=roots.find(r=>r.id===settings?.settings.root_id)
 const quickChannels=channels.filter(c=>c.room_id&&c.room_id!=='0'&&!rooms.some(r=>r.room_id===c.room_id))
 const hasChannels=channels.some(c=>c.room_id&&c.room_id!=='0')
 return <main className="workbench">
  <header className="workspace-head"><h1><HardDrive size={26}/>{t('recorder')}</h1><div className="button-row">
   <span className="status-pill"><i/>{active?t('recording')+' '+active:waiting?t('waiting')+' '+waiting:t('paused')}</span>
   <button aria-pressed={settings?.settings.auto_record} disabled={!auth.can_control||busy||!settings} onClick={()=>run(async()=>{
    const latest=await api<SettingsResult>('/recorder/settings')
    const next=!latest.settings.auto_record
    const v=await api<SettingsResult>('/recorder/settings','PATCH',{expected_revision:latest.revision,auto_record:next})
    setSettings(old=>old?{revision:v.revision,settings:{...old.settings,auto_record:v.settings.auto_record}}:v)
    setDraft(old=>old?{...old,auto_record:v.settings.auto_record}:old);setRevision(v.revision);onSettings()
   })}>{t('autoRecord')}</button>
   <button disabled={busy} onClick={()=>run(async()=>{if(tab==='settings')await readSettings()})}>{t('refreshData')}</button>
  </div></header>
  {!cap?.ffmpeg&&<div className="notice stack">
   <p>{t('ffmpegMissing')}</p>
   <MediaTools compact t={t} owner={auth.owner} capability={cap} onInstalled={()=>{onToolsInstalled?.();onSettings()}}/>
  </div>}
  {notice&&<p role="alert" className="notice">{notice}<button onClick={()=>setNotice('')}>{t('close')}</button></p>}
  <div className="recorder-layout">
   <nav className="surface recorder-nav" aria-label={t('recorder')}>{tabs.map(v=><button key={v} className={tab===v?'selected':''} onClick={()=>setTab(v)}>{t(v)}</button>)}</nav>
   <section className="surface recorder-main">
    {tab==='rooms'&&<>
     {auth.owner&&(currentRoot?<div className="recorder-dir-banner">
      <span><FolderOpen size={15}/> {t('recSaveDir')}：<code>{currentRoot.path}</code></span>
      <div className="button-row">
       <button type="button" disabled={busy} onClick={pickSaveFolder}>{t('browseFolder')}</button>
       <button type="button" disabled={busy} onClick={()=>run(()=>api('/recorder/open-folder','POST',{}))}><FolderOpen size={16}/>{t('openFolder')}</button>
      </div>
     </div>:<div className="recorder-dir-banner warn">
      <span>{t('recPickDirNow')}</span>
      <button type="button" className="primary" disabled={busy} onClick={pickSaveFolder}><FolderOpen size={16}/>{t('browseFolder')}</button>
     </div>)}
     <div className="button-row">
      <button disabled={!ready||busy||!rooms.length} onClick={()=>action('all','start')}>{t('startAll')}</button>
      <button disabled={!auth.can_control||busy||!rooms.length} onClick={()=>action('all','stop')}>{t('stopAll')}</button>
      {auth.owner&&!currentRoot&&<button disabled={!settings?.settings.root_id} onClick={()=>run(()=>api('/recorder/open-folder','POST',{}))}><FolderOpen size={17}/>{t('openFolder')}</button>}
      <button type="button" aria-pressed={showNotice} onClick={()=>setDisplayNotice(v=>!v)}><Settings2 size={16}/>{t('sortAndDisplay')}</button>
      <select aria-label={t('rooms')} value={jump} onChange={e=>{setJump(e.target.value);document.getElementById('recorder-'+e.target.value)?.scrollIntoView({block:'nearest'})}}>
       <option value="">{t('rooms')}</option>{rooms.map(r=><option value={r.room_id} key={r.room_id}>{r.name}</option>)}</select>
     </div>
     {showNotice&&<div className="button-row"><label>{t('order')} <select value={sort} onChange={e=>{setSort(e.target.value);save('recorder-sort',e.target.value)}}><option value="none">—</option><option value="id">{t('room')}</option><option value="state">{t('recording')}</option></select></label>
      <label><input type="checkbox" checked={duration} onChange={e=>{setDuration(e.target.checked);save('recorder-timers',e.target.checked)}}/> {t('duration')}</label><small>{t('trayHint')}</small></div>}
     <form className="button-row" onSubmit={e=>{
      e.preventDefault()
      addRoom(input)
     }}><input aria-label={t('uid')} placeholder={t('uid')} value={input} disabled={busy} onChange={e=>{setInput(e.target.value);setRoomChoices([])}}/>
      <button className="primary" disabled={!auth.can_control||busy||!input.trim()}>{t('addRoom')}</button></form>
     {roomChoices.length>0&&<div className="button-row" role="group" aria-label={t('choose')}>
      <span>{t('choose')}</span>{roomChoices.map(room=><button key={room.room_id} disabled={busy}
       onClick={()=>addRoom('https://live.bilibili.com/'+room.room_id)}>{room.name} · {t('room')} {room.room_id}</button>)}
     </div>}
     {auth.can_control&&quickChannels.length>0&&<div className="quick-channel-row">
      <small className="subtle">{t('quickAddChannel')}</small>
      <div className="button-row">{quickChannels.map(c=>
       <button type="button" key={c.uid} disabled={busy} onClick={()=>addRoom('https://live.bilibili.com/'+c.room_id)}>+ {c.alias}</button>)}</div>
     </div>}
     {listed.map(room=>{
      const recording=room.state==='recording'
      const reasonKey=room.reason?reasonLabels[room.reason]:undefined
      return <article id={'recorder-'+room.room_id} className="record-room" key={room.room_id}>
       <div><h3><Radio size={15}/>{room.name}</h3><small>{room.room_id}{room.title?' · '+room.title:''}</small></div>
       <span className="tag">{t(labels[room.state]||'paused')} {recording&&duration&&timestamp((now-Date.parse(room.started_at))/1000)}</span>
       <div className="button-row">
        <label title={t('autoRecord')}><input type="checkbox" checked={room.auto} disabled={!auth.can_control||busy} onChange={e=>run(()=>api('/recorder/rooms/'+room.room_id,'PATCH',{expected_revision:revision,auto:e.target.checked}))}/> {t('autoRecord')}</label>
        <select value={room.quality} aria-label={t('quality')} title={t('quality')} disabled={!auth.can_control||busy} onChange={e=>run(()=>api('/recorder/rooms/'+room.room_id,'PATCH',{expected_revision:revision,quality:+e.target.value}))}>
         {[0,10000,400,250,150].map(n=><option key={n} value={n}>{qualityLabel(n,t)}</option>)}</select>
        <button className="primary" disabled={!ready||busy||recording} onClick={()=>action(room.room_id,'start')}>{t('start')}</button>
        <button disabled={!auth.can_control||busy||!recording} onClick={()=>action(room.room_id,'split')}>{t('split')}</button>
        <button disabled={!auth.can_control||busy||room.state==='idle'} onClick={()=>action(room.room_id,'stop')}>{t('stopRecording')}</button>
        {onOpenDashboard&&<button type="button" onClick={()=>onOpenDashboard(room.room_id)}><MessageSquare size={15}/>{t('openInDashboard')}</button>}
        {onOpenLive&&room.uid&&channels.some(c=>c.uid===room.uid)&&<button type="button" onClick={()=>onOpenLive(room.uid)}><Tv size={15}/>{t('openInLive')}</button>}
        {onOpenWall&&<button type="button" onClick={()=>onOpenWall(room.room_id)}><LayoutGrid size={15}/>{t('openInWall')}</button>}
        <button className="danger" disabled={!auth.can_control||busy} onClick={()=>{if(window.confirm(t('remove')+' '+room.name+'?'))run(()=>api('/recorder/rooms/'+room.room_id,'DELETE',{expected_revision:revision}))}}>{t('remove')}</button>
       </div>
       {room.reason&&<small className="subtle">{reasonKey?t(reasonKey):room.reason}</small>}
      </article>
     })}
     {!rooms.length&&<Empty icon={<Radio size={24}/>} title={t('rooms')} detail={t(hasChannels?'recorderEmptyHasChannel':'recorderEmptyNoChannel')}/>}
    </>}
    {tab==='recordedFiles'&&<>
     {files.length?<>
      {auth.owner&&onBrowseLocal&&<div className="button-row">
       <button type="button" onClick={onBrowseLocal}><FolderOpen size={16}/>{t('browseLocalMedia')}</button>
      </div>}
      <div className="table-scroll"><table><thead><tr><th>{t('title')}</th><th>{t('room')}</th><th>{t('duration')}</th><th>{t('chat')}</th><th>{t('play')}</th></tr></thead>
       <tbody>{files.map(f=>{
        const sidecarKey=sidecarLabels[f.sidecar_status]
        return <tr key={f.file_id}><td>{f.name}<small>　{(f.bytes/1048576).toFixed(1)} MiB</small></td><td>{f.room_id||'—'}</td><td>{timestamp(f.duration_ms/1000)}</td><td>{sidecarKey?t(sidecarKey):f.sidecar_status}</td><td><button className="primary" onClick={()=>setPlay(f)}>{t('play')}</button></td></tr>
       })}</tbody></table></div>
     </>
      :<Empty icon={<HardDrive size={24}/>} title={t('recordedFiles')} detail={t('recordedFilesEmptyHint')}>
       {auth.owner&&onBrowseLocal&&<button type="button" onClick={onBrowseLocal}><FolderOpen size={16}/>{t('browseLocalMedia')}</button>}
      </Empty>}
    </>}
    {tab==='runtimeLogs'&&(logs.length?<div className="table-scroll"><table><thead><tr><th>{t('timeCol')}</th><th>{t('room')}</th><th>{t('runtimeLogs')}</th></tr></thead>
     <tbody>{[...logs].reverse().map((item,i)=>{
      const evtKey=logEventLabels[item.event]
      return <tr key={item.at+i}><td>{new Date(item.at).toLocaleTimeString()}</td><td>{item.room_id||'—'}</td><td>{evtKey?t(evtKey):item.event}</td></tr>
     })}</tbody></table></div>:<Empty icon={<HardDrive size={24}/>} title={t('runtimeLogs')} detail={t('noData')}/>)}
    {tab==='settings'&&(!auth.owner?<p>{t('denied')}</p>:!draft?<p>{t('check')}</p>:<form className="fields" onSubmit={e=>{
     e.preventDefault();saveSettings()
    }}>
     <h3>{t('recBasic')}</h3>
     <label>{t('tray')} <span className="tag">{t(cap?.tray_available?'available':'unavailable')}</span><input type="checkbox" checked={tray} disabled={!cap?.tray_available} onChange={e=>setTray(e.target.checked)}/></label>
     <OutputRootPicker t={t} roots={roots} value={draft.root_id} recording onChange={id=>updateDraft('root_id',id)}
      onGranted={newRevision=>{setRevision(newRevision);onSettings()}}/>
     {([['keep_alive_for_auto_record','keepAlive'],['split_title','splitTitle'],['cover','cover']] as const).map(([key,label])=><label key={key}>{t(label)}<input type="checkbox" checked={draft[key]} onChange={e=>updateDraft(key,e.target.checked)}/></label>)}
     {([['max_concurrent','concurrency'],['reserve_mb','reserve'],['low_mb','lowSpace'],['split_mb','splitSize'],['split_sec','splitSec']] as const).map(([key,label])=><label key={key}>{t(label)}<input type="number" min={0} value={draft[key]} onChange={e=>updateDraft(key,+e.target.value)}/></label>)}
     <label>{t('skipPattern')}<input value={draft.skip_pattern} placeholder="重播|回放" onChange={e=>updateDraft('skip_pattern',e.target.value)}/></label>
     <details className="advanced-box">
      <summary>{t('recAdvanced')}</summary>
      <div className="fields">
       <label>{t('recorderTemplate')}<input type="checkbox" checked={draft.custom_template} onChange={e=>updateDraft('custom_template',e.target.checked)}/></label>
       {draft.custom_template&&<>
        <label>{t('recorderTemplate')}<input value={draft.template} onChange={e=>updateDraft('template',e.target.value)}/></label>
        <div className="button-row">{templateTokens.map(tok=><button key={tok} type="button" className="ghost" onClick={()=>updateDraft('template',(draft.template||'')+'{{ '+tok+' }}')}>{'{{ '+tok+' }}'}</button>)}</div>
       </>}
       {template&&<p className="time-code">{template}</p>}
       <label>{t('webhook')}<input type="url" autoComplete="off" placeholder="https://example.com/webhook" value={draft.webhook_url} onChange={e=>updateDraft('webhook_url',e.target.value)}/></label>
       <label>Webhook <select value={draft.webhook_version} onChange={e=>updateDraft('webhook_version',+e.target.value)}><option value={1}>v1</option><option value={2}>v2</option></select></label>
       <label>{t('privateWebhook')}<input type="checkbox" checked={draft.allow_private_webhooks} onChange={e=>updateDraft('allow_private_webhooks',e.target.checked)}/></label>
      </div>
     </details>
     <button className="primary" disabled={busy}>{t('save')}</button>
    </form>)}
   </section>
  </div>
  {play&&<Replay file={play} t={t} muted={muted} onClose={()=>setPlay(undefined)}/>}
 </main>
}
