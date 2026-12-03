import { useEffect,useRef,useState } from 'react'
import { CalendarClock, ExternalLink, Play, RefreshCw } from 'lucide-react'
import {api,APIError,query} from './api'
import {Empty,errorText} from './ui'
import {partId,programURL,timestamp,type Program,type Revision} from './types'
import type {T} from './i18n'

export function Guide({revision,t,jump,onRefresh}:{revision?:Revision;t:T;jump:(p:Program)=>void;onRefresh?:()=>void}){
 const [horizon,setHorizon]=useState('24h')
 const [loaded,setLoaded]=useState<{revision:string;horizon:string;programs:Program[]}>()
 const programs=loaded&&loaded.revision===revision?.revision_id&&loaded.horizon===horizon?loaded.programs:[]
 const [limit,setLimit]=useState(100)
 const [tick,setTick]=useState(0)
 const [error,setError]=useState('')
 const recovered=useRef('')
 useEffect(()=>{
  if(!revision)return
  const controller=new AbortController()
  setError('');setLimit(100)
  const load=()=>void api<{programs:Program[]}>('/radio/epg'+query({horizon,revision_id:revision.revision_id}),'GET',undefined,controller.signal)
   .then(r=>{if(!controller.signal.aborted){setLoaded({revision:revision.revision_id,horizon,programs:r.programs});setError('')}})
   .catch(e=>{
    if(controller.signal.aborted)return
    if(e instanceof APIError&&e.code==='revision_unavailable'&&onRefresh&&recovered.current!==revision.revision_id){
     recovered.current=revision.revision_id
     onRefresh()
     return
    }
    setError(errorText(e,t))
   })
  load()
  const timer=setInterval(load,60_000)
  return()=>{clearInterval(timer);controller.abort()}
 },[horizon,revision?.revision_id,tick])
 const locale=typeof document!=='undefined'&&document.documentElement.lang?document.documentElement.lang:'zh-CN'
 const formatStart=(sec:number)=>new Intl.DateTimeFormat(locale,{month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hour12:false}).format(new Date(sec*1000))
 const shown=Math.min(limit,programs.length)
 return <main className="workbench">
  <div className="workspace-head"><h1><CalendarClock size={29}/>{t('epg')}</h1>
   <div className="segmented">{(['24h','72h','full'] as const).map((h,i)=><button key={h} className={horizon===h?'selected':''} onClick={()=>setHorizon(h)}>{t((['hours24','hours72','full'] as const)[i])}</button>)}</div>
  </div>
  <div className="stats-row"><div><small>{t('programs')}</small><strong>{revision?.parts.length||0}</strong></div><div><small>{t('cycle')}</small><strong>{timestamp(revision?.total_cycle_sec||0)}</strong></div></div>
  {error&&<p role="alert">{error}</p>}
  {!programs.length?<Empty title={t('empty')} detail={t('emptyDetail')}><button type="button" className="primary" onClick={()=>{setTick(n=>n+1);onRefresh?.()}}><RefreshCw size={15}/>{t('refreshData')}</button></Empty>:<section className="surface table-scroll">
   <table><thead><tr><th>{t('start')}</th><th>{t('title')}</th><th>{t('category')}</th><th>{t('duration')}</th><th>{t('play')}</th></tr></thead>
    <tbody>{programs.slice(0,limit).map(p=><tr key={partId(p)+':'+p.start_at}>
     <td className="time-code">{formatStart(p.start_at)}</td>
     <td>{p.title}</td><td>{p.category}</td><td className="time-code">{timestamp(p.duration_sec)}</td><td><div className="button-row">
      <button className="icon" aria-label={t('play')+' '+p.title} onClick={()=>jump(p)}><Play size={16}/></button>
      <a className="button icon" aria-label={t('openBili')+' · '+p.title} title={t('openBili')} href={programURL(p)} target="_blank" rel="noreferrer"><ExternalLink size={16}/></a>
     </div></td>
    </tr>)}</tbody>
   </table>
   {limit<programs.length&&<button onClick={()=>setLimit(n=>n+100)}>{t('loadMore')}（{shown} / {programs.length}）</button>}
  </section>}
 </main>
}
