import {useEffect,useState,type RefObject} from 'react'
import {BookmarkPlus, ScanLine} from 'lucide-react'
import {api,APIError} from './api'
import {errorText} from './ui'
import {timestamp,type Annotation,type Candidate,type Job,type MediaRef} from './types'
import type{Key,T} from './i18n'

export function Annotations({path,media,set,setValue,video,markRef,t,canEdit,ffmpeg}:{
 path:string;media:MediaRef;set:Annotation;setValue:(v:Annotation)=>void;
 video:RefObject<HTMLVideoElement|null>;markRef:RefObject<(()=>void)|null>;t:T;canEdit:boolean;ffmpeg:boolean
}){
 const jobStorage="echo-analysis:"+path
 const [draft,setDraft]=useState(set)
 const [job,setJob]=useState<Job>()
 const [preset,setPreset]=useState('standard')
 const [noise,setNoise]=useState(-38)
 const [silence,setSilence]=useState(4)
 const [decisions,decide]=useState<Record<string,string>>({})
 const [notice,setNotice]=useState('')
 const [busy,setBusy]=useState(false)
 const [dirty,setDirty]=useState(false)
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
  if(!id)return
  const controller=new AbortController()
  void api<Job>('/segments/jobs/'+id,'GET',undefined,controller.signal).then(result=>{
   if(!controller.signal.aborted)setJob(result)
  }).catch(e=>{
   if(controller.signal.aborted)return
   if(e instanceof APIError&&e.status===404)sessionStorage.removeItem(jobStorage)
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
  if(!job?.run)return
  setBusy(true)
  try{
   const [route,query]=path.split('?')
   const result=await api<Annotation>(route+'/apply?'+query,'POST',{run_id:job.run.run_id,base_revision:draft.revision,decisions:Object.entries(decisions).map(([candidate_id,action])=>({candidate_id,action}))})
   setValue(result);decide({})
  }catch(e){report(e)}finally{setBusy(false)}
 }
 const start=async()=>{
  setNotice('');decide({});setBusy(true)
  try{
   const result=await api<Job>('/segments/jobs','POST',{media_ref:media,preset_name:preset,params:{noise_db:noise,min_silence_sec:silence}})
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
    if(draft.chapters.some(c=>c.start_ms<b&&a<c.end_ms)){setNotice(t('stale'));return}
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
   <select aria-label={t('analysis')} value={preset} onChange={e=>setPreset(e.target.value)}>{(['standard','loose','strict','custom'] as Key[]).map(p=><option key={p} value={p}>{t(p)}</option>)}</select>
   {preset==='custom'&&<><label>dB <input type="number" min={-100} max={-5} value={noise} onChange={e=>setNoise(+e.target.value)}/></label><label>{t('interval')} <input type="number" min={0.25} max={120} step={.25} value={silence} onChange={e=>setSilence(+e.target.value)}/></label></>}
   <button onClick={()=>void start()} disabled={!canEdit||busy||!ffmpeg||!!active}>{t('analyze')}</button>
   {active&&<button onClick={()=>void api('/segments/jobs/'+job.id,'DELETE').catch(report)}>{t('cancel')}</button>}
  </div>
  {!ffmpeg&&<p className="subtle">{t('ffmpegMissing')}</p>}
  {active&&<progress value={job.progress} max={100}/>}
  {job?.phase==='failed'&&<p role="alert">{t('error')}</p>}
  {job?.run?.candidates.length===0&&<p>{t('noCandidates')}</p>}
  {job?.run?.candidates.map(c=><div className="candidate" key={c.candidate_id}>
   <button className="time-code" onClick={()=>seek(c.start_ms)}>{timestamp(c.start_ms/1000)}–{timestamp(c.end_ms/1000)}</button>
   <span>{t('autoSource')}</span>
   {(['accept','reject'] as const).map(action=><button className={decisions[c.candidate_id]===action?'selected':''} key={action} onClick={()=>decide({...decisions,[c.candidate_id]:action})}>{t(action)}</button>)}
  </div>)}
  {!!job?.run?.candidates.length&&<button className="primary" disabled={!canEdit||busy||dirty||!Object.keys(decisions).length} onClick={()=>void apply()}>{t('apply')}</button>}
  {notice&&<p role="alert">{notice}</p>}
 </section>
}
