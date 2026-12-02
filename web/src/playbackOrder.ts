export type Loop='off'|'single'|'list'|'random'

// Both workbenches use the same advancement rules. A pre-shuffled playlist
// supplies its own order so Random never repeats within that pass.
export function playbackNext(size:number,index:number,loop:Loop,auto:boolean,direction=1,ended=true,shuffled=false):number{
 if(size<=0)return -1
 if(ended&&loop==='single')return index
 if(ended&&!auto)return -1
 if(loop==='random'&&!shuffled&&direction>0){
  if(size===1)return 0
  if(index<0)return Math.floor(Math.random()*size)
  return (index+1+Math.floor(Math.random()*(size-1)))%size
 }
 const next=index+direction
 if(next>=0&&next<size)return next
 if(loop==='list')return direction>0?0:size-1
 return -1
}
