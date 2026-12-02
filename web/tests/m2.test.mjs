import { strict as assert } from 'node:assert'
import { test } from 'node:test'
import { correlate, lightQuality, validTileVolume } from '../src/wallModel.ts'
import { player } from '../src/media.ts'
import { playbackNext } from '../src/playbackOrder.ts'

test('four active tiles use low bandwidth with safe muted defaults',()=>{
 assert.equal(lightQuality(3,undefined),10000)
 assert.equal(lightQuality(4,undefined),150)
 assert.equal(lightQuality(9,undefined),150)
 assert.equal(lightQuality(9,400),400)
 for(const invalid of [null,undefined,NaN,Infinity,-1,1.5,'1'])assert.equal(validTileVolume(invalid),0)
})

test('luma lag identifies the leading stream and rejects unrelated or static samples',()=>{
 const frame=(n,seed)=>{
  let state=(312382*n+seed)|0
  return Float32Array.from({length:32*18},()=>{state=(Math.imul(state,1664525)+1013904223)|0;return state>>>24})
 }
 const a=Array.from({length:90},(_,i)=>frame(i,19))
 const b=Array.from({length:90},(_,i)=>frame(i-7,19))
 const result=correlate(a,b)
 assert.ok(result)
 assert.equal(result.lag,1.4)
 assert.equal(correlate(b,a)?.lag,-1.4)
 assert.ok(result.confidence>.8)
 assert.equal(correlate(a,Array.from({length:90},(_,i)=>frame(i,888))),undefined)
 assert.equal(correlate(Array(90).fill(a[0]),b),undefined)
})

test('minimized tiles release their source and old cleanup cannot stop a replacement',async()=>{
 class Video extends EventTarget {
  controls = true
  duration = 10
  readyState = 0
  currentTime = 0
  paused = true
  muted = false
  src = ''
  play(){ this.paused=false;return Promise.resolve() }
  pause(){ this.paused=true }
  load(){}
  removeAttribute(){this.src=''}
 }
 globalThis.window=globalThis
 const plan={transport:'http',seek_model:'range',fallbacks:[],media_handle:'/fixture.mp4'}
 const inputs=(load)=>({load,offset:0,volume:.5,muted:true,rate:1,onSuppressed:()=>{},onFailure:()=>{},onPlan:()=>{}})
 const first=new Video()
 let stale
 const remove=player.attach(first,inputs(signal=>{stale=signal;return Promise.resolve(plan)}),'one')
 await new Promise(resolve=>setImmediate(resolve))
 assert.equal(first.src,'/fixture.mp4')
 first.dispatchEvent(new Event('canplay'))
 await Promise.resolve()
 assert.equal(first.paused,false)

 const keep=new Video()
 const stopKeep=player.attach(keep,inputs(()=>Promise.resolve(plan)),'two')
 await new Promise(resolve=>setImmediate(resolve))
 remove()
 assert.equal(stale.aborted,true)
 assert.equal(first.src,'')
 assert.equal(first.paused,true)
 assert.equal(keep.src,'/fixture.mp4')

 const restored=new Video()
 const closeRestored=player.attach(restored,inputs(()=>Promise.resolve(plan)),'one')
 await new Promise(resolve=>setImmediate(resolve))
 remove()
 assert.equal(restored.src,'/fixture.mp4')
 player.solo('two')
 assert.equal(restored.muted,true)
 assert.equal(keep.muted,false)
 const primary=new Video()
 const stop=player.attach(primary,inputs(()=>Promise.resolve(plan)))
 await new Promise(resolve=>setImmediate(resolve))
 assert.equal(keep.src,'')
 assert.equal(restored.src,'')
 assert.equal(primary.src,'/fixture.mp4')
 stopKeep();closeRestored();stop()
})

test('shared loop overrides and the non-repeating playlist walk',()=>{
 assert.equal(playbackNext(3,1,'single',false),1)
 assert.equal(playbackNext(3,1,'off',false),-1)
 assert.equal(playbackNext(3,2,'off',true),-1)
 assert.equal(playbackNext(3,2,'list',true),0)
 assert.equal(playbackNext(3,0,'off',true,-1,false,true),-1)
 assert.equal(playbackNext(3,1,'random',true,1,true,true),2)
})
