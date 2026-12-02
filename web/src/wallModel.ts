export const lightQuality = (active:number,override:number|undefined) => override|| (active>=4?150:10000)
export function validTileVolume(value:unknown){
 return typeof value==='number'&&Number.isFinite(value)&&value>=0&&value<=1?value:0
}
export interface Correlation {lag:number;score:number;confidence:number}
const fps=5

function compare(a:Float32Array,b:Float32Array):number {
 let as=0,bs=0,aa=0,bb=0,ab=0
 for(let i=0;i<a.length;i++){const x=a[i],y=b[i];as+=x;bs+=y;aa+=x*x;bb+=y*y;ab+=x*y}
 const n=a.length
 const scale=Math.sqrt((aa-as*as/n)*(bb-bs*bs/n))
 return scale>0.01?(ab-as*bs/n)/scale:0
}
function change(a:Float32Array,b:Float32Array){
 let delta=0
 for(let i=0;i<a.length;i++)delta+=Math.abs(a[i]-b[i])
 return delta/a.length
}
export function correlate(a:(Float32Array|null)[],b:(Float32Array|null)[]):Correlation|undefined {
 const span=Math.min(a.length,b.length)
 if(span<20)return
 let activity=0
 for(let i=1;i<span;i++){const first=a[i-1],second=a[i];if(first&&second)activity+=change(first,second)}
 if(activity/span<1.6)return
 const values:{lag:number;score:number}[]=[]
 const maxLag=Math.min(40,span-16)
 for(let shift=-maxLag;shift<=maxLag;shift++){
  let score=0,points=0
  for(let i=Math.max(0,-shift);i<Math.min(span,span-shift);i++){
   const frame=a[i],other=b[i+shift]
   if(!frame||!other)continue
   score+=compare(frame,other)
   points++
  }
  if(points>=16)values.push({lag:shift/fps,score:score/points})
 }
 values.sort((x,y)=>y.score-x.score||Math.abs(x.lag)-Math.abs(y.lag))
 const best=values[0]
 if(!best)return
 const baseline=values.find(v=>Math.abs(v.lag-best.lag)>=.6)?.score??0
 const separation=best.score-baseline
 if(best.score<.65||separation<.035)return
 return {...best,confidence:Math.min(1,.5*best.score+4*separation)}
}
