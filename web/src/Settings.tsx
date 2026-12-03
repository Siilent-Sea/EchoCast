import {useEffect,useMemo,useRef,useState,type ReactNode} from 'react'
import {CircleHelp, FolderOpen, Keyboard, Settings as SettingsIcon, Shield, Upload} from 'lucide-react'
import {api,APIError,query} from './api'
import {Annotations} from './Annotations'
import {Player,type Controls} from './Player'
import {formatKeyCode} from './roomInput'
import {Avatar,Modal,errorText} from './ui'
import {timestamp,type Annotation,type Capabilities,type Channel,type DataProfile,type MediaRef,type Plan,type Profile,type Revision,type Root,type Settings as Config,type Status,type View} from './types'
import type {Key,Locale,T} from './i18n'

import {MediaTools} from './MediaTools'
import {AccountKeepalive} from './Onboarding'

export const views=['radio','live','epg','playlist','wall','dashboard','recorder','social','insights','settings','about'] as const
const startupViews=['radio','live','wall','playlist','dashboard','recorder','social'] as const
export const shortcutActions=['play','mute','volumeUp','volumeDown','seekBack','seekForward','theater','fullscreen','random','radio','live'] as const
const defaultShortcuts:Record<string,string>={
 play:'Space',mute:'KeyK',volumeUp:'ArrowUp',volumeDown:'ArrowDown',seekBack:'ArrowLeft',
 seekForward:'ArrowRight',theater:'KeyT',fullscreen:'KeyF',random:'KeyR',radio:'Digit1',live:'Digit2',
}
export const projectURL='https://github.com/Siilent-Sea/EchoCast'
export type Edit=(patch:Partial<Config>)=>Promise<void>
export function Settings({value,channels,auth,capability,t,locale,theme,setTheme,setLocale,edit,reload,onAdd,onAccount,onBrowse,onUpdate,onStop,stale,appearance,onToolsInstalled}:{
 value:Config;channels:Channel[];auth:Status;capability?:Capabilities;t:T;locale:Locale;theme?:'light'|'dark';setTheme?:(v:'light'|'dark')=>void;setLocale?:(v:Locale)=>void;
 edit:Edit;reload:()=>Promise<void>;onAdd:()=>void;onAccount:()=>void;
 onBrowse:()=>void;onUpdate:()=>void;onStop:()=>void;stale:boolean;appearance:ReactNode;onToolsInstalled:()=>void
}){
 const [message,setMessage]=useState('')
 const [ffmpeg,setFFmpeg]=useState(value.ffmpeg_path)
 const [ffprobe,setFFprobe]=useState(value.ffprobe_path)
 const [newRoot,setNewRoot]=useState('')
 const [outputGrant,setOutputGrant]=useState(false)
 const [listen,setListen]=useState<string>()
 const [draft,setDraft]=useState(value.shortcuts)
 const [channel,setChannel]=useState<Channel>()
 const [busy,setBusy]=useState(false)
 const [domTheme,setDomTheme]=useState<'light'|'dark'>(()=>document.documentElement.dataset.theme==='light'?'light':'dark')
 const report=(e:unknown)=>setMessage(errorText(e,t))
 const shortcutsKey=useMemo(()=>JSON.stringify(Object.entries(value.shortcuts||{}).sort(([a],[b])=>a.localeCompare(b))),[value.shortcuts])
 useEffect(()=>setDraft(value.shortcuts),[shortcutsKey])
 useEffect(()=>setFFmpeg(value.ffmpeg_path),[value.ffmpeg_path])
 useEffect(()=>setFFprobe(value.ffprobe_path),[value.ffprobe_path])
 useEffect(()=>{
  const sync=()=>setDomTheme(document.documentElement.dataset.theme==='light'?'light':'dark')
  sync()
  const observer=new MutationObserver(sync)
  observer.observe(document.documentElement,{attributes:true,attributeFilter:['data-theme']})
  return()=>observer.disconnect()
 },[])
 useEffect(()=>{
  if(!listen)return
  const capture=(e:KeyboardEvent)=>{
   if(e.isComposing)return
   e.preventDefault();e.stopImmediatePropagation()
   if(e.code==='Escape'){setListen(undefined);return}
   if(e.code==='Tab'||e.code==='Slash'||e.code==='KeyM'||Object.entries(draft).some(([key,code])=>key!==listen&&code===e.code)){setMessage(t('conflict'));return}
   setDraft({...draft,[listen]:e.code});setListen(undefined)
  }
  window.addEventListener('keydown',capture,true)
  return()=>window.removeEventListener('keydown',capture,true)
 },[listen,draft])
 const update=(patch:Partial<Config>)=>{
  setMessage('');setBusy(true)
  void edit(patch).catch(report).finally(()=>setBusy(false))
 }
 const browseNewRoot=async()=>{
  setMessage('');setBusy(true)
  try{
   const result=await api<{path:string}>('/desktop/action','POST',{action:'choose-folder'})
   if(result.path)setNewRoot(result.path)
  }catch{setMessage(t('folderPickerUnavailable'))}
  finally{setBusy(false)}
 }
 const activeTheme=theme||domTheme
 const switchTheme=(next:'light'|'dark')=>{
  if(next===activeTheme)return
  if(setTheme){setTheme(next);return}
  const btn=document.querySelector('.topbar button[aria-label="'+t('theme')+'"]') as HTMLButtonElement|null
  btn?.click()
 }
 const switchLocale=(next:Locale)=>{
  if(next===locale)return
  if(setLocale){setLocale(next);return}
  const btn=document.querySelector('.topbar button[aria-label="'+t('language')+'"]') as HTMLButtonElement|null
  btn?.click()
 }
 const roots=value.roots||[]
 const startupOptions=startupViews.includes(value.startup_view as typeof startupViews[number])?startupViews:[...startupViews,value.startup_view]
 const select=(label:Key,key:'switcher'|'startup_view'|'order',options:readonly string[],labels:readonly Key[]=options as Key[])=><label>{t(label)}
  <select value={value[key]} disabled={!auth.can_control||busy} onChange={e=>update({[key]:e.target.value})}>
   {options.map((k,i)=><option key={k} value={k}>{t(labels[i])}</option>)}
  </select>
 </label>
 return <main className="workbench configuration">
  <div className="workspace-head"><h1><SettingsIcon size={28}/>{t('settings')}</h1><button onClick={onUpdate}>{t('updates')}</button></div>
  {stale&&<p className="notice" role="alert">{t('mismatch')}</p>}
  {message&&<p className="notice" role="alert">{message}<button onClick={()=>void reload().then(()=>setMessage('')).catch(report)}>{t('retry')}</button></p>}
  <div className="settings-grid">
   <div className="settings-column">
   <section className="surface"><h2>{t('general')}</h2><div className="fields">
    {select('startup','startup_view',startupOptions)}
    {select('switcher','switcher',['dots','list','grid'])}
    {select('order','order',['chronological','reverse','shuffle'])}
    <label>{t('defaultChannel')}<select value={value.default_channel} disabled={!auth.can_control||busy||!channels.length} onChange={e=>update({default_channel:e.target.value})}>
     {!channels.length&&<option value="">—</option>}{channels.map(c=><option key={c.uid} value={c.uid}>{c.alias}</option>)}</select></label>
    {([['defaultMuted','default_muted'],['silence','skip_silence'],['autoUpdate','auto_update']] as const).map(([label,key])=><label key={key}>{t(label)}<input type="checkbox" checked={value[key]} disabled={!auth.can_control||busy} onChange={e=>update({[key]:e.target.checked})}/></label>)}
    {auth.owner&&<label><span>{t('tray')} <span className="tag">{t(capability?.tray_available?'available':'unavailable')}</span></span>
     <input type="checkbox" disabled={busy||!capability?.tray_available} checked={value.tray_enabled} onChange={e=>update({tray_enabled:e.target.checked})}/>
    </label>}
    <div className="path-row"><span>{t('appearance')}</span>
     <div className="button-row">
      <div className="segmented" role="group" aria-label={t('theme')}>
       <button type="button" className={activeTheme==='dark'?'selected':''} aria-pressed={activeTheme==='dark'} onClick={()=>switchTheme('dark')}>{t('dark')}</button>
       <button type="button" className={activeTheme==='light'?'selected':''} aria-pressed={activeTheme==='light'} onClick={()=>switchTheme('light')}>{t('light')}</button>
      </div>
      <div className="segmented" role="group" aria-label={t('language')}>
       <button type="button" className={locale==='zh-Hans'?'selected':''} aria-pressed={locale==='zh-Hans'} onClick={()=>switchLocale('zh-Hans')}>简体中文</button>
       <button type="button" className={locale==='zh-Hant'?'selected':''} aria-pressed={locale==='zh-Hant'} onClick={()=>switchLocale('zh-Hant')}>繁體中文</button>
      </div>
      {!appearance&&null}
     </div>
    </div>
   </div></section>
   {auth.owner&&<ProfileSettings profile={capability?.data_profile} mirror={value.update_mirror||''} edit={edit} t={t}/>}
   <section className="surface"><h2><Keyboard size={19}/>{t('shortcuts')}</h2><div className="shortcut-grid">
    {shortcutActions.map(action=><label key={action}>{t(action)}<button className={listen===action?'selected':''} disabled={!auth.can_control} onClick={()=>{setMessage('');setListen(action)}}>{listen===action?t('pressKey'):formatKeyCode(draft[action]||'',t)}</button></label>)}
   </div><div className="button-row">
    <button type="button" disabled={!auth.can_control||busy} onClick={()=>setDraft({...defaultShortcuts})}>{t('resetDefaults')}</button>
    <button type="button" className="danger" disabled={!auth.can_control||busy} onClick={()=>{if(window.confirm(t('clearAll')+'？'))setDraft({})}}>{t('clearAll')}</button>
    <button className="primary" disabled={!auth.can_control||busy} onClick={()=>update({shortcuts:draft})}>{t('save')}</button>
   </div></section>
   </div>
   <div className="settings-column">
   <section className="surface"><div className="section-title"><h2>{t('channels')}</h2><button className="primary" disabled={!auth.can_control} onClick={onAdd}>{t('add')}</button></div>
    {channels.map(c=><button className="channel-card" key={c.uid} onClick={()=>setChannel(c)}><Avatar name={c.alias} url={c.face}/><span><strong>{c.alias}</strong><small>UID {c.uid}</small></span><i className="channel-dot" style={{backgroundColor:c.accent}}/></button>)}
    {!channels.length&&<p className="subtle">{t('onboarding')}</p>}
   </section>
   {auth.owner&&<section className="surface">
    <div className="section-title"><h2>{t('biliAccount')}</h2><button onClick={onAccount}>{t('manageAccount')}</button></div>
    <AccountKeepalive status={auth} locale={locale} t={t}/>
   </section>}
   <section className="surface"><h2><Shield size={19}/>{t('tools')}</h2><MediaTools t={t} owner={auth.owner} capability={capability} onInstalled={onToolsInstalled}/>
    {auth.owner&&<>
     <details className="advanced-box" open={Boolean(value.ffmpeg_path||value.ffprobe_path)}>
      <summary>{t('advancedOptions')} · FFmpeg / FFprobe</summary>
      <form className="fields" onSubmit={e=>{e.preventDefault();update({ffmpeg_path:ffmpeg,ffprobe_path:ffprobe})}}>
       <label>{t('ffmpegPath')}<input value={ffmpeg} onChange={e=>setFFmpeg(e.target.value)}/></label>
       <label>{t('ffprobePath')}<input value={ffprobe} onChange={e=>setFFprobe(e.target.value)}/></label>
       <button className="primary" disabled={busy}>{t('save')}</button>
      </form>
     </details>
     <h3>{t('roots')}</h3>
     {roots.map(r=><div key={r.id} className="path-row"><span>{r.path}</span><label><input type="checkbox" disabled={busy} checked={r.permissions.includes('create-output')} onChange={e=>update({roots:roots.map(g=>g.id===r.id?{...g,permissions:e.target.checked?[...g.permissions,'create-output']:g.permissions.filter(p=>p!=='create-output')}:g)})}/> {t('outputGrant')}</label><button className="danger" disabled={busy} onClick={()=>update({roots:roots.filter(x=>x.id!==r.id)})}>{t('remove')}</button></div>)}
     <form className="button-row" onSubmit={e=>{
      e.preventDefault()
      setBusy(true);setMessage('')
      void edit({roots:[...roots,{id:'',path:newRoot,permissions:outputGrant?['list','read-media','create-output']:['list','read-media']}]}).then(()=>setNewRoot('')).catch(report).finally(()=>setBusy(false))
     }}>
      <input required aria-label={t('rootPath')} placeholder={t('rootPath')} value={newRoot} onChange={e=>setNewRoot(e.target.value)}/>
      <button type="button" disabled={busy} onClick={()=>void browseNewRoot()}><FolderOpen size={15}/>{t('browseFolder')}</button>
      <label><input type="checkbox" checked={outputGrant} onChange={e=>setOutputGrant(e.target.checked)}/> {t('outputGrant')}</label><button className="primary" disabled={busy}>{t('addRoot')}</button>
     </form>
     <button disabled={!roots.length} onClick={onBrowse}><FolderOpen size={17}/>{t('browse')}</button></>}
   </section>
   </div>
  </div>
  {auth.owner&&<details className="advanced-box">
   <summary>{t('advancedOptions')} · {t('desktopActions')}</summary>
   <div className="button-row">
    {([['launch','desktopLaunch'],['direct','desktopDirect'],['register','registerProtocol']] as const).map(([action,label])=>
     <button key={action} disabled={busy} onClick={()=>{setBusy(true);setMessage('');void api('/desktop/action','POST',{action}).then(()=>setMessage(t('saved'))).catch(report).finally(()=>setBusy(false))}}>{t(label)}</button>)}
   </div>
  </details>}
  {auth.owner&&<footer className="button-row"><button className="danger" onClick={onStop}>{t('stop')}</button></footer>}
  {channel&&<EditChannel channel={channel} t={t} value={value} canEdit={auth.can_control} onClose={()=>setChannel(undefined)} reload={reload}/>}
 </main>
}
const modeLabels={system:'profileSystem',local:'profileLocal',explicit:'profileExplicit',portable:'profilePortable'} as const
const profileReasons:Record<string,Key>={
 flag:'profileFlag',environment:'profileEnvironment',legacy_preserved:'profileLegacy',
 legacy_read_only:'profileLegacyReadOnly',executable_read_only:'profileReadOnly',
 portable_unusable:'profileUnusable',executable_unavailable:'profileExeUnavailable',
}

function ProfileSettings({profile,mirror,edit,t}:{profile?:DataProfile;mirror:string;edit:Edit;t:T}){
 const [prefix,setPrefix]=useState(mirror)
 const [busy,setBusy]=useState(false)
 const [message,setMessage]=useState('')
 const [saved,setSaved]=useState(false)
 useEffect(()=>setPrefix(mirror),[mirror])
 const reason=profile&&profileReasons[profile.reason]
 const migrate=async()=>{
  setBusy(true);setMessage('')
  try{
   const accepted=await api<{instance_id:string}>('/desktop/migrate-profile','POST')
   const deadline=Date.now()+120_000
   while(Date.now()<deadline){
    await new Promise(resolve=>setTimeout(resolve,600))
    try{
     const health=await api<{instance_id:string}>('/health','GET',undefined,AbortSignal.timeout(2500))
     if(health.instance_id&&health.instance_id!==accepted.instance_id){location.reload();return}
    }catch{}
   }
   setMessage(t('profileReconnect'))
  }catch(e){
   setMessage(e instanceof APIError&&e.code==='update_recording_active'?t('profileRecording'):t('profileMigrationFailed'))
  }finally{setBusy(false)}
 }
 const saveMirror=async()=>{
  setBusy(true);setSaved(false);setMessage('')
  try{await edit({update_mirror:prefix});setSaved(true)}
  catch(e){setMessage(e instanceof APIError&&e.code==='update_mirror_invalid'?t('updateMirrorInvalid'):errorText(e,t))}
  finally{setBusy(false)}
 }
 return <section className="surface">
  <h2>{t('profileDirectory')}</h2>
  {profile&&<>
   <p>{t(modeLabels[profile.mode])}</p>
   <p className="path-row"><span>{profile.path}</span></p>
   {reason&&<p className="subtle">{t(reason)}</p>}
   {profile.migration==='failed'&&<p role="alert">{t('profileMigrationFailed')}</p>}
   {profile.migration==='done'&&<p role="status">{t('profileMigrated')}</p>}
   {profile.can_migrate&&<><p>{t('profileMigrationHelp')}</p>
    <button className="primary" disabled={busy} onClick={()=>void migrate()}>{t('profileMigrate')}</button></>}
  </>}
  <details className="advanced-box" open>
   <summary>{t('advancedOptions')}</summary>
   <form className="fields" onSubmit={e=>{e.preventDefault();void saveMirror()}}>
    <label>{t('updateMirrorPrefix')}<input type="url" maxLength={512} value={prefix} onChange={e=>{setPrefix(e.target.value);setSaved(false)}}/></label>
    <p className="subtle">{t('updateMirrorHelp')}</p>
    <button className="primary" disabled={busy||prefix===mirror}>{t('save')}</button>
   </form>
  </details>
  {busy&&<p role="status">{t('profileWorking')}</p>}
  {saved&&<p role="status">{t('saved')}</p>}
  {message&&<p role="alert">{message}</p>}
 </section>
}
function EditChannel({channel,t,value,canEdit,onClose,reload}:{channel:Channel;t:T;value:Config;canEdit:boolean;onClose:()=>void;reload:()=>Promise<void>}){
 const [alias,setAlias]=useState(channel.alias)
 const [accent,setAccent]=useState(channel.accent||'#35c9ad')
 const [source,setSource]=useState(channel.source)
 const [profile,setProfile]=useState<Profile>()
 const [message,setMessage]=useState('')
 const [busy,setBusy]=useState(false)
 const edit=async(method:string)=>{
  setBusy(true)
  try{
   const body=method==='DELETE'?{expected_revision:value.revision}:{alias,accent,source,expected_revision:value.revision}
   await api('/channels/'+channel.uid,method,body);await reload();onClose()
  }catch(e){setMessage(errorText(e,t))}finally{setBusy(false)}
 }
 return <Modal title={channel.alias} onClose={onClose} t={t}>
  <div className="fields">
   <label>{t('alias')}<input value={alias} disabled={!canEdit} onChange={e=>setAlias(e.target.value)}/></label>
   <label>{t('source')}<select value={source} disabled={!canEdit} onChange={e=>setSource(e.target.value)}><option value="">{t('space')}</option>
    {(profile?.sources||channel.sources)?.map(s=><option key={s.kind+s.id} value={s.kind+':'+s.id}>{s.name}</option>)}
   </select></label>
   <label>{t('accent')}<input type="color" value={accent} disabled={!canEdit} onChange={e=>setAccent(e.target.value)}/></label>
  </div>
  {profile&&<div className="swatches">{profile.palette.map(s=><button key={s.hex} style={{backgroundColor:s.hex}} aria-label={s.hex} title={s.coverage.toFixed(1)+'%'} className={accent===s.hex?'selected':''} onClick={()=>setAccent(s.hex)}/>)}</div>}
  <div className="button-row">
   <button disabled={!canEdit||busy} onClick={()=>{
    setBusy(true);setMessage('')
    void api<{options:Profile[]}>('/channels/probe','POST',{value:'https://space.bilibili.com/'+channel.uid,reextract:true})
     .then(r=>setProfile(r.options[0])).catch(e=>setMessage(errorText(e,t))).finally(()=>setBusy(false))
   }}>{t('reextract')}</button>
   <button className="primary" disabled={!canEdit||busy} onClick={()=>void edit('PATCH')}>{t('save')}</button>
   <button className="danger" disabled={!canEdit||busy} onClick={()=>{if(window.confirm(t('confirmDelete')))void edit('DELETE')}}>{t('remove')}</button>
  </div>
  {message&&<p role="alert">{message}</p>}
 </Modal>
}
export function About({t,capability,revision,channels,onUpdate,onDiagnostics,stale}:{
 t:T;capability?:Capabilities;revision?:Revision;channels:Channel[];onUpdate:()=>void;onDiagnostics:()=>void;stale:boolean
}){
 return <main className="workbench about">
  <div className="workspace-head"><h1><CircleHelp size={29}/>{t('about')} EchoCast</h1><button onClick={onUpdate}>{t('updates')}</button></div>
  {stale&&<p role="alert" className="notice">{t('mismatch')}</p>}
  <section className="surface prose"><h2>EchoCast · {t('brand')}</h2>
   <p>{t('aboutText')}</p><a href={projectURL} target="_blank" rel="noreferrer">{t('project')}</a>
   {channels.map(c=><div className="profile-row" key={c.uid}><Avatar name={c.alias} url={c.face}/><a href={'https://space.bilibili.com/'+encodeURIComponent(c.uid)} target="_blank" rel="noreferrer">{c.alias}</a></div>)}
  </section>
  <section className="surface prose"><h2>{t('cycle')}</h2><p>{t('clockExplainer')}</p>
   <div className="stats-row"><div><small>{t('cycle')}</small><strong>{timestamp(revision?.total_cycle_sec||0)}</strong></div><div><small>{t('programs')}</small><strong>{revision?.parts.length||0}</strong></div></div>
   <p>{t('proxyExplainer')}</p>
  </section>
  <section className="surface prose"><h2>{t('tools')}</h2><p>FFmpeg · {t(capability?.ffmpeg?'available':'unavailable')} / FFprobe · {t(capability?.ffprobe?'available':'unavailable')}</p>
   <p>{t('version')} {capability?.version||'—'}</p><p>{t('build')} {capability?.build_time||'—'}</p>
   <button onClick={onDiagnostics}>{t('diagnostics')}</button>
  </section>
 </main>
}
type FileEntry={name:string;directory:boolean;playable:boolean}
type Local={name:string;media_ref:MediaRef;annotation_key:string;playback_plan:Plan}
export function LocalBrowser({roots,t,onClose,capability,onToolsInstalled,defaultMuted}:{roots:Root[];t:T;onClose:()=>void;capability?:Capabilities;onToolsInstalled:()=>void;defaultMuted:boolean}){
 const [root,setRoot]=useState(roots[0]?.id||'')
 const [rel,setRel]=useState('.')
 const [files,setFiles]=useState<FileEntry[]>([])
 const [info,setInfo]=useState<Local>()
 const [annotation,setAnnotation]=useState<Annotation>()
 const [err,setErr]=useState('')
 const video=useRef<HTMLVideoElement>(null)
 const controls=useRef<Controls|null>(null)
 const mark=useRef<(()=>void)|null>(null)
 const prefix=info?'/annotations/'+info.annotation_key+query({media_ref:JSON.stringify(info.media_ref)}):''
 useEffect(()=>{
  if(!root)return
  const ctl=new AbortController()
  void api<{entries:FileEntry[]}>('/fs/list'+query({root_id:root,rel}),'GET',undefined,ctl.signal)
   .then(v=>{if(!ctl.signal.aborted)setFiles(v.entries)}).catch(e=>{if(!ctl.signal.aborted)setErr(errorText(e,t))})
  return()=>ctl.abort()
 },[root,rel])
 useEffect(()=>{
  setAnnotation(undefined)
  if(!prefix)return
  const ctl=new AbortController()
  void api<Annotation>(prefix,'GET',undefined,ctl.signal)
   .then(v=>{if(!ctl.signal.aborted)setAnnotation(v)}).catch(e=>{if(!ctl.signal.aborted)setErr(errorText(e,t))})
  return()=>ctl.abort()
 },[prefix])
 useEffect(()=>{
  if(!info)return
  const capture=(e:KeyboardEvent)=>{
   if(e.code!=='KeyM'||e.isComposing||e.altKey||e.ctrlKey||e.metaKey)return
   if(e.target instanceof HTMLElement&&e.target.closest('input,textarea,select,[role="slider"],[contenteditable]'))return
   e.preventDefault();mark.current?.()
  }
  window.addEventListener('keydown',capture)
  return()=>window.removeEventListener('keydown',capture)
 },[info?.annotation_key])
 const visibleFiles=files.filter(f=>f.directory||f.playable)
 const activeRootPath=roots.find(r=>r.id===root)?.path||'.'
 return <Modal title={info?.name||t('browse')} onClose={onClose} t={t}>
  {info?<><Player t={t} heading={info.name} subtitle={t('local')} defaultMuted={defaultMuted} theater={false} video={video} controls={controls}
   source={{key:info.playback_plan.plan_id,offset:0,load:()=>Promise.resolve(info.playback_plan)}}/>
   <button onClick={()=>setInfo(undefined)}>{t('browse')}</button>
   {annotation&&<Annotations path={prefix} media={info.media_ref} set={annotation} setValue={setAnnotation} video={video} markRef={mark} t={t} canEdit capability={capability} onToolsInstalled={onToolsInstalled} owner/>}
  </>:<>
   <label>{t('chooseRoot')}<select value={root} onChange={e=>{setRoot(e.target.value);setRel('.');setErr('')}}>{roots.map(r=><option key={r.id} value={r.id}>{r.path}</option>)}</select></label>
   <div className="path-row"><code>{rel==='.'?activeRootPath:rel}</code><button disabled={rel==='.'} onClick={()=>setRel(rel.split('/').slice(0,-1).join('/')||'.')}>{t('parent')}</button></div>
   <div className="file-list">{visibleFiles.map(f=><button key={f.name} onClick={()=>{
    const next=(rel==='.'?'':rel+'/')+f.name
    if(f.directory){setRel(next);return}
    void api<Local>('/fs/open','POST',{root_id:root,rel:next}).then(setInfo).catch(e=>setErr(errorText(e,t)))
   }}>{f.directory&&<FolderOpen size={16}/>} {f.name}</button>)}
   {!visibleFiles.length&&<p className="subtle">{t('noData')}</p>}</div>
  </>}
  {err&&<p role="alert">{err}</p>}
 </Modal>
}
async function compress(file:File):Promise<string>{
 const bitmap=await createImageBitmap(file)
 try{
  const ratio=Math.min(1,1400/Math.max(bitmap.width,bitmap.height))
  const canvas=document.createElement('canvas')
  canvas.width=Math.max(1,Math.round(bitmap.width*ratio));canvas.height=Math.max(1,Math.round(bitmap.height*ratio))
  const ctx=canvas.getContext('2d')
  if(!ctx)throw new Error('canvas')
  ctx.fillStyle='#fff';ctx.fillRect(0,0,canvas.width,canvas.height)
  ctx.drawImage(bitmap,0,0,canvas.width,canvas.height)
  return canvas.toDataURL('image/jpeg',.76)
 }finally{bitmap.close()}
}
export function Diagnostics({t,onClose,owner,view,theme,locale}:{t:T;onClose:()=>void;owner:boolean;view:View|'onboarding';theme:string;locale:Locale}){
 const [text,setText]=useState('')
 const [images,setImages]=useState<string[]>([])
 const [payload,setPayload]=useState<{preview_id:string;payload:unknown}>()
 const [saved,setSaved]=useState('')
 const [err,setErr]=useState('')
 const request=(save:boolean)=>{
  setErr('')
  if(save){
   if(!payload?.preview_id)return
   void api<{file:string}>('/diagnostics/report','POST',{save:true,preview_id:payload.preview_id})
    .then(v=>{setSaved(v.file);setPayload(undefined)}).catch(e=>setErr(errorText(e,t)))
   return
  }
  void api<{preview_id:string;payload:unknown}>('/diagnostics/report','POST',{
   view,theme,locale,width:window.innerWidth,height:window.innerHeight,feedback:text,screenshots:images
  }).then(setPayload).catch(e=>setErr(errorText(e,t)))
 }

 return <Modal title={t('diagnostics')} onClose={onClose} t={t}>
  <label>{t('feedback')}<textarea value={text} maxLength={2000} onChange={e=>{setText(e.target.value);setPayload(undefined)}}/></label>
  <p>{t('screenshotWarning')}</p>
  <label className="button"><Upload size={16}/>{t('screenshot')}<input type="file" accept="image/*" multiple onChange={e=>{
   const files=Array.from(e.target.files||[]).slice(0,3)
   void Promise.all(files.map(compress)).then(v=>{setImages(v);setPayload(undefined)}).catch(e=>setErr(errorText(e,t)))
  }}/></label>
  <div className="screenshots">{images.map((data,i)=><img key={i} src={data} alt={t('screenshot')+' '+(i+1)}/>)}</div>
  <div className="button-row"><button onClick={()=>request(false)}>{t('preview')}</button><button className="primary" disabled={!owner||!payload} onClick={()=>request(true)}>{t('save')}</button>
   <a className="button" href={projectURL+'/issues/new?title=EchoCast%20feedback'} target="_blank" rel="noreferrer">{t('issue')}</a></div>
  {!!payload&&<details><summary>{t('preview')}</summary><pre>{JSON.stringify(payload.payload,null,2)}</pre></details>}
  {saved&&<p role="status">{t('saved')} · {saved}</p>}{err&&<p role="alert">{err}</p>}
 </Modal>
}
