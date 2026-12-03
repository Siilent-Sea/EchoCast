import {useEffect,useId,useLayoutEffect,useRef,useState} from 'react'
import {Activity,CalendarDays,ChartNoAxesCombined,ChevronDown,CircleHelp,HardDrive,LayoutGrid,ListMusic,MessageSquare,Radio,Settings,Waves} from 'lucide-react'
import type {T} from './i18n'
import type {View} from './types'

const icons={radio:Waves,live:Radio,epg:CalendarDays,settings:Settings,about:CircleHelp,playlist:ListMusic,wall:LayoutGrid,dashboard:MessageSquare,recorder:HardDrive,social:Activity,insights:ChartNoAxesCombined}

export function WorkspaceNav({views,screen,navigate,t}:{views:readonly View[];screen:View|'onboarding';navigate:(view:View)=>void;t:T}){
 const [fit,setFit]=useState(0)
 const [open,setOpen]=useState(false)
 const nav=useRef<HTMLElement>(null)
 const measure=useRef<HTMLDivElement>(null)
 const trigger=useRef<HTMLButtonElement>(null)
 const id=useId()
 const signature=views.join(',')
 const screenIndex=views.indexOf(screen as View)
 useLayoutEffect(()=>{
  const row=nav.current
  const rack=measure.current
  if(!row||!rack)return
  const resize=()=>{
   const widths=Array.from(rack.children,item=>item.getBoundingClientRect().width)
   const activeTrigger=screenIndex>=0?widths.pop()||0:0
   const moreTrigger=widths.pop()||0
   const gap=parseFloat(getComputedStyle(row).columnGap)||0
   const width=row.clientWidth
   const total=widths.reduce((sum,item)=>sum+item,0)+Math.max(0,widths.length-1)*gap
   if(total<=width){setFit(widths.length);setOpen(false);return}
   const fitWith=(triggerWidth:number)=>{
    let used=triggerWidth
    let count=0
    for(const item of widths){
     used+=item+gap
     if(used>width)break
     count++
    }
    return count
   }
   const count=fitWith(moreTrigger)
   setFit(screenIndex>=0&&screenIndex>=count?fitWith(activeTrigger):count)
  }
  resize()
  const watch=new ResizeObserver(resize)
  watch.observe(row);watch.observe(rack)
  return()=>watch.disconnect()
 },[signature,screenIndex])
 useEffect(()=>{
  if(!open)return
  const close=(event:PointerEvent)=>{
   if(event.target instanceof Node&&!nav.current?.contains(event.target))setOpen(false)
  }
  window.addEventListener('pointerdown',close)
  return()=>window.removeEventListener('pointerdown',close)
 },[open])
 const visible=views.slice(0,fit)
 const hidden=views.slice(fit)
 const active=hidden.find(view=>view===screen)
 const text=(view:View)=>{
  const Icon=icons[view]
  return <><Icon size={17} aria-hidden="true"/>{t(view)}</>
 }
 const button=(view:View,inOverflow=false)=><button type="button" key={view} className={'nav-control '+(screen===view?'current':'')}
  aria-current={screen===view?'page':undefined} onClick={()=>{
   if(inOverflow)trigger.current?.focus()
   setOpen(false);navigate(view)
  }}>{text(view)}</button>
 return <nav ref={nav} className="tabs" aria-label="EchoCast" onKeyDown={event=>{
  if(open&&event.key==='Escape'){event.preventDefault();event.stopPropagation();setOpen(false);trigger.current?.focus()}
 }}>
  <div className="nav-measure" ref={measure} aria-hidden="true" inert>
   {views.map(view=><span className="nav-control" key={view}>{text(view)}</span>)}
   <span className="nav-control">{t('moreViews')}<ChevronDown size={15}/></span>
   {screenIndex>=0&&<span className="nav-control">{text(views[screenIndex])}<ChevronDown size={15}/></span>}
  </div>
  {visible.map(view=>button(view))}
  {hidden.length>0&&<div className="nav-overflow">
   <button type="button" ref={trigger} className={'nav-control nav-overflow-trigger '+(active?'current':'')} aria-label={t('moreViews')} aria-expanded={open} aria-controls={id}
    title={active?t(active):undefined} aria-description={active?t(active):undefined} onClick={()=>setOpen(value=>!value)}>
    {active?text(active):t('moreViews')}<ChevronDown size={15} aria-hidden="true"/>
   </button>
   <div className="nav-overflow-panel" id={id} hidden={!open}>{hidden.map(view=>button(view,true))}</div>
  </div>}
 </nav>
}
