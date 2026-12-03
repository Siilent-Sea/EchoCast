import {useEffect,useState} from 'react'
import {FolderOpen} from 'lucide-react'
import {api,query} from './api'
import {Modal,errorText} from './ui'
import {MediaTools} from './MediaTools'
import {OutputRootPicker} from './OutputRootPicker'
import {timestamp,type Candidate,type Capabilities,type MediaRef,type Root} from './types'
import type {T} from './i18n'

type Dir={rel:string;entries:{name:string;directory:boolean}[]}
type Outcome={id:string;name?:string;error?:string;actual_start_ms?:number;actual_end_ms?:number;width?:number;height?:number;elapsed_ms:number}
export function OutputPicker({t,roots,root,setRoot,rel,setRel,onRootsChanged}:{t:T;roots:Root[];root:string;setRoot:(v:string)=>void;rel:string;setRel:(v:string)=>void;onRootsChanged:()=>void}){
 const [files,setFiles]=useState<Dir>()
 const [error,setError]=useState('')
 const canList=roots.some(r=>r.id===root&&r.permissions.includes('list'))
 useEffect(()=>{
  setError('');setFiles(undefined)
  if(!root)return
  if(!canList)return
  const ctl=new AbortController()
  void api<Dir>('/fs/list'+query({root_id:root,rel}),'GET',undefined,ctl.signal).then(result=>{if(!ctl.signal.aborted)setFiles(result)}).catch(e=>{if(!ctl.signal.aborted)setError(errorText(e,t))})
  return()=>ctl.abort()
 },[root,rel,canList])
 return <div className="stack">
  <OutputRootPicker t={t} roots={roots} value={root} onChange={id=>{setRoot(id);setRel('.')}} onGranted={onRootsChanged}/>
  {root&&<><div className="path-row"><code>{rel}</code><button disabled={rel==='.'} onClick={()=>setRel(rel.split('/').slice(0,-1).join('/')||'.')}>{t('parent')}</button></div>
   <div className="file-list output-dirs">{files?.entries.filter(e=>e.directory).map(f=><button key={f.name} onClick={()=>setRel((rel==='.'?'':rel+'/')+f.name)}><FolderOpen size={16}/>{f.name}</button>)}</div></>}
  {error&&<p role="alert">{error}</p>}
 </div>
}
export function Exports({t,roots,refMedia,chapters,time,onClose,initial,capability,onToolsInstalled,onRootsChanged}:{onRootsChanged:()=>void;t:T;roots:Root[];refMedia:MediaRef;chapters:Candidate[];time:number;onClose:()=>void;initial:'clips'|'cover';capability?:Capabilities;onToolsInstalled:()=>void}){
 const [tab,setTab]=useState(initial)
 const [root,setRoot]=useState('')
 const [rel,setRel]=useState('.')
 const [mode,setMode]=useState<'fast'|'accurate'>('fast')
 const [aspect,setAspect]=useState('16:9')
 const [ms,setMS]=useState(time)
 const [names,setNames]=useState<Record<string,string>>({})
 const [name,setName]=useState('EchoCast')
 const [preview,setPreview]=useState<{preview_id:string;src:string;width:number;height:number}>()
 const [outcomes,setOutcomes]=useState<Outcome[]>([])
 const [notice,setNotice]=useState('')
 const [busy,setBusy]=useState(false)
 const needsTools=!capability?.ffmpeg||tab==='clips'&&!capability.ffprobe
 const run=(work:()=>Promise<void>)=>{
  setNotice('');setBusy(true)
  void work().catch(e=>setNotice(errorText(e,t))).finally(()=>setBusy(false))
 }
 return <Modal title={t(tab==='clips'?'clipExport':'coverExport')} onClose={onClose} t={t}>
  <div className="segmented"><button onClick={()=>setTab('clips')} className={tab==='clips'?'selected':''}>{t('clipExport')}</button><button onClick={()=>setTab('cover')} className={tab==='cover'?'selected':''}>{t('coverExport')}</button></div>
  {needsTools&&<MediaTools t={t} owner capability={capability} onInstalled={onToolsInstalled} compact/>}
  {tab==='clips'?<>
   <label>{t('cutMode')} <select value={mode} onChange={e=>setMode(e.target.value as typeof mode)}><option value="fast">{t('keyframes')}</option><option value="accurate">{t('accurate')}</option></select></label>
   <div className="stack export-choices">{chapters.map(c=><div className="button-row" key={c.candidate_id}>
    <label><input type="checkbox" checked={Object.hasOwn(names,c.candidate_id)} onChange={e=>{
     const next={...names};if(e.target.checked)next[c.candidate_id]=c.title||timestamp(c.start_ms/1000);else delete next[c.candidate_id];setNames(next)
    }}/> {timestamp(c.start_ms/1000)}–{timestamp(c.end_ms/1000)} {c.title}</label>
    {Object.hasOwn(names,c.candidate_id)&&<input aria-label={t('title')} value={names[c.candidate_id]} onChange={e=>setNames({...names,[c.candidate_id]:e.target.value})}/>}
   </div>)}</div>
   {Object.keys(names).length>12&&<p role="status" className="subtle">{t('clipLimitHint')}</p>}
   {chapters.length===0&&<p>{t('noChapters')}</p>}
  </>:<>
   <div className="button-row">
    <label>{t('start')}（秒） <input type="number" min={0} step={.1} value={ms/1000} onChange={e=>{setMS(Math.round(+e.target.value*1000));setPreview(undefined)}}/></label>
    <select value={aspect} aria-label={t('fit')} onChange={e=>{setAspect(e.target.value);setPreview(undefined)}}><option>16:9</option><option>3:4</option></select>
    <button disabled={needsTools||busy||ms<0} onClick={()=>run(async()=>setPreview(await api('/export/cover-preview','POST',{media_ref:refMedia,time_ms:ms,aspect})))}>{t('previewCover')}</button>
   </div>
   {preview&&<><img className="cover-preview" src={preview.src} alt={t('cover')}/><small>{preview.width} × {preview.height}</small><input value={name} aria-label={t('title')} onChange={e=>setName(e.target.value)}/></>}
  </>}
  <OutputPicker t={t} onRootsChanged={onRootsChanged} roots={roots} root={root} setRoot={setRoot} rel={rel} setRel={setRel}/>
  {tab==='clips'?<button className="primary" title={Object.keys(names).length>12?t('clipLimitHint'):undefined} disabled={needsTools||busy||!root||!Object.keys(names).length||Object.keys(names).length>12} onClick={()=>run(async()=>{
   const result=await api<{outcomes:Outcome[]}>('/export/clips','POST',{media_ref:refMedia,root_id:root,dir_rel:rel,mode,clips:Object.entries(names).map(([candidate_id,name])=>({candidate_id,name}))})
   setOutcomes(result.outcomes)
  })}>{t('clipExport')}</button>:<button className="primary" disabled={busy||!root||!preview} onClick={()=>run(async()=>{
   const result=await api<{name:string}>('/export/cover-commit','POST',{preview_id:preview!.preview_id,root_id:root,dir_rel:rel,name})
   setNotice(t('saved')+' · '+result.name);setPreview(undefined)
  })}>{t('save')}</button>}
  {busy&&<p role="status">{t('exportWait')}</p>}{notice&&<p role="status">{notice}</p>}
  {outcomes.map(v=><div key={v.id} className="event-row"><strong>{v.name||names[v.id]}</strong><span>{v.error?t('error'):v.width+' × '+v.height}</span>
   <p>{v.error?'':t('actualCut')+' '+timestamp((v.actual_start_ms||0)/1000)+'–'+timestamp((v.actual_end_ms||0)/1000)+' · '+(v.elapsed_ms/1000).toFixed(1)+' s'}</p></div>)}
 </Modal>
}
