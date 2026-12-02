import {useEffect,useRef,useState} from 'react'
import {Download} from 'lucide-react'
import {api,APIError} from './api'
import {errorText} from './ui'
import type {Key,T} from './i18n'
import type {Capabilities,DetectedTool} from './types'

type Mirror='npmmirror'|'npmjs'
type Stage='idle'|'resolving'|'downloading'|'verifying'|'extracting'|'testing'|'activating'|'canceling'|'done'|'canceled'|'error'
interface InstallStatus {
 id?:string
 stage:Stage
 mirror:Mirror
 downloaded_bytes:number
 total_bytes:number
 speed_bps:number
 error?:string
 ffmpeg:DetectedTool
 ffprobe:DetectedTool
}
const endpoint='/ffmpeg/install'
const stageLabel:Record<Stage,Key>={
 idle:'installIdle',resolving:'installResolving',downloading:'installDownloading',verifying:'installVerifying',
 extracting:'installExtracting',testing:'installTesting',activating:'installActivating',canceling:'installCanceling',
 done:'installDone',canceled:'installCanceled',error:'installFailed',
}
const sourceLabel:Record<DetectedTool['source'],Key>={custom:'toolSourceCustom',managed:'toolSourceManaged',path:'toolSourcePath',missing:'unavailable'}
const installErrors:Record<string,Key>={
 install_integrity:'installBadChecksum',install_source:'installUnsafeSource',install_archive:'installBadArchive',
 install_test:'installBadBinary',install_publish:'installPublishError',install_rollback:'installRollbackError',
 install_storage:'installStorageError',install_timeout:'installTimeout',install_network:'installNetworkError',
 install_unsupported:'installUnsupported',
}
const active=(status?:InstallStatus)=>status!==undefined&&!['idle','done','canceled','error'].includes(status.stage)
const mb=(n:number)=>(n/1_000_000).toFixed(1)+' MB'
const speed=(n:number)=>n<1_000_000?Math.round(n/1000)+' KB/s':mb(n)+'/s'

export function MediaTools({t,owner,capability,onInstalled,compact=false}:{
 t:T;owner:boolean;capability?:Capabilities;onInstalled?:()=>void;compact?:boolean
}){
 const [mirror,setMirror]=useState<Mirror>('npmmirror')
 const [status,setStatus]=useState<InstallStatus>()
 const [submitting,setSubmitting]=useState(false)
 const [requestError,setRequestError]=useState('')
 const [pollError,setPollError]=useState('')
 const completed=useRef<string|undefined>(undefined)
 const onComplete=useRef(onInstalled)
 onComplete.current=onInstalled

 useEffect(()=>{
  if(!owner||submitting)return
  const controller=new AbortController()
  let timer=0
  let next=750
  const poll=async()=>{
   try{
    const current=await api<InstallStatus>(endpoint+'/status','GET',undefined,controller.signal)
    if(controller.signal.aborted)return
    setStatus(current)
    setPollError('')
    if(active(current))setMirror(current.mirror)
    next=active(current)?750:4000
   }catch(e){
    if(!controller.signal.aborted){setPollError(errorText(e,t));next=4000}
   }finally{
    if(!controller.signal.aborted)timer=window.setTimeout(poll,next)
   }
  }
  void poll()
  return()=>{controller.abort();clearTimeout(timer)}
 },[owner,submitting,status?.id,active(status)])

 useEffect(()=>{
  if(status?.stage!=='done'||!status.id||completed.current===status.id)return
  completed.current=status.id
  const tools=capability?.media_tools
  if(!capability?.ffmpeg||!capability.ffprobe||tools?.ffmpeg.path!==status.ffmpeg.path||tools?.ffprobe.path!==status.ffprobe.path||
   tools?.ffmpeg.source!==status.ffmpeg.source||tools?.ffprobe.source!==status.ffprobe.source)onComplete.current?.()
 },[status?.id,status?.stage,capability?.ffmpeg,capability?.ffprobe])

 const command=async(cancel=false)=>{
  setSubmitting(true);setRequestError('')
  try{
   const current=await api<InstallStatus>(endpoint+(cancel?'/cancel':''),'POST',cancel?{}:{mirror})
   setStatus(current)
  }catch(e){
   if(e instanceof APIError&&e.status===409){
    try{setStatus(await api<InstallStatus>(endpoint+'/status'))}
    catch(fetchError){setRequestError(errorText(fetchError,t))}
   }else setRequestError(e instanceof APIError?t(installErrors[e.code]||'installFailed'):errorText(e,t))
  }finally{setSubmitting(false)}
 }

 const running=active(status)
 const detected=capability?.media_tools
 const tools=[['FFmpeg',capability?.ffmpeg,detected?.ffmpeg],['FFprobe',capability?.ffprobe,detected?.ffprobe]] as const
 return <div className={'media-tools'+(compact?' media-tools-inline':'')}>
  {!compact&&<ul className="media-tool-detection">
   {tools.map(([name,available,tool])=><li key={name}>
    <strong>{name}</strong><span className="tag">{t(available?'available':'unavailable')}</span>
    {tool?.path&&<><span className="subtle">{t(sourceLabel[tool.source])}</span><code>{tool.path}</code></>}
   </li>)}
  </ul>}
  {!owner?<p className="subtle">{t('installOwnerOnly')}</p>:<>
   <div className="button-row">
    <label className="media-tools-mirror">{t('installMirror')}
     <select value={mirror} onChange={e=>setMirror(e.target.value as Mirror)} disabled={running||submitting}>
      <option value="npmmirror">{t('mirrorDomestic')}</option>
      <option value="npmjs">{t('mirrorOfficial')}</option>
     </select>
    </label>
    {!running&&<button type="button" className="primary" disabled={submitting} onClick={()=>void command()}>
     <Download size={17}/>{t(status?.stage==='error'?'installRetry':capability?.ffmpeg&&capability.ffprobe?'installRepair':'installTools')}
    </button>}
    {running&&<button type="button" disabled={submitting||status?.stage==='activating'||status?.stage==='canceling'} onClick={()=>void command(true)}>{t('cancel')}</button>}
   </div>
   {status&&status.stage!=='idle'&&<div className="media-tools-progress">
    <span role="status">{t(stageLabel[status.stage])}</span>
    {running&&<progress aria-label={t('installProgress')} max={status.total_bytes||1} value={status.downloaded_bytes}/>}
    {running&&status.total_bytes>0&&<small>{mb(status.downloaded_bytes)} / {mb(status.total_bytes)}{status.speed_bps>0?' · '+speed(status.speed_bps):''}</small>}
    {status.error&&<p role="alert">{t(installErrors[status.error]||'installFailed')}</p>}
   </div>}
   {(requestError||pollError)&&<p role="alert">{requestError||pollError}</p>}
  </>}
 </div>
}
