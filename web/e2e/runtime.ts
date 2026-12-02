import {test as base,expect,type Page} from '@playwright/test'
import {spawn,execFile,type ChildProcess} from 'node:child_process'
import {createWriteStream} from 'node:fs'
import {mkdtemp,mkdir,readFile,rm,writeFile} from 'node:fs/promises'
import {resolve,join} from 'node:path'
import {promisify} from 'node:util'
import {request} from 'node:http'
import {createInterface} from 'node:readline'

const run=promisify(execFile)
export const root=resolve(import.meta.dirname,'../..')
const scratch=join(root,'.smoke-m3-e2e')
const binary=resolve(root,process.env.ECHOCAST_E2E_BINARY||'dist/echocast')
export const room='81000001'
export const uid='81000101'
export const vod='BVTEST123456_81001234'
const sleep=(ms:number)=>new Promise(resolve=>setTimeout(resolve,ms))
async function eventually<T>(check:()=>Promise<T|false>,ms=15_000):Promise<T>{
 const began=Date.now()
 do{
  const value=await check()
  if(value!==false)return value
  await sleep(65)
 }while(Date.now()-began<ms)
 throw new Error('timed out waiting for EchoCast')
}
function exited(child:ChildProcess):Promise<number|null>{
 return new Promise(resolve=>{
  if(child.exitCode!==null||child.signalCode){resolve(child.exitCode);return}
  child.once('exit',resolve)
 })
}
export type Instance={port:number;pid:number}
export class Runtime{
 constructor(readonly base:string,readonly upstream:string,readonly loopback=false){
  this.env={...process.env,TMPDIR:join(base,'tmp'),TMP:join(base,'tmp'),TEMP:join(base,'tmp'),PYTHONDONTWRITEBYTECODE:'1'}
  this.profile=join(base,'profile')
  this.output=join(base,'recordings')
 }
 child?:ChildProcess
 origin=''
 env:NodeJS.ProcessEnv & {TMPDIR:string}
 profile:string
 output:string
 async boot(){
  await mkdir(this.output,{recursive:true})
  await mkdir(this.env.TMPDIR,{recursive:true})
  await mkdir(this.profile,{recursive:true})
  const log=createWriteStream(join(this.base,'server.log'),{flags:'a'})
  this.child=spawn(binary,['--no-browser','--no-auto-exit','--data-dir',this.profile,'--port','0','--host',this.loopback?'127.0.0.1':'0.0.0.0',
   '--allowed-hosts','fixture.lan','--lan-token','deterministic-fixture-only','--m2-smoke-upstream',this.upstream],{cwd:root,env:this.env,stdio:['ignore','pipe','pipe']})
  this.child.stdout?.pipe(log,{end:false})
  this.child.stderr?.pipe(log,{end:false})
  this.child.on('close',()=>log.end())
  const i=await eventually<Instance>(async()=>{
   if(this.child?.exitCode!==null)throw new Error('EchoCast exited before readiness')
   try{
    const parsed=JSON.parse(await readFile(join(this.profile,'instance.json'),'utf8')) as Instance
    const origin='http://127.0.0.1:'+parsed.port
    if(parsed.pid!==this.child?.pid)return false
    const healthy=await new Promise<boolean>(resolve=>{
      const re=request(origin+'/api/v1/health',{timeout:400},response=>{
       response.resume()
       resolve(response.statusCode===200)
      })
      re.on('timeout',()=>re.destroy())
      re.on('error',()=>resolve(false))
      re.end()
    })
    return healthy?parsed:false
   }catch{return false}
  })
  this.origin='http://127.0.0.1:'+i.port
  return i
 }
 async request<T>(path:string,method='GET',body?:unknown){
  const response=await fetch(this.origin+'/api/v1'+path,{method,headers:body===undefined?undefined:{'Content-Type':'application/json'},body:body===undefined?undefined:JSON.stringify(body)})
  if(!response.ok)throw new Error(method+' '+path.split('?')[0]+': HTTP '+response.status+' '+await response.text())
  return response.status===204?undefined as T:await response.json() as T
 }
 async add(){
  const cfg=await this.request<{revision:number}>('/settings')
  await this.request('/channels','POST',{expected_revision:cfg.revision,uid})
  await eventually(async()=>{
   const schedule=await this.request<{parts:unknown[]}>('/radio/schedule')
   return schedule.parts.length>0||false
  })
 }
 async stop(){
  const child=this.child
  if(!child||child.exitCode!==null)return
  const done=exited(child)
  try{await run(binary,['--stop','--data-dir',this.profile],{cwd:root,env:this.env,timeout:15_000})}
  catch(error){child.kill('SIGTERM');await done;throw error}
  expect(await done).toBe(0)
 }
 async dispose(){
  try{await this.stop()}finally{await rm(this.base,{recursive:true,force:true})}
 }
}
export const test=base.extend<{app:Runtime},{upstream:string}>({
 upstream:[async({},use)=>{
  await mkdir(scratch,{recursive:true})
  const dir=await mkdtemp(join(scratch,'upstream-'))
  const child=spawn('python3',['scripts/e2e_upstream.py',dir],{cwd:root,env:{...process.env,PYTHONDONTWRITEBYTECODE:'1'},stdio:['ignore','pipe','pipe']})
  let message=''
  child.stderr.on('data',data=>{message=(message+String(data)).slice(-5000)})
  const stdout=createInterface({input:child.stdout})
  const address=await Promise.race([
   new Promise<string>((resolve,reject)=>{
    stdout.once('line',resolve)
    child.once('exit',()=>reject(new Error('fixture failed: '+message)))
   }),
   sleep(30_000).then(()=>{throw new Error('fixture endpoint not ready')}),
  ])
  try{await use(address)}finally{
   child.kill('SIGTERM');await exited(child)
   stdout.close()
   await rm(dir,{recursive:true,force:true})
  }
 },{scope:'worker'}],
 app:async({upstream},use,testInfo)=>{
  await mkdir(scratch,{recursive:true})
  const dir=await mkdtemp(join(scratch,testInfo.project.name+'-'))
  const app=new Runtime(dir,upstream,testInfo.project.name==='mobile-chromium')
  try{await app.boot();await use(app)}finally{
   if(testInfo.status!==testInfo.expectedStatus){
    const file=await readFile(join(dir,'server.log')).catch(()=>Buffer.from(''))
    await writeFile(testInfo.outputPath('server.log'),file).catch(()=>{})
   }
   await app.dispose()
  }
 },
})
export async function openWorkspace(page:Page,name:string){
 const navigation=page.getByRole('navigation',{name:'EchoCast',exact:true})
 await expect(navigation).toBeVisible()
 const target=navigation.getByRole('button',{name,exact:true})
 if(!await target.isVisible())await navigation.getByRole('button',{name:'更多',exact:true}).click()
 await target.click()
}
export {expect}
