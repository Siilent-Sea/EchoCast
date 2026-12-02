import { useEffect,useState } from 'react'
import { CalendarClock, Play } from 'lucide-react'
import {api,query} from './api'
import {Empty,errorText} from './ui'
import {partId,timestamp,type Program,type Revision} from './types'
import type {T} from './i18n'

export function Guide({revision,t,jump}:{revision?:Revision;t:T;jump:(p:Program)=>void}){
 const [horizon,setHorizon]=useState('24h')
 const [programs,setPrograms]=useState<Program[]>([])
 const [limit,setLimit]=useState(100)
 const [error,setError]=useState('')
 useEffect(()=>{
  if(!revision)return
  const controller=new AbortController()
  setError('');setLimit(100)
  const load=()=>void api<{programs:Program[]}>('/radio/epg'+query({horizon,revision_id:revision.revision_id}),'GET',undefined,controller.signal)
   .then(r=>{if(!controller.signal.aborted)setPrograms(r.programs)})
   .catch(e=>{if(!controller.signal.aborted)setError(errorText(e,t))})
  load()
  const timer=setInterval(load,60_000)
  return()=>{clearInterval(timer);controller.abort()}
 },[horizon,revision?.revision_id])
 return <main className="workbench">
  <div className="workspace-head"><h1><CalendarClock size={29}/>{t('epg')}</h1>
   <div className="segmented">{(['24h','72h','full'] as const).map((h,i)=><button key={h} className={horizon===h?'selected':''} onClick={()=>setHorizon(h)}>{t((['hours24','hours72','full'] as const)[i])}</button>)}</div>
  </div>
  <div className="stats-row"><div><small>{t('programs')}</small><strong>{revision?.parts.length||0}</strong></div><div><small>{t('cycle')}</small><strong>{timestamp(revision?.total_cycle_sec||0)}</strong></div></div>
  {error&&<p role="alert">{error}</p>}
  {!programs.length?<Empty title={t('empty')} detail={t('emptyDetail')}/>:<section className="surface table-scroll">
   <table><thead><tr><th>{t('start')}</th><th>{t('title')}</th><th>{t('category')}</th><th>{t('duration')}</th><th>{t('play')}</th></tr></thead>
    <tbody>{programs.slice(0,limit).map(p=><tr key={partId(p)+':'+p.start_at}>
     <td className="time-code">{new Date(p.start_at*1000).toLocaleString(undefined,{month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit'})}</td>
     <td>{p.title}</td><td>{p.category}</td><td className="time-code">{timestamp(p.duration_sec)}</td><td><button className="icon" aria-label={t('play')+' '+p.title} onClick={()=>jump(p)}><Play size={16}/></button></td>
    </tr>)}</tbody>
   </table>
   {limit<programs.length&&<button onClick={()=>setLimit(n=>n+100)}>{t('next')}</button>}
  </section>}
 </main>
}
