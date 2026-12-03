import {useEffect,useMemo,useRef,useState,type RefObject} from 'react'
import {Heart,ListMusic,Music2,Play,Shuffle} from 'lucide-react'
import {APIError,api,query} from './api'
import {mse} from './media'
import {playbackNext} from './playbackOrder'
import {Player,type Controls,type Loop} from './Player'
import {Empty,Modal,errorText,save,stored} from './ui'
import {timestamp,type Plan,type Status} from './types'
import type {Key,T} from './i18n'

type Tags={language?:string;style?:string;vocalist?:string}
type Track={id:string;title:string;artist:string;cover:string;duration_sec:number;favorite:boolean;tags:Tags}
type Library={revision:number;playlists:{id:string;name:string;count:number}[]}
type Detail={revision:number;playlist:{id:string;name:string;tracks:Track[];sources:unknown[]};axes:Partial<Record<keyof Tags,string[]>>;tag_revision:number}
type Lyric={found:boolean;syncedLyrics:string;plainLyrics:string}
type Active={id:string;offset:number;serial:number}
const axes=[['language','languageTag'],['style','styleTag'],['vocalist','vocalist']] as const
const languages=['Chinese','Japanese','English','Korean','Other']
const styles=['Pop','Ballad','Rock','Dance','Folk','Traditional','Jazz','Classic',"Children's",'ACG','Uncategorized']
const languageKeys:Record<string,Key>={
 Chinese:'langChinese',Japanese:'langJapanese',English:'langEnglish',Korean:'langKorean',Other:'langOther',
}
const styleKeys:Record<string,Key>={
 Pop:'stylePop',Ballad:'styleBallad',Rock:'styleRock',Dance:'styleDance',Folk:'styleFolk',
 Traditional:'styleTraditional',Jazz:'styleJazz',Classic:'styleClassic',"Children's":'styleChildrens',
 ACG:'styleACG',Uncategorized:'styleUncategorized',
}
const tagDisplay=(axis:keyof Tags,value:string|undefined,t:T)=>{
 if(!value)return ''
 const key=axis==='language'?languageKeys[value]:axis==='style'?styleKeys[value]:undefined
 return key?t(key):value
}
function shuffled(ids:string[]):string[]{
 const copy=ids.slice()
 for(let i=copy.length-1;i>0;i--){const j=Math.floor(Math.random()*(i+1));[copy[i],copy[j]]=[copy[j],copy[i]]}
 return copy
}
function lrc(text:string){
 const rows:{at:number;text:string}[]=[]
 const offset=Number(text.match(/\[offset:([+-]?\d+)\]/i)?.[1]||0)/1000
 for(const line of text.split('\n')){
  const times=Array.from(line.matchAll(/\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?\]/g))
  const words=line.replace(/\[.*?\]/g,'').trim()
  for(const match of times)if(words)rows.push({at:+match[1]*60+ +match[2]+Number('0.'+(match[3]||'0'))+offset,text:words})
 }
 return rows.sort((a,b)=>a.at-b.at)
}
export function Playlist({t,auth,muted,controls,initialImportURL,clearInitialImport}:{
 t:T;auth:Status;muted:boolean;controls:RefObject<Controls|null>;initialImportURL?:string;clearInitialImport?:()=>void
}){
 const [library,setLibrary]=useState<Library>()
 const [id,setId]=useState(()=>stored('playlist-selected',''))
 const [detail,setDetail]=useState<Detail>()
 const [detailRefresh,setDetailRefresh]=useState(0)
 const [name,setName]=useState('')
 const [source,setSource]=useState('')
 const [prefillHint,setPrefillHint]=useState(false)
 const [dialog,setDialog]=useState<'new'|'rename'|'tags'|null>(null)
 const [error,setError]=useState('')
 const [busy,setBusy]=useState(false)
 const [filter,setFilter]=useState<Tags>({})
 const [keyword,setKeyword]=useState('')
 const [favorites,setFavorites]=useState(false)
 const [selected,setSelected]=useState<string[]>([])
 const [tags,setTags]=useState<Tags>({})
 const [destination,setDestination]=useState('')
 const [active,setActive]=useState<Active>()
 const [queue,setQueue]=useState<string[]>([])
 const [loop,setLoop]=useState<Loop>(()=>stored('playlist-loop','list'))
 const [auto,setAuto]=useState(()=>stored('playlist-auto',true))
 const [overlay,setOverlay]=useState(()=>stored('playlist-overlay',false))
 const [showQueue,setShowQueue]=useState(false)
 const [lyrics,setLyrics]=useState<Lyric>()
 const [time,setTime]=useState(0)
 const [playing,setPlaying]=useState(false)
 const serial=useRef(0)
 const video=useRef<HTMLVideoElement>(null)
 const importInput=useRef<HTMLInputElement>(null)
 const lyricLine=useRef<HTMLParagraphElement>(null)
 const resume=useRef('')
 const saveClock=useRef(0)
 const featured=detail?.playlist.id===id?detail:undefined
 const playlistPath='/playlists/'+encodeURIComponent(id)
 const track=featured?.playlist.tracks.find(v=>v.id===active?.id)
 const report=(e:unknown)=>setError(errorText(e,t))
 const loadLibrary=async()=>{
  const list=await api<Library>('/playlists')
  setLibrary(list)
  setId(k=>list.playlists.some(l=>l.id===k)?k:list.playlists[0]?.id||'')
  return list
 }
 useEffect(()=>{void loadLibrary().catch(report)},[])
 useEffect(()=>{
  if(!initialImportURL)return
  setSource(initialImportURL)
  setPrefillHint(true)
  clearInitialImport?.()
  requestAnimationFrame(()=>importInput.current?.focus())
 },[initialImportURL,clearInitialImport])
 useEffect(()=>{
  setActive(undefined);setQueue([]);setSelected([]);setFilter({});setDestination('');resume.current=''
 },[id])
 useEffect(()=>{
  if(!id){setDetail(undefined);return}
  save('playlist-selected',id)
  const ctl=new AbortController()
  void api<Detail>(playlistPath,'GET',undefined,ctl.signal).then(value=>{if(!ctl.signal.aborted)setDetail(value)}).catch(e=>{if(!ctl.signal.aborted)report(e)})
  return()=>ctl.abort()
 },[id,detailRefresh])
 useEffect(()=>{
  if(!featured||resume.current===id)return
  resume.current=id
  const last=stored<{id:string;offset:number}|null>('playlist-pos-'+id,null)
  if(last&&featured.playlist.tracks.some(t=>t.id===last.id)){
   setActive({...last,offset:Number.isFinite(last.offset)?Math.max(0,last.offset):0,serial:++serial.current})
   setQueue(featured.playlist.tracks.map(row=>row.id))
  }
 },[featured,id])
 useEffect(()=>{
  setLyrics(undefined)
  if(!track)return
  const c=new AbortController()
  void api<Lyric>('/lyrics/search'+query({track_name:track.title,artist_name:track.tags.vocalist||track.artist}),'GET',undefined,c.signal).then(setLyrics).catch(()=>{})
  return()=>c.abort()
 },[track?.id,track?.title,track?.tags.vocalist])
 const lyricRows=useMemo(()=>lrc(lyrics?.syncedLyrics||''),[lyrics?.syncedLyrics])
 const currentLine=lyricRows.reduce((current,row,index)=>row.at<=time?index:current,-1)
 useEffect(()=>{lyricLine.current?.scrollIntoView({block:'nearest'})},[currentLine,overlay])
 const filtered=useMemo(()=>featured?.playlist.tracks.filter(row=>(!favorites||row.favorite)&&
  (!keyword||(row.title+' '+row.artist).toLowerCase().includes(keyword.toLowerCase()))&&axes.every(([key])=>!filter[key]||filter[key]===row.tags[key]))||[],
  [featured,keyword,favorites,filter])
 const run=async(work:()=>Promise<unknown>,refresh=true)=>{
  setError('');setBusy(true)
  try{await work();if(refresh){await loadLibrary();setDetailRefresh(v=>v+1)}}
  catch(e){
   report(e)
   if(e instanceof APIError&&e.status===409){
    await loadLibrary().catch(()=>{})
    setDetailRefresh(v=>v+1)
   }
  }
  finally{setBusy(false)}
 }
 const select=(item:string,order?:string[],offset=0)=>{
  if(order)setQueue(order)
  setActive({id:item,offset,serial:++serial.current})
  setTime(offset);saveClock.current=0
  save('playlist-pos-'+id,{id:item,offset})
 }
 const advance=(direction:number,ended=false)=>{
  if(!active)return
  const order=queue.length?queue:filtered.map(row=>row.id)
  const available=order.filter(key=>featured?.playlist.tracks.some(row=>row.id===key))
  const index=available.indexOf(active.id)
  const step=playbackNext(available.length,index,loop,auto,direction,ended,true)
  if(step>=0){select(available[step]);return}
  if(ended&&!auto){video.current?.pause();return}
  if(loop==='random'&&direction>0&&available.length){
   const shuffledQueue=shuffled(available).filter(x=>x!==active.id)
   if(shuffledQueue.length){select(shuffledQueue[0],[...shuffledQueue,active.id]);return}
  }
  video.current?.pause();setError(t('boundary'))
 }
 const playAll=(shuffle:boolean)=>{
  const order=filtered.map(row=>row.id)
  const next=shuffle||loop==='random'?shuffled(order):order
  if(next[0])select(next[0],next)
 }
 const loadPlan=(signal:AbortSignal,qn:number,useMSE:boolean)=>api<Plan>(playlistPath+'/playplan'+query({track_id:active?.id||'',qn,mse:useMSE?1:0}),'GET',undefined,signal)
 const editTracks=(ids:string[],values:object)=>api(playlistPath+'/tracks','PATCH',{expected_revision:featured!.revision,track_ids:ids,...values})
 const saveTime=(value:number)=>{
  if(lrcVisible||Math.abs(value-time)>=.5)setTime(value)
  if(active&&Math.abs(value-saveClock.current)>=1){saveClock.current=value;save('playlist-pos-'+id,{id:active.id,offset:value})}
 }
 const lrcVisible=overlay&&lyricRows.length>0
 const hasPlaylists=Boolean(library?.playlists.length)
 const hasFilter=Boolean(keyword||favorites||Object.values(filter).some(Boolean))
 const allFilteredSelected=filtered.length>0&&filtered.every(r=>selected.includes(r.id))
 return <main className="workbench">
  <header className="workspace-head"><h1><ListMusic size={26}/>{t('playlist')}</h1>
   {hasPlaylists&&<div className="button-row">
    <select aria-label={t('playlist')} value={id} onChange={e=>setId(e.target.value)}><option value="">—</option>{library?.playlists.map(p=><option key={p.id} value={p.id}>{p.name} · {p.count}</option>)}</select>
    <button className="primary" disabled={!auth.can_control||!library} onClick={()=>{setName('');setDialog('new')}}>{t('newList')}</button>
    {featured&&<><button disabled={!auth.can_control||busy} onClick={()=>{setName(featured.playlist.name);setDialog('rename')}}>{t('rename')}</button>
     <button className="danger" disabled={!auth.can_control||busy} onClick={()=>{if(window.confirm(t('remove')+' '+featured.playlist.name+'?'))void run(()=>api(playlistPath,'DELETE',{expected_revision:featured.revision}))}}>{t('remove')}</button></>}
   </div>}
  </header>
  {error&&<p role="status" className="notice">{error}<button onClick={()=>setError('')}>{t('close')}</button></p>}
  {prefillHint&&source&&<p role="status" className="notice">{t('addToPlaylist')} · {source}<button onClick={()=>setPrefillHint(false)}>{t('close')}</button></p>}
  {track&&active&&<section className="song-stage">
   <Player audioScope="playlist" t={t} defaultMuted={muted} theater={false} controls={controls} video={video} heading={track.title} subtitle={track.artist}
    source={{key:id+':'+active.serial,offset:active.offset,load:async(signal,qn)=>{
     const enabled=mse();try{return await loadPlan(signal,qn,enabled)}catch(e){if(!enabled||signal.aborted)throw e;return loadPlan(signal,qn,false)}
    }}}
    progressive={(signal,qn)=>loadPlan(signal,qn,false)} onTime={saveTime} onEnded={()=>advance(1,true)}
    onPause={p=>setPlaying(!p)} onScrub={()=>{if(video.current)save('playlist-pos-'+id,{id:track.id,offset:video.current.currentTime})}}
    auto={auto} setAuto={v=>{setAuto(v);save('playlist-auto',v)}} loop={loop} setLoop={v=>{setLoop(v);save('playlist-loop',v);if(v==='random')setQueue([track.id,...shuffled(filtered.map(v=>v.id).filter(k=>k!==track.id))])}}>
    {overlay&&<div className="music-stage">
     <div className={'album '+(playing?'rotating':'')}>{track.cover?<img src={track.cover} alt=""/>:<Music2 size={52}/>}</div>
     <div className="music-detail"><h2>{track.title}</h2><p>{track.artist}</p>
      <div className="song-lyrics" tabIndex={0} aria-label={t('lyrics')}>{lyricRows.length?lyricRows.map((line,i)=><p key={i} ref={i===currentLine?lyricLine:undefined} className={i===currentLine?'lyric-current':''}>{line.text}</p>):<p>{lyrics?.plainLyrics||t('noLyrics')}</p>}</div>
     </div>
    </div>}
    {showQueue&&<aside className="song-queue"><div className="section-title"><strong>{t('queue')}</strong><button onClick={()=>setShowQueue(false)}>{t('close')}</button></div>
     {(queue.length?queue:filtered.map(row=>row.id)).map(key=>{const queued=featured?.playlist.tracks.find(row=>row.id===key);return queued&&<button key={key} className={key===active.id?'selected':''} onClick={()=>select(key)}>{queued.title}</button>})}
    </aside>}
   </Player>
   <div className="button-row">
    <button onClick={()=>advance(-1)}>{t('trackPrevious')}</button><button onClick={()=>advance(1)}>{t('trackNext')}</button>
    <button aria-pressed={track.favorite} disabled={!auth.can_control||busy} onClick={()=>void run(()=>editTracks([track.id],{favorite:!track.favorite}))}><Heart size={17}/>{t('favorites')}</button>
    <button aria-pressed={overlay} onClick={()=>{setOverlay(!overlay);save('playlist-overlay',!overlay)}}>{t('musicOverlay')}</button>
    <button aria-pressed={showQueue} onClick={()=>setShowQueue(!showQueue)}>{t('queue')}</button>
   </div>
  </section>}
  {featured?<section className="surface">
   <form className="button-row" onSubmit={e=>{e.preventDefault();void run(async()=>{await api(playlistPath+'/import','POST',{expected_revision:featured.revision,value:source});setSource('');setPrefillHint(false)})}}>
    <input ref={importInput} aria-label={t('importMedia')} placeholder={t('importMedia')} value={source} onChange={e=>setSource(e.target.value)} disabled={!auth.can_control}/>
    <button className="primary" disabled={!auth.can_control||busy||!source.trim()}>{t('importMedia')}</button>
    <button type="button" disabled={!auth.can_control||busy||!featured.playlist.sources.length} onClick={()=>void run(()=>api(playlistPath+'/refresh','POST',{expected_revision:featured.revision}))}>{t('refreshData')}</button>
   </form>
   {featured.playlist.tracks.length>0?<>
    <div className="button-row">
     <button className="primary" disabled={!filtered.length} onClick={()=>playAll(false)}><Play size={16}/>{t('playAll')}</button>
     <button disabled={!filtered.length} onClick={()=>playAll(true)}><Shuffle size={16}/>{t('shufflePlay')}</button>
     <input aria-label={t('search')} placeholder={t('search')} value={keyword} onChange={e=>setKeyword(e.target.value)}/>
     <button aria-pressed={favorites} onClick={()=>setFavorites(!favorites)}>{t('favorites')}</button>
     {axes.map(([key,label])=>featured.axes[key]&&<select key={key} aria-label={t(label)} value={filter[key]||''} onChange={e=>setFilter({...filter,[key]:e.target.value})}>
      <option value="">{t(label)} · {t('all')}</option>{featured.axes[key]?.map(v=><option key={v} value={v}>{tagDisplay(key,v,t)}</option>)}</select>)}
    </div>
    {auth.can_control&&selected.length>0&&<div className="button-row">
     <span>{t('selected')} {selected.length}</span><button onClick={()=>{setTags({});setDialog('tags')}}>{t('editTags')}</button>
     <select aria-label={t('move')} value={destination} onChange={e=>setDestination(e.target.value)}><option value="">{t('move')}</option>{library?.playlists.filter(p=>p.id!==id).map(p=><option value={p.id} key={p.id}>{p.name}</option>)}</select>
     <button disabled={!destination||busy} onClick={()=>void run(async()=>{await editTracks(selected,{move_to:destination});setSelected([])})}>{t('move')}</button>
    </div>}
    {filtered.length>0?<div className="table-scroll"><table><thead><tr>
     <th><input type="checkbox" aria-label={t('selected')} checked={allFilteredSelected} onChange={e=>setSelected(e.target.checked?filtered.map(r=>r.id):[])}/></th>
     <th>{t('title')}</th><th>{t('vocalist')}</th><th>{t('styleTag')}</th><th>{t('duration')}</th><th>{t('play')}</th>
    </tr></thead>
     <tbody>{filtered.map(row=><tr key={row.id} className={active?.id===row.id?'song-current':''}>
      <td><input type="checkbox" aria-label={t('selected')+' '+row.title} checked={selected.includes(row.id)} onChange={e=>setSelected(e.target.checked?[...selected,row.id]:selected.filter(x=>x!==row.id))}/></td>
      <td>{row.title}{row.favorite&&' ♥'}</td><td>{row.tags.vocalist||row.artist}</td><td>{tagDisplay('style',row.tags.style,t)}</td><td>{timestamp(row.duration_sec)}</td>
      <td><button aria-label={t('play')+' '+row.title} onClick={()=>select(row.id,filtered.map(x=>x.id))}><Play size={16}/></button></td>
     </tr>)}</tbody></table></div>
     :<Empty icon={<Music2 size={24}/>} title={t('noData')}>
      {hasFilter&&<button type="button" onClick={()=>{setKeyword('');setFavorites(false);setFilter({})}}>{t('resetDefaults')}</button>}
     </Empty>}
   </>:<Empty icon={<Music2 size={24}/>} title={t('playlistNoTracks')} detail={t('playlistNoTracksDetail')}>
    {auth.can_control&&<button type="button" onClick={()=>importInput.current?.focus()}>{t('addToPlaylist')}</button>}
   </Empty>}
  </section>:<Empty icon={<ListMusic size={24}/>} title={t('playlistEmptyTitle')} detail={t('playlistEmptyDetail')}>
   <button className="primary" disabled={!auth.can_control||!library} onClick={()=>{setName('');setDialog('new')}}>{t('newList')}</button>
  </Empty>}
  {(dialog==='new'||dialog==='rename')&&<Modal title={t(dialog==='new'?'newList':'rename')} onClose={()=>setDialog(null)} t={t}>
   <form className="button-row" onSubmit={e=>{e.preventDefault();void run(async()=>{
    if(dialog==='new'){const result=await api<{playlist:{id:string}}>('/playlists','POST',{expected_revision:library!.revision,name});setId(result.playlist.id)}
    else await api(playlistPath,'PATCH',{expected_revision:featured!.revision,name})
    setDialog(null)
   })}}><input autoFocus value={name} aria-label={t('title')} placeholder={t('title')} onChange={e=>setName(e.target.value)}/><button className="primary" disabled={busy||!name.trim()}>{t('save')}</button></form>
   {error&&<p role="alert">{error}</p>}
  </Modal>}
  {dialog==='tags'&&<Modal title={t('editTags')} onClose={()=>setDialog(null)} t={t}>
   <div className="fields">{axes.map(([key,label])=><label key={key}>{t(label)}{key==='vocalist'?<input value={tags[key]||''} onChange={e=>setTags({...tags,[key]:e.target.value})}/>:
    <select value={tags[key]||''} onChange={e=>setTags({...tags,[key]:e.target.value})}><option value="">—</option>{(key==='language'?languages:styles).map(v=><option key={v} value={v}>{tagDisplay(key,v,t)}</option>)}</select>}</label>)}</div>
   <div className="button-row"><button className="primary" disabled={busy} onClick={()=>void run(async()=>{await editTracks(selected,{tags});setDialog(null)})}>{t('save')}</button>
   <button disabled={busy} onClick={()=>void run(async()=>{await api(playlistPath+'/tags','PATCH',{expected_revision:featured!.tag_revision,track_ids:selected,tags});setDialog(null)})}>{t('globalTags')}</button></div>
   {error&&<p role="alert">{error}</p>}
  </Modal>}
 </main>
}
