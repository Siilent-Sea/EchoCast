import {useEffect,useMemo,useState} from 'react'
import {ChartNoAxesCombined} from 'lucide-react'
import {APIError,api,query} from './api'
import {Avatar,Empty,errorText} from './ui'
import {timestamp,type Channel,type Status} from './types'
import type {T} from './i18n'
type Entry={id:string;streamer_uid:string;streamer_name:string;kind:string;text:string;at:string;yuan:number;avatar:string}
type Archive={entries:Entry[];scanned_pages:number;scanned_rows:number;provider_total:number;complete:boolean;exhausted?:boolean;partial:boolean;scope:string}
type Broadcast={id:string;title:string;start_at:string;duration_sec?:number}
type Followers={entries:{date:string;followers:number}[]}
const zone='Asia/Shanghai'
const hour=new Intl.DateTimeFormat('en-GB',{timeZone:zone,hour:'numeric',hourCycle:'h23'})
const monthDay=new Intl.DateTimeFormat('sv-SE',{timeZone:zone,year:'numeric',month:'2-digit',day:'2-digit'})
const colors=['#53ddc2','#f7aa6b','#a4b8ff','#dc9dec','#b2cc70','#e37985']
const weekdays=['日','一','二','三','四','五','六']
function isAbortError(e:unknown){
 return e instanceof DOMException&&e.name==='AbortError'||e instanceof Error&&e.name==='AbortError'
}
function archiveErrorText(e:unknown,t:T){
 if(e instanceof APIError&&e.code==='archive_unavailable'){
  const hant=t('unavailable')==='無法使用'
  return hant
   ?'第三方公開直播檔案服務暫時無法連線，請稍後重試（不影響粉絲趨勢與本機功能）。'
   :'第三方公开直播档案服务暂时不可达，请稍后重试（不影响粉丝趋势与本地功能）。'
 }
 return errorText(e,t)
}
function fold(entries:Entry[]){
 const kinds=new Map<string,number>()
 const leaders=new Map<string,{uid:string;name:string;avatar:string;amount:number;chat:number}>()
 const words=new Map<string,number>()
 const hours=Array.from({length:24},()=>0)
 let spending=0, messages=0
 const segmenter=new Intl.Segmenter('zh',{granularity:'word'})
 for(const row of entries){
  const key=row.kind||'—'
  kinds.set(key,(kinds.get(key)||0)+1)
  const date=new Date(row.at)
  if(Number.isFinite(date.getTime()))hours[Number(hour.format(date))]++
  const current=leaders.get(row.streamer_uid)||{uid:row.streamer_uid,name:row.streamer_name||row.streamer_uid,avatar:row.avatar,amount:0,chat:0}
  const chat=/danmaku|danmu|chat|弹幕|彈幕/i.test(key)&&!/super/i.test(key)
  if(chat){
   current.chat++;messages++
   for(const term of segmenter.segment(row.text)){
    const word=term.segment.toLowerCase()
    if(term.isWordLike&&word.length>=2&&word.length<=16&&!/^\d+$/.test(word))words.set(word,(words.get(word)||0)+1)
   }
  }
  current.amount+=row.yuan;spending+=row.yuan
  leaders.set(row.streamer_uid,current)
 }
 const values=[...leaders.values()]
 return {
  kinds:[...kinds].sort((a,b)=>b[1]-a[1]),hours,spending,messages,
  money:values.filter(v=>v.amount>0).sort((a,b)=>b.amount-a.amount).slice(0,12),
  mostChat:values.filter(v=>v.chat>0).sort((a,b)=>b.chat-a.chat).slice(0,12),
  words:[...words].filter(v=>v[1]>1).sort((a,b)=>b[1]-a[1]).slice(0,28),
 }
}
function ArchiveView({channels,auth,t,onAccount}:{channels:Channel[];auth:Status;t:T;onAccount?:()=>void}){
 const [scope,setScope]=useState('')
 const [page,setPage]=useState(1)
 const [history,setHistory]=useState<number[]>([])
 const [data,setData]=useState<Archive>()
 const [error,setError]=useState('')
 const [search,setSearch]=useState('')
 const [kind,setKind]=useState('')
 const [cards,setCards]=useState(false)
 const [busy,setBusy]=useState(false)
 const [refresh,setRefresh]=useState(0)
 useEffect(()=>{
  setData(undefined);setError('')
  if(!auth.owner||!auth.logged_in)return
  const ctl=new AbortController()
  setBusy(true)
  void api<Archive>('/analytics/viewer/archive'+query({streamer:scope,page}),'GET',undefined,ctl.signal)
   .then(result=>{if(!ctl.signal.aborted)setData(result)}).catch(e=>{if(!ctl.signal.aborted&&!isAbortError(e))setError(archiveErrorText(e,t))})
   .finally(()=>{if(!ctl.signal.aborted)setBusy(false)})
  return()=>ctl.abort()
 },[scope,page,auth.account_gen,auth.logged_in,auth.owner,refresh])
 const summary=useMemo(()=>fold(data?.entries||[]),[data])
 const filtered=data?.entries.filter(v=>(!kind||v.kind===kind)&&(!search||(v.text+' '+v.streamer_name).toLowerCase().includes(search.toLowerCase())))||[]
 let percent=0
 const donut=summary.kinds.map(([_,n],i)=>{
  const start=percent
  percent+=n/(data?.entries.length||1)*100
  return colors[i%colors.length]+' '+start+'% '+percent+'%'
 }).join(',')
 const money=(v:number)=>'¥'+v.toLocaleString(undefined,{maximumFractionDigits:2})
 const filterByLeader=(uid:string,name:string)=>{
  if(channels.some(c=>c.uid===uid)){setScope(uid);setPage(1);setHistory([]);setKind('');return}
  setSearch(name)
 }
 if(!auth.owner)return <Empty icon={<ChartNoAxesCombined size={24}/>} title={t('denied')} detail={t('lanLoginRequired')}/>
 if(!auth.logged_in)return <Empty icon={<ChartNoAxesCombined size={24}/>} title={t('loginRequired')}>
  {onAccount&&<button className="primary" onClick={onAccount}>{t('qr')}</button>}
 </Empty>
 return <>
  <div className="button-row"><select aria-label={t('streamerCol')} value={scope} onChange={e=>{setScope(e.target.value);setPage(1);setHistory([]);setKind('')}}>
   <option value="">{t('all')}</option>{channels.map(c=><option value={c.uid} key={c.uid}>{c.alias}</option>)}</select>
   <button disabled={busy} onClick={()=>setRefresh(v=>v+1)}>{t('refreshData')}</button>
  </div>
  {busy&&<p role="status">{t('check')}</p>}
  {error&&(!data?<Empty icon={<ChartNoAxesCombined size={24}/>} title={t('unavailable')} detail={error}>
   <button type="button" className="primary" disabled={busy} onClick={()=>setRefresh(v=>v+1)}>{t('retry')}</button>
  </Empty>:<div className="notice" role="alert"><span>{error}</span><button type="button" disabled={busy} onClick={()=>setRefresh(v=>v+1)}>{t('retry')}</button></div>)}
  {data&&<>
   <div className="stats-row"><div><small>{t('coverage')}</small><strong>{data.scanned_rows} / {data.provider_total||'—'}</strong><small>{page}–{page+Math.max(0,data.scanned_pages-1)} · {data.partial?t('scanPartial'):t('scanFull')}</small></div>
    <div><small>{t('chat')}</small><strong>{summary.messages}</strong></div><div><small>{t('spending')}</small><strong>{money(summary.spending)}</strong></div>
    <div><small>{t('streamerCol')}</small><strong>{scope?channels.find(c=>c.uid===scope)?.alias||scope:t('all')}</strong></div>
   </div>
   <div className="insights-grid">
    <section className="surface"><h2>{t('spending')}</h2>{summary.money.map((v,i)=><button type="button" className="profile-row ranking ghost" key={v.uid||i} onClick={()=>filterByLeader(v.uid,v.name)}><Avatar name={v.name} url={v.avatar} size={26}/><strong>{v.name}</strong><span>{money(v.amount)}</span></button>)}
     {!summary.money.length&&<p className="subtle">{t('noData')}</p>}</section>
    <section className="surface"><h2>{t('chatRanking')}</h2>{summary.mostChat.map((v,i)=><button type="button" className="profile-row ranking ghost" key={v.uid||i} onClick={()=>filterByLeader(v.uid,v.name)}><Avatar name={v.name} url={v.avatar} size={26}/><strong>{v.name}</strong><span>{v.chat}</span></button>)}
     {!summary.mostChat.length&&<p className="subtle">{t('noData')}</p>}</section>
    <section className="surface"><h2>{t('interaction')}</h2>{summary.kinds.length?<div className="donut-card"><div className="interaction-donut" role="img" aria-label={summary.kinds.map(v=>v.join(' ')).join(', ')} style={{background:donut?'conic-gradient('+donut+')':undefined}}/>
     <div className="stack">{summary.kinds.map(([k,n],i)=><div className="button-row" key={k}><i className="channel-dot" style={{background:colors[i%colors.length]}}/>{k} {n}</div>)}</div></div>:<p className="subtle">{t('noData')}</p>}
    </section>
    <section className="surface"><h2>{t('hourlyTitle')}</h2><div className="hour-chart">{summary.hours.map((n,i)=><div key={i} title={i+':00 · '+n}>
     <span style={{height:(n/Math.max(1,...summary.hours)*100)+'%'}}/><small>{i%4===0?i:''}</small></div>)}</div></section>
    <section className="surface word-chart"><h2>{t('wordCloud')}</h2>{summary.words.length?<div className="chip-row">{summary.words.map(([w,n])=><button key={w} style={{fontSize:Math.min(2,.8+Math.log(n)*.28)+'rem'}} onClick={()=>setSearch(w)}>{w}</button>)}</div>:<p className="subtle">{t('noData')}</p>}</section>
   </div>
   <section className="surface">
    <div className="button-row"><input aria-label={t('search')} placeholder={t('search')} value={search} onChange={e=>setSearch(e.target.value)}/><select aria-label={t('category')} value={kind} onChange={e=>setKind(e.target.value)}><option value="">{t('all')}</option>{summary.kinds.map(([k])=><option key={k}>{k}</option>)}</select>
     <button aria-pressed={cards} onClick={()=>setCards(v=>!v)}>{t(cards?'list':'grid')}</button></div>
    {cards?<div className="social-grid">{filtered.map((e,i)=><article className="event-row" key={e.id||i}><strong>{e.streamer_name}</strong><span>{money(e.yuan)}</span><p>{e.text}</p><time>{new Date(e.at).toLocaleString()}</time></article>)}</div>:
     <div className="table-scroll"><table><thead><tr><th>{t('timeCol')}</th><th>{t('streamerCol')}</th><th>{t('category')}</th><th>{t('chat')}</th><th>¥</th></tr></thead>
     <tbody>{filtered.map((e,i)=><tr key={e.id||i}><td>{new Date(e.at).toLocaleString()}</td><td>{e.streamer_name}</td><td>{e.kind}</td><td>{e.text}</td><td>{money(e.yuan)}</td></tr>)}</tbody></table></div>}
    {!filtered.length&&<p className="subtle">{t('noData')}</p>}
    <div className="button-row"><button disabled={busy||page<=1} onClick={()=>{
     if(history.length){setPage(history[history.length-1]);setHistory(h=>h.slice(0,-1))}
     else setPage(p=>Math.max(1,p-(scope?5:1)))
    }}>{t('previous')}</button><span>{page}</span>
     <button disabled={busy||data.complete||Boolean(data.exhausted)||data.scanned_pages===0||data.provider_total>0&&(page+data.scanned_pages-1)*50>=data.provider_total} onClick={()=>{
      setHistory(h=>[...h,page])
      setPage(p=>p+Math.max(1,data.scanned_pages))
     }}>{t('next')}</button></div>
   </section>
  </>}
 </>
}
function CalendarView({channel,t,onAddChannel}:{channel?:Channel;t:T;onAddChannel?:()=>void}){
 const [rows,setRows]=useState<Broadcast[]>([])
 const [points,setPoints]=useState<Followers['entries']>([])
 const [date,setDate]=useState(()=>monthDay.format(new Date()).slice(0,7))
 const [day,setDay]=useState('')
 const [error,setError]=useState('')
 const [loading,setLoading]=useState(false)
 const [refresh,setRefresh]=useState(0)
 useEffect(()=>{
  setRows([]);setPoints([]);setDay('');setError('')
  if(!channel)return
  const ctl=new AbortController()
  const base='/analytics/streamer/'+channel.uid
  setLoading(true)
  void Promise.all([
   api<Broadcast[]>(base+'/calendar','GET',undefined,ctl.signal).then(v=>{if(!ctl.signal.aborted)setRows(v)}).catch(e=>{if(!ctl.signal.aborted&&!isAbortError(e))setError(archiveErrorText(e,t))}),
   api<Followers>(base+'/followers','GET',undefined,ctl.signal).then(v=>{if(!ctl.signal.aborted)setPoints(v.entries||[])}).catch(e=>{if(!ctl.signal.aborted&&!isAbortError(e))setError(errorText(e,t))}),
  ]).finally(()=>{if(!ctl.signal.aborted)setLoading(false)})
  return()=>ctl.abort()
 },[channel?.uid,refresh])
 if(!channel)return <Empty icon={<ChartNoAxesCombined size={24}/>} title={t('onboarding')}>
  {onAddChannel&&<button className="primary" onClick={onAddChannel}>{t('add')}</button>}
 </Empty>
 const [year,month]=date.split('-').map(Number)
 const dates=Number.isFinite(year)&&month>=1&&month<=12?new Date(Date.UTC(year,month,0)).getUTCDate():0
 const starts=new Date(Date.UTC(year,month-1,1)).getUTCDay()
 const byDate=new Map<string,Broadcast[]>()
 for(const row of rows){const key=monthDay.format(new Date(row.start_at));byDate.set(key,[...(byDate.get(key)||[]),row])}
 const lo=Math.min(...points.map(p=>p.followers)),hi=Math.max(...points.map(p=>p.followers))
 const graph=points.map((p,i)=>(i/Math.max(1,points.length-1)*560+20)+','+(140-((p.followers-lo)/Math.max(1,hi-lo))*115)).join(' ')
 return <>
  {loading&&<p role="status">{t('check')}</p>}
  {error&&<div className="notice" role="alert"><span>{error}</span><button type="button" disabled={loading} onClick={()=>setRefresh(v=>v+1)}>{t('retry')}</button></div>}
  <section className="surface"><div className="section-title"><h2>{t('broadcastCalendar')} · {channel.alias}</h2><input type="month" value={date} aria-label={t('timeCol')} onChange={e=>{if(e.target.value){setDate(e.target.value);setDay('')}}}/></div>
   <div className="month-weekdays" aria-hidden="true">{weekdays.map(w=><span key={'w'+w}>{w}</span>)}</div>
   <div className="month-grid">
    {Array.from({length:starts},(_,i)=><span key={'skip'+i}/>)}{Array.from({length:dates},(_,i)=>{
    const key=date+'-'+String(i+1).padStart(2,'0'),count=byDate.get(key)?.length||0
    return <button className={key===day?'selected':''} key={key} onClick={()=>setDay(key)}>{i+1}{count>0&&<small>{count}</small>}</button>
   })}</div>
   {day&&<div className="stack"><h3>{day}</h3>{(byDate.get(day)||[]).map((r,i)=><div className="event-row" key={r.id||i}><strong>{r.title}</strong>
    <time>{new Date(r.start_at).toLocaleTimeString(undefined,{timeZone:zone})}</time><small>{r.duration_sec?timestamp(r.duration_sec):'—'}</small></div>)}
    {!byDate.get(day)?.length&&<p className="subtle">{t('noData')}</p>}</div>}
  </section>
  <section className="surface"><h2>{t('followers')}</h2>{points.length
   ?<><div className="section-title"><small>{points[0].date}</small><strong>{points.at(-1)?.followers.toLocaleString()}</strong><small>{points.at(-1)?.date}</small></div>
    <svg viewBox="0 0 600 155" className="follower-chart" role="img" aria-label={t('followers')}><polyline fill="none" stroke="currentColor" strokeWidth="3" points={graph}/>{points.length===1&&<circle cx="20" cy="140" r="5" fill="currentColor"/>}</svg></>
   :<p className="subtle">{loading?t('check'):t('noData')}</p>}</section>
 </>
}
export function Insights({channel,channels,auth,t,onAccount,onAddChannel}:{channel?:Channel;channels:Channel[];auth:Status;t:T;onAccount?:()=>void;onAddChannel?:()=>void}){
 const [tab,setTab]=useState<'viewerArchive'|'streamerInsights'>(auth.owner?'viewerArchive':'streamerInsights')
 return <main className="workbench"><header className="workspace-head"><h1><ChartNoAxesCombined size={25}/>{t('insights')}</h1><div className="segmented">
  {(['viewerArchive','streamerInsights'] as const).map(v=><button className={v===tab?'selected':''} key={v} onClick={()=>setTab(v)}>{t(v)}</button>)}</div></header>
  <p className="subtle">{t('insightsNote')}</p>
  {tab==='viewerArchive'?<ArchiveView channels={channels} auth={auth} t={t} onAccount={onAccount}/>:<CalendarView channel={channel} t={t} onAddChannel={onAddChannel}/>}
 </main>
}
