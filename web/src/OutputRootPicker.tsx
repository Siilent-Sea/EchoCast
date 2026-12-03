import {useEffect,useRef,useState} from 'react'
import {api,APIError} from './api'
import {errorText} from './ui'
import type {Root,Settings} from './types'
import type {T} from './i18n'

type Props={
 t:T; roots:Root[]; value:string; recording?:boolean; autoGrant?:boolean
 onChange:(id:string)=>void; onGranted:(revision:number)=>void
}

function normalizeRootPath(raw:string){
 const trimmed=raw.trim()
 if(!trimmed)return ''
 if(/^[a-zA-Z]:[\\/]+$/.test(trimmed))return trimmed.slice(0,2)+trimmed[2]
 const stripped=trimmed.replace(/[\\/]+$/,'')
 return stripped||(trimmed.startsWith('\\')?'\\':'/')
}

export async function grantOutputRoot(path:string,recording:boolean){
 const normalized=normalizeRootPath(path)
 const current=await api<Settings>('/settings')
 const all=current.roots||[]
 const existing=all.find(r=>normalizeRootPath(r.path)===normalized)
 const required=recording?['list','read-media','create-output']:['list','create-output']
 let selected=existing
 let revision=current.revision
 if(!existing||!required.every(p=>existing.permissions.includes(p))){
  const id=existing?.id||crypto.randomUUID().replaceAll('-','')
  const targetPath=existing?existing.path:normalized
  const updated:Root={id,path:targetPath,permissions:[...new Set([...(existing?.permissions||[]),...required])]}
  const next=await api<Settings>('/settings','PATCH',{
   expected_revision:current.revision,roots:existing?all.map(r=>r.id===id?updated:r):[...all,updated]
  })
  selected=next.roots?.find(r=>r.id===id)||next.roots?.find(r=>normalizeRootPath(r.path)===normalized)
  revision=next.revision
 }
 if(!selected)throw new Error('Missing folder grant')
 return {selected,revision}
}

export function OutputRootPicker({t,roots,value,recording=false,autoGrant=false,onChange,onGranted}:Props){
 const eligible=(r:Root)=>r.permissions.includes('create-output')&&(!recording||r.permissions.includes('read-media'))
 const options=roots.filter(eligible)
 const [opened,setOpened]=useState(()=>!options.length)
 const [path,setPath]=useState('')
 const [busy,setBusy]=useState(false)
 const [error,setError]=useState('')
 const [recent,setRecent]=useState<Root>()
 const chooser=useRef<AbortController|null>(null)
 useEffect(()=>()=>chooser.current?.abort(),[])
 const grantPath=async(target:string)=>{
  const trimmed=target.trim()
  if(!trimmed)return
  setBusy(true);setError('')
  try{
   const {selected,revision}=await grantOutputRoot(trimmed,recording)
   setRecent(selected);onChange(selected.id);onGranted(revision);setPath('');setOpened(false)
  }catch(e){setError(e instanceof APIError&&e.code==='invalid_root'?t('invalidOutputFolder'):errorText(e,t))}
  finally{setBusy(false)}
 }
 const choose=async()=>{
  const ctl=new AbortController()
  chooser.current=ctl;setBusy(true);setError('')
  try{
   const result=await api<{path:string}>('/desktop/action','POST',{action:'choose-folder'},ctl.signal)
   if(result.path){
    if(autoGrant){await grantPath(result.path);return}
    setPath(result.path)
   }
  }catch(e){if(!ctl.signal.aborted)setError(t('folderPickerUnavailable'))}
  finally{if(!ctl.signal.aborted)setBusy(false)}
 }
 const grant=async()=>{
  if(!path.trim()||busy)return
  await grantPath(path)
 }
 const showRecent=recent?.id===value&&!roots.some(r=>r.id===recent.id)
 return <div className="stack">
  <label>{t('chooseRoot')} <select value={value} disabled={busy} onChange={e=>onChange(e.target.value)}><option value="">—</option>
   {options.map(r=><option key={r.id} value={r.id}>{r.path}</option>)}
   {showRecent&&<option value={recent.id}>{recent.path}</option>}
  </select></label>
  {opened?<div className="button-row">
   <input aria-label={t('rootPath')} placeholder={t('rootPath')} value={path} disabled={busy}
    onChange={e=>setPath(e.target.value)} onKeyDown={e=>{if(e.key==='Enter'&&!e.nativeEvent.isComposing){e.preventDefault();void grant()}}}/>
   <button type="button" disabled={busy} onClick={()=>void choose()}>{t('browseFolder')}</button>
   <button type="button" disabled={busy||!path.trim()} onClick={()=>void grant()}>{t('outputGrant')}</button>
  </div>:<div><button type="button" onClick={()=>{setOpened(true);setError('')}}>{t('addRoot')}</button></div>}
  {error&&<p role="alert">{error}</p>}
 </div>
}
