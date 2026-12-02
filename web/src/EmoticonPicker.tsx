import {useId,useState} from 'react'
import type {T} from './i18n'
import type {Emoji} from './types'
import {Modal} from './ui'

export function EmoticonPicker({items,disabled,error,t,close,send}:{
 items:Emoji[];disabled:boolean;error?:string;t:T;close:()=>void;send:(key:string)=>void
}){
 const [selected,setSelected]=useState(0)
 const id=useId()
 const packages=new Map<number|string,Emoji[]>()
 for(const item of items){
  const key=item.pkg_id||item.pkg_name||''
  const group=packages.get(key)
  if(group)group.push(item)
  else packages.set(key,[item])
 }
 const groups=Array.from(packages)
 const active=Math.min(selected,Math.max(0,groups.length-1))
 return <Modal title={t('emoji')} onClose={close} t={t}>
  {groups.length>0?<><div className="segmented emoticon-tabs" role="tablist" aria-label={t('emoji')} onKeyDown={event=>{
   const next=event.key==='ArrowRight'?(active+1)%groups.length:event.key==='ArrowLeft'?(active+groups.length-1)%groups.length:
    event.key==='Home'?0:event.key==='End'?groups.length-1:null
   if(next===null)return
   event.preventDefault()
   setSelected(next)
   event.currentTarget.querySelectorAll('button')[next]?.focus()
  }}>
   {groups.map(([key,group],index)=><button key={key} role="tab" id={id+'-tab-'+index} aria-controls={id+'-panel'}
    aria-selected={index===active} tabIndex={index===active?0:-1} className={index===active?'selected':''} onClick={()=>setSelected(index)}>
    {group[0].pkg_name||t('emoji')}
   </button>)}
  </div>
  <div role="tabpanel" id={id+'-panel'} aria-labelledby={id+'-tab-'+active} className="emoji-grid">
   {groups[active][1].map(item=>{
    const label=item.emoji||item.emoticon_unique
    return <button key={item.emoticon_unique} title={label} disabled={disabled||item.perm!==1} onClick={()=>send(item.emoticon_unique)}>
     {item.url&&<img src={item.url} alt="" loading="lazy"/>}
     <small>{label}</small>
     {item.perm!==1&&<span aria-hidden="true">🔒</span>}
    </button>
   })}
  </div></>:<p>{t('noData')}</p>}
  {error&&<p role="alert">{error}</p>}
 </Modal>
}
