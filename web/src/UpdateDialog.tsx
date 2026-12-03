import {useEffect,useState} from 'react'
import {api,APIError} from './api'
import {errorText,Modal} from './ui'
import type {Key,T} from './i18n'
import type {Update} from './types'

type UpdateProgress={
 phase:''|'checking'|'downloading'|'verifying_signature'|'verifying_binary'|'restarting'|'failed'|'cancelled'
 source?:string; bytes:number; total:number; version?:string; instance_id?:string; error?:string
}
const labels:Partial<Record<UpdateProgress['phase'],Key>>={
 checking:'updateChecking',downloading:'updateDownloading',verifying_signature:'updateSignature',
 verifying_binary:'updateDigest',restarting:'restartUpdate',cancelled:'updateCancelled',
}
const running=(status?:UpdateProgress)=>Boolean(status?.phase&&status.phase!=='failed'&&status.phase!=='cancelled')
const versionNumber=(value?:string)=>value?.replace(/^v/,'')
const fallbackReleaseURL='https://github.com/Siilent-Sea/EchoCast/releases/latest'
function formatTransfer(bytes:number,total:number){
 if(total>=1_048_576)return (bytes/1_048_576).toFixed(1)+' / '+(total/1_048_576).toFixed(1)+' MB'
 if(total>=10_240)return (bytes/1024).toFixed(1)+' / '+(total/1024).toFixed(1)+' KB'
 return bytes.toLocaleString()+' / '+total.toLocaleString()+' B'
}

function installError(code:string,t:T){
 switch(code){
  case 'update_recording_active':return t('updateRecording')
  case 'update_install_unavailable':return t('updateInstallUnavailable')
  case 'update_verification_failed':return t('updateFailed')
  default:return t('error')
 }
}

export function UpdateDialog({update,checkError,owner,currentVersion,t,check,close,snooze,mute}:{
 update?:Update;checkError:string;owner:boolean;currentVersion?:string;t:T;check:()=>void;close:()=>void;snooze:()=>void;mute:()=>void
}){
 const [progress,setProgress]=useState<UpdateProgress>()
 const [job,setJob]=useState<UpdateProgress>()
 const [pending,setPending]=useState(false)
 const [cancelling,setCancelling]=useState(false)
 const [failure,setFailure]=useState('')
 const [lastVersion,setLastVersion]=useState<string>()
 const [detectedVersion,setDetectedVersion]=useState(currentVersion||'')
 const active=pending||running(progress)
 const version=update?.verified_install?update.releases[0]?.version:undefined
 const retry=progress?.phase==='cancelled'||Boolean(failure)
 const phase=progress&&labels[progress.phase]

 useEffect(()=>{
  if(currentVersion){setDetectedVersion(currentVersion);return}
  const ctl=new AbortController()
  void api<{version?:string}>('/health','GET',undefined,ctl.signal).then(h=>{
   if(!ctl.signal.aborted&&h.version)setDetectedVersion(h.version)
  }).catch(()=>{})
  return()=>ctl.abort()
 },[currentVersion])

 useEffect(()=>{
  if(!owner)return
  const controller=new AbortController()
  void api<UpdateProgress>('/updates/status','GET',undefined,controller.signal).then(status=>{
   if(!controller.signal.aborted&&running(status)){setProgress(status);setJob(status)}
  }).catch(()=>{})
  return ()=>controller.abort()
 },[owner])

 useEffect(()=>{
  if(!job)return
  let stopped=false
  let disconnected=0
  let restarting=job.phase==='restarting'
  const controller=new AbortController()
  const signal=()=>AbortSignal.any([controller.signal,AbortSignal.timeout(3000)])
  const poll=async()=>{
   try{
    const current=await api<UpdateProgress>('/updates/status','GET',undefined,signal())
    if(stopped)return
    if(current.instance_id===job.instance_id&&current.version===job.version){
     setProgress(current)
     if(current.phase==='failed')setFailure(installError(current.error||'',t))
     if(!running(current)){setJob(undefined);return}
     restarting=current.phase==='restarting'
     if(!restarting)disconnected=0
    }else restarting=true
   }catch{restarting=true}
   if(restarting&&!stopped){
    if(!disconnected)disconnected=Date.now()
    // A failed probe may just be a brief drop while a download is active.
    setProgress(previous=>previous&&{...previous,phase:'restarting'})
    try{
     const health=await api<{version:string;instance_id:string}>('/health','GET',undefined,signal())
     if(stopped)return
     if(health.instance_id&&health.instance_id!==job.instance_id){
      if(versionNumber(health.version)===versionNumber(job.version)){location.reload();return}
      setProgress(undefined);setJob(undefined);setFailure(t('updateRollback'));return
     }
    }catch{}
    if(Date.now()-disconnected>=60_000&&!stopped){
     setProgress(undefined);setJob(undefined);setFailure(t('updateReconnectFailed'));return
    }
   }
   if(!stopped)timer=window.setTimeout(()=>void poll(),400)
  }
  let timer=window.setTimeout(()=>void poll(),250)
  return ()=>{stopped=true;clearTimeout(timer);controller.abort()}
 },[job,t])

 const install=async()=>{
  const wanted=version||progress?.version||lastVersion
  if(!wanted||active)return
  setFailure('');setProgress(undefined);setPending(true);setLastVersion(wanted)
  try{
   const status=await api<UpdateProgress>('/updates/install','POST',{version:wanted})
   setProgress(status);setJob(status)
  }catch(e){
   if(e instanceof APIError&&e.code==='update_in_progress'){
    const status=await api<UpdateProgress>('/updates/status').catch(()=>undefined)
    if(status&&running(status)){setProgress(status);setJob(status);return}
   }
   setFailure(e instanceof APIError?installError(e.code,t):errorText(e,t))
  }finally{setPending(false)}
 }
 const cancel=async()=>{
  setCancelling(true)
  try{await api('/updates/cancel','POST')}
  catch(e){if(!(e instanceof APIError&&e.code==='update_not_cancellable'))setFailure(errorText(e,t))}
  finally{setCancelling(false)}
 }
 const currentNum=versionNumber(detectedVersion)
 const nextNum=versionNumber(update?.releases[0]?.version)
 const upToDate=Boolean(update&&!update.available&&!checkError&&!active)
 return <Modal title={t('updates')} onClose={close} t={t} dismissible={!active}>
  {checkError&&!active?<p role="alert">{checkError}</p>:!update&&!active?<p role="status">{t('updateChecking')}</p>:update?.available?
   <div className="release-list">
    <div className="section-title"><h3>{t('releases')}</h3>{currentNum&&nextNum&&<span className="tag">v{currentNum} → v{nextNum}</span>}</div>
    {update.releases.map(r=><article key={r.version}><strong>{r.version}</strong><p style={{whiteSpace:'pre-wrap'}}>{r.body}</p></article>)}
   </div>:
   upToDate?<p>{t('noUpdate')}{currentNum&&<span className="subtle"> · v{currentNum}</span>}</p>:null}
  {failure&&<p role="alert">{failure}</p>}
  {phase&&<p role="status">{t(phase)}{progress?.source&&' · '+progress.source}</p>}
  {pending&&!phase&&<p role="status">{t('updateChecking')}</p>}
  {progress?.phase==='downloading'&&progress.total>0&&<div className="stack">
   <progress aria-label={t('updateDownloading')} value={progress.bytes} max={progress.total}/>
   <small>{Math.floor(progress.bytes/progress.total*100)}% · {formatTransfer(progress.bytes,progress.total)}</small>
  </div>}
  {!progress&&update?.source&&<p className="subtle">{t('installMirror')} · {update.source}</p>}
  <div className="button-row">
   {checkError&&!active&&!lastVersion&&<button onClick={check}>{t('retry')}</button>}
   {checkError&&!active&&!update&&<a className="button" href={fallbackReleaseURL} target="_blank" rel="noreferrer">{t('download')}</a>}
   {upToDate&&<><button onClick={check}>{t('recheckUpdate')}</button><button className="primary" onClick={close}>{t('close')}</button></>}
   {active&&progress?.phase!=='restarting'&&<button disabled={pending||cancelling} onClick={()=>void cancel()}>{t('cancel')}</button>}
   {!active&&(version||progress?.version||lastVersion)&&<button className="primary" onClick={()=>void install()}>{t(retry?'retry':'installUpdate')}</button>}
   {!active&&update?.available&&<a className="button" href={update.download_url} target="_blank" rel="noreferrer">{t('download')}</a>}
   {!active&&update?.available&&<><button onClick={close}>{t('later')}</button><button onClick={snooze}>{t('snooze')}</button><button onClick={mute}>{t('muteUpdates')}</button></>}
   {!active&&!upToDate&&!update?.available&&<button onClick={close}>{t('close')}</button>}
  </div>
 </Modal>
}
