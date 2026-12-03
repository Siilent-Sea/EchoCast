import {useEffect,useMemo,useRef,useState,type RefObject} from 'react'
import {AudioLines, BookOpen, ChevronLeft, ChevronRight, Clock3, ExternalLink, ListMusic, ListPlus, PanelRight, RefreshCw, Shuffle} from 'lucide-react'
import {api,query} from './api'
import {Annotations} from './Annotations'
import {Exports} from './Exports'
import {mse} from './media'
import {playbackNext} from './playbackOrder'
import {Player,type Controls,type Loop} from './Player'
import {Empty,Modal,errorText,save,stored} from './ui'
import {partId,programURL,timestamp,type Annotation,type Candidate,type Capabilities,type AnalysisRun,type LatestAnalysis,type MediaRef,type Part,type Plan,type Revision,type Root} from './types'
import type {Key,T} from './i18n'

export interface RadioEdit {uids:string[]; revision:Revision; part:Part}
type ClockMode='followClock'|'manualOffset'|'paused'
type RunningMode=Exclude<ClockMode,'paused'>
export type RadioResume={part:Part;revision:Revision;offset:number;mode:RunningMode;paused:boolean}
type Item={part:Part;offset:number;serial:number}
export const clock=(revision:Revision,now=Date.now()/1000):[Part,number]|undefined=>{
 if(!revision.total_cycle_sec)return
 let offset=((now-revision.activation_epoch)%revision.total_cycle_sec+revision.total_cycle_sec)%revision.total_cycle_sec
 for(const part of revision.parts){
  if(offset<part.duration_sec)return [part,offset]
  offset-=part.duration_sec
 }
}
export function nextItem(parts:Part[],item:Part,loop:Loop,auto:boolean):Part|undefined{
 if(loop==='single')return item
 const index=parts.findIndex(p=>partId(p)===partId(item))
 return parts[playbackNext(parts.length,index,loop,auto)]
}
interface Props{
 t:T; uids:string[]; revision?:Revision; jump?:RadioEdit; clearJump:()=>void
 theater:boolean; onTheater:()=>void; controls:RefObject<Controls|null>; mark:RefObject<(()=>void)|null>
 resume:RefObject<Map<string,RadioResume>>; onPin:(id:string)=>void; resync:RefObject<(()=>void)|null>; random:RefObject<(()=>void)|null>
 left:boolean; right:boolean; setLeft:(v:boolean)=>void; setRight:(v:boolean)=>void
 annotationOpen:boolean; setAnnotation:(v:boolean)=>void; defaultMuted:boolean; canEdit:boolean
 capability?:Capabilities; owner:boolean; roots:Root[]; onToolsInstalled:()=>void; skip:boolean; onSkip:(v:boolean)=>void; onRefresh:(fresh:boolean)=>void; configRevision:number; onSettings:()=>void
 channelLive?:boolean; catalogLoading?:boolean; onOpenLive?:()=>void; onAddToPlaylist?:(url:string)=>void
}
export function Radio(p:Props){
 const {t,revision,controls}=p
 const [item,setItem]=useState<Item>()
 const [pinned,setPinned]=useState<Revision>()
 const [mode,setMode]=useState<ClockMode>('followClock')
 const held=useRef<RunningMode>('followClock')
 const resumeKey=p.uids.join(',')
 const hold=useRef(false)
 const serial=useRef(0)
 const [auto,setAuto]=useState(()=>stored('auto-advance',true))
 const [loop,setLoop]=useState<Loop>(()=>stored('loop','list'))
 const [songs,setSongs]=useState(()=>stored('song-only',false))
 const [category,setCategory]=useState('')
 const [search,setSearch]=useState('')
 const [order,setOrder]=useState('newest')
 const [page,setPage]=useState(1)
 const [notice,setNotice]=useState('')
 const [songStarts,setSongStarts]=useState<Record<string,number>>({})
 const [override,setOverride]=useState<{part:Part;label:string}>()
 const [loadingOverride,setLoadingOverride]=useState(false)
 const [signalRun,setSignalRun]=useState<{ref:string;run:AnalysisRun}>()
 const [exportDraft,setExportDraft]=useState<{mode:'clips'|'cover';refMedia:MediaRef;chapters:Candidate[];time:number}>()
 const [annotation,setAnnotation]=useState<{key:string;value:Annotation}>()
 const video=useRef<HTMLVideoElement>(null)
 const requested=useRef('')
 const setClockMode=(v:ClockMode)=>{
  if(v!=='paused')held.current=v
  hold.current=v==='paused'
  setMode(v)
  const bookmark=p.resume.current.get(resumeKey)
  if(bookmark){bookmark.mode=held.current;bookmark.paused=hold.current}
 }
 const manualSeek=()=>{
  held.current='manualOffset'
  setClockMode(hold.current?'paused':'manualOffset')
 }
 const onPlay=(part:Part,offset:number,nextRevision:Revision,nextMode:RunningMode=held.current,paused=false)=>{
  setPinned(nextRevision);p.onPin(nextRevision.revision_id)
  held.current=nextMode
  p.resume.current.set(resumeKey,{part,revision:nextRevision,offset,mode:nextMode,paused})
  if(p.resume.current.size>24)p.resume.current.delete(p.resume.current.keys().next().value!)
  setClockMode(paused?'paused':nextMode)
  setItem({part,offset,serial:++serial.current})
 }
 const align=()=>{
  if(!revision)return
  hold.current=false
  const target=clock(revision)
  if(target)onPlay(...target,revision,'followClock')
 }
 const signature=p.uids.join(',')
 useEffect(()=>{
  if(!revision)return
  if(p.jump?.uids.join(',')===signature){
   onPlay(p.jump.part,0,p.jump.revision,'manualOffset');p.clearJump();return
  }
  if(!item&&requested.current!==revision.revision_id){
   requested.current=revision.revision_id
   const resume=p.resume.current.get(resumeKey)
   const savedPart=resume&&revision.parts.find(part=>partId(part)===partId(resume.part))
   if(resume&&savedPart&&(resume.paused||resume.mode==='manualOffset')){
    onPlay(savedPart,resume.offset,revision,resume.mode,resume.paused)
   }else align()
  }
 },[revision,item,p.jump,signature])
 useEffect(()=>{
  const resync=()=>{if(document.visibilityState==='visible'&&mode==='followClock')align()}
  document.addEventListener('visibilitychange',resync)
  return()=>document.removeEventListener('visibilitychange',resync)
 },[revision,mode])
 const part=item?.part
 const id=part?partId(part):''
 const related=useMemo(()=>pinned?.parts.filter(p=>p.bvid===part?.bvid)
  .sort((a,b)=>(a.page??Infinity)-(b.page??Infinity))||[],[pinned,part?.bvid])
 const fetchSongs=(signal?:AbortSignal)=>{
  if(!revision)return
  void api<Record<string,number>>('/radio/song-programs'+query({revision_id:revision.revision_id}),'GET',undefined,signal)
   .then(v=>{if(!signal?.aborted)setSongStarts(v)}).catch(e=>{if(!signal?.aborted)setNotice(errorText(e,t))})
 }
 useEffect(()=>{
  if(!songs)return
  const controller=new AbortController()
  fetchSongs(controller.signal)
  return()=>controller.abort()
 },[songs,revision?.revision_id])
 const annotationPath=part?'/annotations/'+id+query({uid:part.uid}):''
 useEffect(()=>{
  if(!part)return
  const controller=new AbortController()
  const media_ref=JSON.stringify({kind:'bilibili',uid:part.uid,bvid:part.bvid,cid:part.cid})
  void api<LatestAnalysis>('/segments/latest'+query({media_ref}),'GET',undefined,controller.signal)
   .then(value=>{if(!controller.signal.aborted)setSignalRun(value.found?{ref:id,run:value.run}:undefined)}).catch(()=>{})
  return()=>controller.abort()
 },[part?.uid,id])
 useEffect(()=>{
  if(!annotationPath)return
  const c=new AbortController()
  void api<Annotation>(annotationPath,'GET',undefined,c.signal).then(value=>{
   if(!c.signal.aborted)setAnnotation({key:annotationPath,value})
  }).catch(e=>{if(!c.signal.aborted)setNotice(errorText(e,t))})
  return()=>c.abort()
 },[annotationPath])
 const marks=annotation?.key===annotationPath?annotation?.value:undefined
 const chapters=marks?.chapters||[]
 const songIntervals=chapters.filter(c=>c.kind==='song')
 const songOffset=(item:Item)=>{
  const position=item.offset*1000
  if(songIntervals.some(c=>c.start_ms<=position&&position<c.end_ms))return item.offset
  return (songIntervals.find(c=>c.start_ms>position)||songIntervals[0])?.start_ms/1000
 }
 const changeSongs=()=>{
  if(item&&video.current?.readyState)setItem({...item,offset:video.current.currentTime,serial:++serial.current})
  setSongs(!songs);save('song-only',!songs)
 }
 const source=(signal:AbortSignal,qn:number,preferMSE:number,fresh=false)=>{
  if(!part)return Promise.reject(new Error('program_unavailable'))
  return api<Plan>('/radio/playplan'+query({uid:part.uid,part_id:id,revision_id:pinned?.revision_id||'',qn,mse:preferMSE,fresh:fresh?1:0}),'GET',undefined,signal)
 }
 const nextSong=(manual=false)=>{
  if(!item||!revision)return
  const pool=revision.parts
  const index=pool.findIndex(p=>partId(p)===id)
  const ordered=loop==='list'?[...pool.slice(index+1),...pool.slice(0,index+1)]:pool.slice(index+1)
  const eligible=(loop==='random'?pool.filter(p=>partId(p)!==id):ordered).filter(p=>songStarts[partId(p)]!==undefined)
  const next=loop==='random'?eligible[Math.floor(Math.random()*eligible.length)]:eligible[0]
  if(next&&(auto||manual)){onPlay(next,songStarts[partId(next)]/1000,revision,'manualOffset');return}
  video.current?.pause();setClockMode('paused')
 }

 const filters=useMemo(()=>{
  const counts=new Map<string,number>()
  for(const part of revision?.parts||[])counts.set(part.category,(counts.get(part.category)||0)+1)
  return Array.from(counts).filter(([k])=>k).sort((a,b)=>b[1]-a[1]||a[0].localeCompare(b[0]))
 },[revision])
 const catalog=useMemo(()=>[...(revision?.parts||[])].filter(c=>(!category||c.category===category)&&
  (c.title+' '+new Date(c.published_at*1000).toISOString().slice(0,10)).toLowerCase().includes(search.toLowerCase()))
  .sort((a,b)=>order==='activity'?b.activity-a.activity:order==='oldest'?a.published_at-b.published_at:b.published_at-a.published_at),[revision,category,search,order])
 useEffect(()=>setPage(1),[category,search,order])
 const random=async()=>{
  try{
   const choice=await api<Part>('/radio/random','POST',{uids:p.uids,exclude:id,category,query:search})
   if(revision)onPlay(choice,0,revision,'manualOffset')
  }catch(e){setNotice(errorText(e,t))}
 }
 useEffect(()=>{
  p.resync.current=align;p.random.current=()=>void random()
  return()=>{p.resync.current=null;p.random.current=null}
 })
 const advance=()=>{
  if(!item||!revision)return
  if(songs){
   if(loop==='single'&&songIntervals[0]){onPlay(item.part,songIntervals[0].start_ms/1000,revision,'manualOffset');return}
   nextSong()
   return
  }
  if(mode==='followClock'&&loop==='list'&&auto){
   const target=clock(revision)
   if(target&&partId(target[0])!==id){onPlay(...target,revision);return}
  }
  const next=nextItem(revision.parts,item.part,loop,auto)
  if(next){onPlay(next,0,revision,loop==='single'||loop==='random'?'manualOffset':undefined);return}
  setClockMode('paused')
  video.current?.pause()
 }
 const timeChanged=(sec:number)=>{
  const bookmark=p.resume.current.get(resumeKey)
  if(bookmark&&part&&partId(bookmark.part)===partId(part))bookmark.offset=sec
  const v=video.current
  if(!v||v.paused||v.seeking)return
  const pos=Math.round(sec*1000)
  if(songs&&songIntervals.length){
   if(songIntervals.some(c=>c.start_ms<=pos&&pos<c.end_ms))return
   const next=songIntervals.find(c=>c.start_ms>pos)
   if(next){v.currentTime=next.start_ms/1000;return}
   if(loop==='single'){v.currentTime=songIntervals[0].start_ms/1000;return}
   advance();return
  }
  if(p.skip){
   const interval=chapters.find(c=>c.kind==='idle'&&c.start_ms<=pos&&pos<c.end_ms)
   if(interval)v.currentTime=interval.end_ms/1000
  }
 }
 const upcoming=(()=>{
  if(!pinned||!part)return []
  const i=pinned.parts.findIndex(c=>partId(c)===id)
  return [...pinned.parts.slice(i+1),...pinned.parts.slice(0,i)].slice(0,12)
 })()
 const chaptersRail=<section className="rail-panel">
  <div className="section-title"><h2><BookOpen size={18}/>{t('chapters')}</h2><button className="icon" aria-label={t('close')} onClick={()=>p.setLeft(false)}><ChevronLeft size={19}/></button></div>
  {songs&&!songIntervals.length&&<p className="subtle">{t('noSongs')}</p>}
  <div className="queue">
   {!chapters.length&&<p className="subtle">{t('noChapters')}</p>}
   {chapters.map(c=><button className="queue-row" key={c.candidate_id} onClick={()=>{if(video.current){manualSeek();video.current.currentTime=c.start_ms/1000}}}>
    <time>{timestamp(c.start_ms/1000)}</time><span>{c.title||t(c.kind as Key)}<small>{t(c.source==='manual'?'manualSource':c.source==='comment_timestamp'?'commentSource':'autoSource')}</small></span>
   </button>)}
  </div>
 </section>
 const queue=<section className="rail-panel">
  <div className="section-title"><h2><ListMusic size={18}/>{t('upcoming')}</h2><button className="icon" aria-label={t('close')} onClick={()=>p.setRight(false)}><ChevronRight size={19}/></button></div>
  <div className="queue">
   {upcoming.map((c,i)=><button className="queue-row" key={partId(c)} onClick={()=>pinned&&onPlay(c,0,pinned,'manualOffset')}>
    <span className="queue-index">{String(i+1).padStart(2,'0')}</span><span>{c.title}<small>{[c.category,timestamp(c.duration_sec)].filter(Boolean).join(' · ')}</small></span>
   </button>)}
  </div>
 </section>
 return <main className={'workbench radio-workbench '+(p.theater?'theater':'')}>
  {!p.theater&&<div className="workspace-head"><div>{part&&<p className="kicker"><AudioLines size={17}/> {t('radio')}</p>}<h1 title={part?.title}>{part?.title||t('radio')}</h1></div>
   <div className="button-row">
    {p.channelLive&&p.onOpenLive&&<button type="button" className="live-badge" onClick={p.onOpenLive}><i className="live-dot"/>{t('liveNow')} · {t('openInLive')}</button>}
    <button onClick={()=>p.onRefresh(true)} disabled={!p.canEdit}><RefreshCw size={16}/>{t('refresh')}</button>
    <button onClick={align} disabled={!revision?.parts.length}><Clock3 size={16}/>{t('resync')}</button>
   </div>
  </div>}
  {p.uids.length>1&&<p className="notice">{t('blended')} · {p.uids.length} {t('channelUnit')}</p>}
  {notice&&<p className="notice" role="status">{notice}<button className="quiet" onClick={()=>setNotice('')}>{t('close')}</button></p>}
  {!part&&(p.catalogLoading?<Empty title={t('catalogFetching')} detail={t('refreshStarted')}/>:<Empty title={t('empty')} detail={t('emptyDetail')}>{p.canEdit&&<button className="primary" onClick={()=>p.onRefresh(true)}>{t('refresh')}</button>}</Empty>)}
  {part&&item&&<div className={'stage-grid '+(p.theater&&p.left?'has-left ':'')+(p.right?'has-right':'')}>
   {p.theater&&p.left&&chaptersRail}
   <div className="stage-main">
    <Player audioScope="radio" t={t} heading={part.title} subtitle={t(mode==='followClock'?'onAir':mode==='paused'?'paused':'manual')}
     theater={p.theater} onTheater={p.onTheater} controls={controls} video={video} defaultMuted={p.defaultMuted}
     energy={signalRun?.ref===id?signalRun.run.raw_observations.danmaku_bins_15s:undefined}
     source={!songs||songIntervals.length?{key:String(item.serial)+':'+songs,offset:songs?songOffset(item):item.offset,load:async(signal,qn,fresh)=>{
      const prefer=mse()?1:0
      try{return await source(signal,qn,prefer,fresh)}
      catch(e){if(!prefer||signal.aborted)throw e;return source(signal,qn,0,true)}
     }}:undefined}
     progressive={(signal,qn)=>source(signal,qn,0,true)}
     offline={songs&&marks&&!songIntervals.length?t('noSongs'):undefined}
     onTime={timeChanged} onEnded={advance} onScrub={manualSeek} onPause={value=>setClockMode(value?'paused':held.current)}
     startPaused={hold.current} auto={auto} setAuto={value=>{setAuto(value);save('auto-advance',value)}} loop={loop} setLoop={value=>{setLoop(value);save('loop',value)}}/>
    <div className="stage-actions stage-actions-split">
     <div className="stage-actions-group button-row">
      {related.length>1&&pinned&&<label>{t('videoParts')} {related.findIndex(p=>partId(p)===id)+1}/{related.length}{' '}
       <select aria-label={t('videoParts')} style={{maxWidth:'min(20rem,55vw)'}} value={id} onChange={e=>{
        const target=related.find(p=>partId(p)===e.target.value)
        if(target)onPlay(target,0,pinned,'manualOffset')
       }}>{related.map(p=><option key={partId(p)} value={partId(p)}>{p.page?'P'+p.page+' · ':''}{p.title}</option>)}</select>
      </label>}
      <button onClick={()=>void random()}><Shuffle size={17}/>{t('random')}</button>
      <button aria-pressed={songs} onClick={changeSongs}>{t('songs')}</button>
      <button aria-pressed={p.skip} disabled={!p.canEdit} onClick={()=>p.onSkip(!p.skip)}>{t('silence')}</button>
      {p.theater&&!p.left&&<button onClick={()=>p.setLeft(true)}>{t('chapters')}</button>}
      {!p.right&&<button onClick={()=>p.setRight(true)}><PanelRight size={17}/>{t('upcoming')}</button>}
     </div>
     <div className="stage-actions-group button-row">
      <button onClick={()=>p.setAnnotation(!p.annotationOpen)} aria-expanded={p.annotationOpen}><BookOpen size={17}/>{t('annotations')}</button>
      {p.owner&&<><button title={!chapters.length?t('noChapters'):undefined} disabled={!chapters.length&&Boolean(p.capability?.ffmpeg&&p.capability.ffprobe)} onClick={()=>setExportDraft({mode:'clips',refMedia:{kind:'bilibili',uid:part.uid,bvid:part.bvid,cid:part.cid},chapters:[...chapters],time:Math.round((video.current?.currentTime||0)*1000)})}>{t('clipExport')}</button><button onClick={()=>setExportDraft({mode:'cover',refMedia:{kind:'bilibili',uid:part.uid,bvid:part.bvid,cid:part.cid},chapters:[...chapters],time:Math.round((video.current?.currentTime||0)*1000)})}>{t('coverExport')}</button></>}
      {p.onAddToPlaylist&&<button type="button" onClick={()=>p.onAddToPlaylist?.(programURL(part))}><ListPlus size={16}/>{t('addToPlaylist')}</button>}
      <a className="button" href={programURL(part)} target="_blank" rel="noreferrer"><ExternalLink size={16}/>{t('openBili')}</a>
     </div>
    </div>
    {!p.theater&&chapters.length>0&&<div className="chip-row">{chapters.map(c=><button key={c.candidate_id} onClick={()=>{if(video.current){manualSeek();video.current.currentTime=c.start_ms/1000}}}>{timestamp(c.start_ms/1000)} · {c.title||t(c.kind as Key)}<small>{t(c.source==='manual'?'manualSource':c.source==='comment_timestamp'?'commentSource':'autoSource')}</small></button>)}</div>}
    {songs&&marks&&!songIntervals.length&&<div className="button-row">
     <button className="primary" onClick={()=>nextSong(true)} disabled={!Object.keys(songStarts).length}>{t('nextSong')}</button>
     <button type="button" onClick={changeSongs}>{t('songs')} · {t('close')}</button>
     <button type="button" onClick={()=>p.setAnnotation(true)}><BookOpen size={16}/>{t('annotations')}</button>
    </div>}
    {p.annotationOpen&&marks&&<Annotations key={annotationPath} path={annotationPath} media={{kind:'bilibili',uid:part.uid,bvid:part.bvid,cid:part.cid}} set={marks}
     setValue={value=>{setAnnotation({key:annotationPath,value});if(songs)fetchSongs()}} video={video} markRef={p.mark} onRun={run=>setSignalRun({ref:id,run})} t={t} canEdit={p.canEdit} capability={p.capability} owner={p.owner} onToolsInstalled={p.onToolsInstalled}/>}
   </div>
   {p.right&&queue}
  </div>}
  {!p.theater&&!!catalog.length||!p.theater&&!!revision?.parts.length?<section className="surface catalog">
   <div className="section-title"><h2>{t('catalog')}</h2><span className="counter">{catalog.length}</span></div>
   <div className="chip-row"><button aria-pressed={!category} onClick={()=>setCategory('')}>{t('all')}</button>{filters.map(([label,n])=><button aria-pressed={category===label} key={label} onClick={()=>setCategory(label)}>{label} <small>{n}</small></button>)}</div>
   <div className="button-row filters">
    <input aria-label={t('search')} placeholder={t('search')} value={search} onChange={e=>setSearch(e.target.value)}/>
    <select value={order} aria-label={t('order')} onChange={e=>setOrder(e.target.value)}>{(['newest','oldest','activity'] as const).map(o=><option key={o} value={o}>{t(o)}</option>)}</select>
   </div>
   <div className="table-scroll"><table><thead><tr><th>{t('title')}</th><th>{t('category')}</th><th>{t('duration')}</th><th>{t('play')}</th></tr></thead>
    <tbody>{catalog.slice((page-1)*20,page*20).map(c=><tr key={partId(c)}><td>{c.title}</td><td>{c.category}
     {p.canEdit&&<button className="quiet" onClick={()=>setOverride({part:c,label:c.category})}>{t('categoryOverride')}</button>}</td><td className="time-code">{timestamp(c.duration_sec)}</td><td><button onClick={()=>revision&&onPlay(c,0,revision,'manualOffset')}>{t('play')}</button></td></tr>)}</tbody></table></div>
   {catalog.length>20&&<div className="button-row"><button disabled={page<=1} onClick={()=>setPage(n=>n-1)}>{t('previous')}</button><span>{page} / {Math.ceil(catalog.length/20)}</span><button disabled={page*20>=catalog.length} onClick={()=>setPage(n=>n+1)}>{t('next')}</button></div>}
  </section>:null}
  {exportDraft&&<Exports t={t} onRootsChanged={p.onSettings} roots={p.roots} capability={p.capability} onToolsInstalled={p.onToolsInstalled} refMedia={exportDraft.refMedia} chapters={exportDraft.chapters}
   time={exportDraft.time} initial={exportDraft.mode} onClose={()=>setExportDraft(undefined)}/>}
  {override&&<Modal title={t('categoryOverride')} t={t} onClose={()=>setOverride(undefined)}>
   <p>{override.part.title}</p>
   <form className="fields" onSubmit={e=>{
    e.preventDefault();setLoadingOverride(true)
    void api('/radio/category-override','PATCH',{uid:override.part.uid,part_id:partId(override.part),category:override.label,expected_revision:p.configRevision})
     .then(()=>{p.onSettings();setOverride(undefined)}).catch(e=>setNotice(errorText(e,t))).finally(()=>setLoadingOverride(false))
   }}>
    <label>{t('category')}<input value={override.label} maxLength={128} onChange={e=>setOverride({...override,label:e.target.value})}/></label>
    <button className="primary" disabled={loadingOverride}>{t('save')}</button>
    {notice&&<p role="alert">{notice}</p>}
   </form>
  </Modal>}
 </main>
}
