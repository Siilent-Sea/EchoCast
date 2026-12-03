import {useEffect,useRef,useState,type RefObject} from 'react'
import {BookmarkPlus, ScanLine} from 'lucide-react'
import {api,APIError,query} from './api'
import {errorText} from './ui'
import {MediaTools} from './MediaTools'
import {timestamp,type AnalysisRun,type Annotation,type Capabilities,type Candidate,type Job,type LatestAnalysis,type MediaRef} from './types'
import type{Key,T} from './i18n'

export function Annotations({path,media,set,setValue,video,markRef,t,canEdit,capability,owner,onToolsInstalled,onRun}:{
 path:string;media:MediaRef;set:Annotation;setValue:(v:Annotation)=>void;
 video:RefObject<HTMLVideoElement|null>;markRef:RefObject<(()=>void)|null>;t:T;canEdit:boolean;capability?:Capabilities;owner:boolean;onToolsInstalled:()=>void;onRun?:(run:AnalysisRun)=>void
}){
 const ffmpeg=Boolean(capability?.ffmpeg)
 const needsTools=!ffmpeg||media.kind==='local_recording'&&!capability?.ffprobe
 const jobStorage="echo-analysis:"+path
 const [draft,setDraft]=useState(set)
 const [job,setJob]=useState<Job>()
 const [fusion,setFusion]=useState<AnalysisRun>()
 const [freeze,setFreeze]=useState(8)
 const [freezeNoise,setFreezeNoise]=useState(.005)
 const [edits,setEdits]=useState<{candidate_id:string;with_candidate_id?:string;cut_ms?:number}[]>([])
 const run=fusion||job?.run
 const [preset,setPreset]=useState('standard')
 const [noise,setNoise]=useState(-38)
 const [silence,setSilence]=useState(4)
 const [decisions,decide]=useState<Record<string,string>>({})
 const [notice,setNotice]=useState('')
 const [busy,setBusy]=useState(false)
 const [dirty,setDirty]=useState(false)
 const refusionReq=useRef(0)
 const refusionCtl=useRef<AbortController|null>(null)
 useEffect(()=>()=>{refusionCtl.current?.abort()},[])
 useEffect(()=>{if(run)onRun?.(run)},[run])
 useEffect(()=>{setDraft(set);setDirty(false)},[set])
 const report=(e:unknown)=>setNotice(errorText(e,t))
 const change=(chapters:Candidate[],marks=draft.marks_ms)=>{setDraft({...draft,chapters,marks_ms:marks});setDirty(true)}
 const now=()=>Math.round((video.current?.currentTime||0)*1000)
 const candidate=(start_ms:number,end_ms:number):Candidate=>({
  candidate_id:crypto.randomUUID?.()??'m-'+Date.now()+'-'+Math.random().toString(36).slice(2),start_ms,end_ms,track:'chapter',kind:'talk',title:'',source:'manual',confidence:1,evidence:[]
 })
 const mark=()=>{
  if(!canEdit)return
  const ms=now()
  change(draft.chapters,Array.from(new Set([...draft.marks_ms,ms])).sort((a,b)=>a-b))
 }
 useEffect(()=>{markRef.current=mark;return()=>{markRef.current=null}})
 useEffect(()=>{
  const id=sessionStorage.getItem(jobStorage)
  const controller=new AbortController()
  const latest=()=>void api<LatestAnalysis>('/segments/latest'+query({media_ref:JSON.stringify(media)}),'GET',undefined,controller.signal)
   .then(v=>{if(!controller.signal.aborted&&v.found)setFusion(v.run)}).catch(()=>{})
  if(!id){latest();return()=>controller.abort()}
  void api<Job>('/segments/jobs/'+id,'GET',undefined,controller.signal).then(result=>{
   if(!controller.signal.aborted)setJob(result)
  }).catch(e=>{
   if(controller.signal.aborted)return
   if(e instanceof APIError&&e.status===404){sessionStorage.removeItem(jobStorage);latest()}
   else report(e)
  })
  return()=>controller.abort()
 },[jobStorage])
 useEffect(()=>{
  if(!job||!['queued','running'].includes(job.phase))return
  const controller=new AbortController()
  const timer=setInterval(()=>{
   void api<Job>('/segments/jobs/'+job.id,'GET',undefined,controller.signal).then(setJob).catch(e=>{if(!controller.signal.aborted)report(e)})
  },650)
  return()=>{clearInterval(timer);controller.abort()}
 },[job?.id,job?.phase])
 const submit=async(undo=false)=>{
  setBusy(true);setNotice('')
  try{
   const result=await api<Annotation>(path,'PUT',{expected_revision:draft.revision,chapters:draft.chapters,overlays:draft.overlays,marks_ms:draft.marks_ms,undo})
   setValue(result)
  }catch(e){report(e)}finally{setBusy(false)}
 }
 const apply=async()=>{
  if(!run)return
  setBusy(true)
  try{
   const [route,query]=path.split('?')
   const result=await api<Annotation>(route+'/apply?'+query,'POST',{run_id:run.run_id,base_revision:draft.revision,decisions:Object.entries(decisions).map(([candidate_id,action])=>({candidate_id,action})),edits})
   setValue(result);decide({});setEdits([])
  }catch(e){report(e)}finally{setBusy(false)}
 }
 const request=(presetName:string)=>({media_ref:media,smart:true,preset_name:presetName,
  params:{noise_db:noise,min_silence_sec:silence,freeze_noise:freezeNoise,min_freeze_sec:freeze}})
 const refuse=async(presetName:string)=>{
  setPreset(presetName)
  if(!run)return
  refusionCtl.current?.abort()
  const ctl=new AbortController()
  refusionCtl.current=ctl
  const reqId=++refusionReq.current
  setBusy(true);setNotice('')
  try{
   const next=await api<AnalysisRun>('/segments/refusion','POST',request(presetName),ctl.signal)
   if(ctl.signal.aborted||reqId!==refusionReq.current)return
   setFusion(next)
   decide({});setEdits([])
  }catch(e){if(!ctl.signal.aborted&&reqId===refusionReq.current)report(e)}
  finally{if(reqId===refusionReq.current){refusionCtl.current=null;setBusy(false)}}
 }
 const start=async()=>{
  refusionCtl.current?.abort();refusionCtl.current=null;refusionReq.current++
  setNotice('');decide({});setEdits([]);setFusion(undefined);setBusy(true)
  try{
   const result=await api<Job>('/segments/jobs','POST',request(preset))
   sessionStorage.setItem(jobStorage,result.id)
   setJob(result)
  }
  catch(e){report(e)}finally{setBusy(false)}
 }
 const split=()=>{
  const ms=now()
  const i=draft.chapters.findIndex(c=>c.start_ms<ms&&c.end_ms>ms)
  if(i<0){mark();return}
  const c=draft.chapters[i]
  change([...draft.chapters.slice(0,i),{...c,end_ms:ms},{...c,candidate_id:candidate(ms,c.end_ms).candidate_id,start_ms:ms},...draft.chapters.slice(i+1)])
 }
 const seek=(ms:number)=>{if(video.current)video.current.currentTime=ms/1000}
 const active=job&&['queued','running'].includes(job.phase)
 return <section className="annotation-content">
  <p className="subtle">{t('markMode')}</p>
  <div className="button-row">
   <button onClick={mark} disabled={!canEdit}><BookmarkPlus size={16}/>{t('mark')}</button>
   <button onClick={split} disabled={!canEdit}>{t('split')}</button>
   <button onClick={()=>void submit()} disabled={!canEdit||busy||!dirty}>{t('save')}</button>
   <button onClick={()=>void submit(true)} disabled={!canEdit||busy||!set.undo_stack.length}>{t('undo')}</button>
   <button onClick={()=>void api<Annotation>(path).then(setValue).catch(report)}>{t('reload')}</button>
  </div>
  {!!draft.marks_ms.length&&<div className="button-row">
   {draft.marks_ms.map(ms=><span className="tag" key={ms}><button onClick={()=>seek(ms)}>{timestamp(ms/1000)}</button>
    {canEdit&&<button aria-label={t('remove')} onClick={()=>change(draft.chapters,draft.marks_ms.filter(v=>v!==ms))}>×</button>}</span>)}
   {draft.marks_ms.length>=2&&<button disabled={!canEdit} onClick={()=>{
    const a=draft.marks_ms.at(-2)!,b=draft.marks_ms.at(-1)!
    if(draft.chapters.some(c=>c.start_ms<b&&a<c.end_ms)){setNotice(t('chapterOverlap'));return}
    change([...draft.chapters,candidate(a,b)].sort((x,y)=>x.start_ms-y.start_ms))
   }}>{t('chapters')} +</button>}
  </div>}
  {draft.chapters.map((c,i)=><article className="edit-chapter" key={c.candidate_id}>
   <button className="time-code" onClick={()=>seek(c.start_ms)}>{timestamp(c.start_ms/1000)}–{timestamp(c.end_ms/1000)}</button>
   <input aria-label={t('title')} value={c.title} disabled={!canEdit} onChange={e=>change(draft.chapters.map((v,j)=>j===i?{...v,title:e.target.value}:v))}/>
   <select aria-label={t('chapterKind')} value={c.kind} disabled={!canEdit} onChange={e=>change(draft.chapters.map((v,j)=>j===i?{...v,kind:e.target.value}:v))}>
    {(['song','talk','idle','highlight'] as Key[]).map(kind=><option key={kind} value={kind}>{t(kind)}</option>)}
   </select>
   <button disabled={!canEdit||i===draft.chapters.length-1} onClick={()=>change([...draft.chapters.slice(0,i),{...c,end_ms:draft.chapters[i+1].end_ms},...draft.chapters.slice(i+2)])}>{t('merge')}</button>
   <button disabled={!canEdit} onClick={()=>change(draft.chapters.filter((_,j)=>i!==j))}>{t('remove')}</button>
  </article>)}
  <h3><ScanLine size={18}/>{t('analysis')}</h3>
  <div className="button-row">
   <select aria-label={t('analysis')} value={preset} onChange={e=>void refuse(e.target.value)}>{(['standard','loose','strict','custom'] as Key[]).map(p=><option key={p} value={p}>{t(p)}</option>)}</select>
   {preset==='custom'&&<><label>dB <input type="number" min={-100} max={-5} value={noise} onChange={e=>setNoise(+e.target.value)}/></label><label>{t('interval')} <input type="number" min={0.25} max={120} step={.25} value={silence} onChange={e=>setSilence(+e.target.value)}/></label></>}
   <button onClick={()=>void start()} disabled={!canEdit||busy||needsTools||!!active}>{t('analyze')}</button>
   {active&&<button onClick={()=>void api('/segments/jobs/'+job.id,'DELETE').catch(report)}>{t('cancel')}</button>}
  </div>
  {preset==='custom'&&<div className="button-row">
   <label>{t('freezeNoise')} <input type="number" min={.001} max={.05} step={.001} value={freezeNoise} onChange={e=>setFreezeNoise(+e.target.value)}/></label>
   <label>{t('freezeWindow')} <input type="number" min={1} max={120} step={1} value={freeze} onChange={e=>setFreeze(+e.target.value)}/></label>
   {run&&<button disabled={busy||!canEdit} onClick={()=>void refuse('custom')}>{t('recomputeSignals')}</button>}
  </div>}
  {run?.missing_inputs.length? <p role="status" className="notice">{t('insufficient')} · {run.missing_inputs.join(' / ')}</p>:null}
  {needsTools&&<MediaTools t={t} owner={owner} capability={capability} onInstalled={onToolsInstalled} compact/>}
  {active&&<progress value={job.progress} max={100}/>}
  {job?.phase==='failed'&&<p role="alert">{t('error')}</p>}
  {run?.candidates.length===0&&<p>{t('noCandidates')}</p>}
  {run?.candidates.map((c,i)=>{
   const edited=edits.some(e=>e.candidate_id===c.candidate_id||e.with_candidate_id===c.candidate_id)
   const next=run.candidates.slice(i+1).find(v=>v.track===c.track&&v.kind===c.kind)
   const merge=next&&next.start_ms-c.end_ms<=1000
   const change=(edit:typeof edits[number])=>{
    setEdits(v=>[...v,edit])
    const copy={...decisions}
    delete copy[c.candidate_id]
    if(edit.with_candidate_id)delete copy[edit.with_candidate_id]
    decide(copy)
   }
   return <div className="candidate" key={c.candidate_id}>
    <button className="time-code" onClick={()=>seek(c.start_ms)}>{timestamp(c.start_ms/1000)}–{timestamp(c.end_ms/1000)}</button>
    <span>{t(c.source==='comment_timestamp'?'commentSource':c.source==='manual'?'manualSource':'autoSource')}</span>
    <span className="tag">{t(c.kind as Key)} · {Math.round(c.confidence*100)}%</span>
    {(['accept','reject'] as const).map(action=><button disabled={edited||!canEdit} className={decisions[c.candidate_id]===action?'selected':''} key={action} onClick={()=>decide({...decisions,[c.candidate_id]:action})}>{t(action)}</button>)}
    <button disabled={edited||!canEdit||c.end_ms-c.start_ms<2000} onClick={()=>{
     const clock=now()
     change({candidate_id:c.candidate_id,cut_ms:clock>c.start_ms&&clock<c.end_ms?clock:Math.round((c.start_ms+c.end_ms)/2)})
    }}>{t('split')}</button>
    <button disabled={!merge||edited||!canEdit||edits.some(e=>e.candidate_id===next?.candidate_id||e.with_candidate_id===next?.candidate_id)}
     onClick={()=>{if(next)change({candidate_id:c.candidate_id,with_candidate_id:next.candidate_id})}}>{t('merge')}</button>
    {edited&&<button onClick={()=>setEdits(v=>v.filter(e=>e.candidate_id!==c.candidate_id&&e.with_candidate_id!==c.candidate_id))}>{t('cancel')}</button>}
   </div>
  })}
  {!!run?.candidates.length&&<div className="button-row">
   <button className="primary" title={dirty?t('saveBeforeApply'):undefined} disabled={!canEdit||busy||dirty||!Object.keys(decisions).length&&!edits.length} onClick={()=>void apply()}>{t('apply')}</button>
   {dirty&&<small className="subtle">{t('saveBeforeApply')}</small>}
  </div>}
  {notice&&<p role="alert">{notice}</p>}
 </section>
}
