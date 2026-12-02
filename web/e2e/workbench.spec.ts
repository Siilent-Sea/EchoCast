import type {Page} from '@playwright/test'
import {request} from 'node:http'
import {test,expect,room,uid,vod} from './runtime'
const addRoom=async(page:Page,id:string)=>{
 const input=page.getByRole('textbox',{name:'直播房间',exact:true})
 await input.fill(id)
 await page.locator('.discovery form').getByRole('button',{name:'添加房间'}).click()
 await expect(page.locator('[data-room="'+id+'"]')).toHaveCount(1)
}
const decoded=async(page:Page,selector='.player video')=>{
 await expect.poll(()=>page.locator(selector).first().evaluate((element)=>{
  const v=element as HTMLVideoElement
  return v.readyState>=2&&v.videoWidth>0&&v.getVideoPlaybackQuality().totalVideoFrames>0
 }).catch(()=>false),{timeout:30_000}).toBe(true)
}
test('onboarding, pre-paint light/dark, avatar contrast, locale and one capability request',async({app,page})=>{
 let capabilities=0
 page.on('request',req=>{if(req.url().endsWith('/api/v1/capabilities'))capabilities++})
 await page.addInitScript(()=>{
  const prefix='echocast-theme'
  if(location.search.includes('light'))localStorage.setItem(prefix,'light')
  else localStorage.removeItem(prefix)
  const first=()=>requestAnimationFrame(()=>{
   const style=getComputedStyle(document.documentElement)
   ;(window as any).firstTheme={theme:document.documentElement.dataset.theme,background:style.backgroundColor}
  })
  if(document.documentElement)first()
  else new MutationObserver((_,o)=>{if(document.documentElement){o.disconnect();first()}}).observe(document,{childList:true})
 })
 await page.goto(app.origin)
 await expect(page.getByRole('heading',{name:/把喜欢的创作者/})).toBeVisible()
 await expect.poll(()=>page.evaluate(()=>(window as any).firstTheme)).toEqual({theme:'dark',background:'rgb(18, 23, 33)'})
 expect(capabilities).toBe(1)
 await page.getByRole('button',{name:'添加创作者',exact:true}).first().click()
 const dialog=page.getByRole('dialog')
 await expect(dialog.locator('.segmented')).toHaveCount(0)
 await dialog.getByRole('textbox').fill('https://space.bilibili.com/'+uid)
 const probed=page.waitForResponse(r=>r.url().endsWith('/channels/probe')&&r.status()===200)
 await dialog.getByRole('button',{name:'查找创作者'}).click()
 const result=await (await probed).json()
 const color=(hex:string)=>{
  const c=hex.slice(1).match(/../g)!.map(x=>parseInt(x,16)/255).map(v=>v<=.04045?v/12.92:((v+.055)/1.055)**2.4)
  return .2126*c[0]+.7152*c[1]+.0722*c[2]
 }
 expect(result.options[0].palette.length).toBeGreaterThanOrEqual(2)
 for(const swatch of result.options[0].palette){
  expect((color(swatch.dark)+.05)/(color('#202833')+.05)).toBeGreaterThanOrEqual(4.5)
  expect((color('#eae5da')+.05)/(color(swatch.light)+.05)).toBeGreaterThanOrEqual(4.5)
 }
 await dialog.getByRole('button',{name:'添加创作者'}).click()
 await expect(dialog).toHaveCount(0)
 await page.goto(app.origin+'/?light=1#radio')
 await expect(page.locator('.radio-workbench')).toBeVisible()
 await expect.poll(()=>page.evaluate(()=>(window as any).firstTheme)).toEqual({theme:'light',background:'rgb(245, 240, 231)'})
 await page.getByRole('button',{name:'切换简繁'}).first().click()
 await expect(page.locator('html')).toHaveAttribute('lang','zh-Hant')
 await expect(page).toHaveTitle(/Echo Fixture - 錄播電台/)
})

test('decoded radio, handles, refresh banner, scrubbing, theater, four signals and undo',async({app,page})=>{
 await app.add()
 await page.addInitScript(()=>{
  const descriptor=Object.getOwnPropertyDescriptor(XMLHttpRequest.prototype,'responseText')
  if(descriptor?.get)Object.defineProperty(XMLHttpRequest.prototype,'responseText',{
   ...descriptor,get:function(){
    if(this.responseType==='arraybuffer')(window as any).binaryTextReads=((window as any).binaryTextReads||0)+1
    return descriptor.get!.call(this)
   }
  })
 })
 const bad:number[]=[]
 const consoleErrors:string[]=[]
 page.on('response',res=>{if(res.url().includes('/proxy/media/')&&res.status()===403)bad.push(res.status())})
 page.on('pageerror',err=>consoleErrors.push(err.message))
 page.on('console',msg=>{if(msg.type()==='error')consoleErrors.push(msg.text())})
 await page.goto(app.origin+'/#radio')
 await decoded(page)
 const bar=page.locator('.radio-workbench .stage-actions')
 const rect=await bar.boundingBox()
 expect(rect&&rect.y+rect.height).toBeLessThan(900)
 await expect(page.locator('.workspace-head h1')).toHaveCSS('white-space','nowrap')
 const rerender=page.waitForResponse(r=>r.url().includes('/radio/playplan?'))
 await page.reload()
 await rerender
 await decoded(page)
 const launched=page.waitForResponse(r=>r.url().includes('/channels/')&&r.url().endsWith('/refresh')&&r.request().method()==='POST')
 await page.locator('.workspace-head').getByRole('button',{name:'刷新目录'}).click()
 await launched
 await expect(page.locator('.catalog-progress')).toHaveCount(0,{timeout:10_000})
 const progress=page.getByRole('slider',{name:'向前跳转'})
 await progress.hover()
 const point=await progress.boundingBox()
 if(!point)throw new Error('No scrubbing bar')
 const destination=point.x+point.width*.41
 await page.mouse.move(point.x+20,point.y+9);await page.mouse.down()
 await page.mouse.move(destination,point.y+9);await page.mouse.up()
 await expect.poll(()=>page.locator('video').evaluate(v=>(v as HTMLVideoElement).currentTime)).toBeGreaterThan(15)
 await page.keyboard.press('t')
 await expect(page.locator('.workbench.theater .rail-panel')).toHaveCount(2)
 await page.locator('.theater .rail-panel').first().getByRole('button',{name:'关闭'}).click()
 await expect(page.locator('.workbench.theater .rail-panel')).toHaveCount(1)
 await page.keyboard.press('Escape')
 await page.getByRole('button',{name:'标注',exact:true}).click()
 await expect(page.locator('.annotation-content')).toBeVisible()
 await page.locator('.stage-actions').getByRole('button',{name:'标注',exact:true}).focus()
 await page.keyboard.press('m')
 await expect(page.locator('.annotation-content .tag')).not.toHaveCount(0)
 await page.locator('.annotation-content').getByRole('button',{name:'保存',exact:true}).click()
 await page.getByRole('button',{name:'分析静音',exact:true}).click()
 const candidate=page.locator('.candidate').filter({hasText:'静音'}).first()
 await expect(candidate).toBeVisible({timeout:35_000})
 await expect(page.getByRole('img',{name:'弹幕密度时间轴'})).toHaveCount(1)
 await candidate.getByRole('button',{name:'接受'}).click()
 const applied=page.waitForResponse(r=>r.url().includes('/apply?')&&r.status()===200)
 await page.getByRole('button',{name:'应用决定'}).click()
 expect((await (await applied).json()).chapters.length).toBeGreaterThan(0)
 await page.getByRole('button',{name:'撤销',exact:true}).click()
 await expect.poll(async()=> (await app.request<{chapters:unknown[]}>('/annotations/'+vod+'?uid='+uid)).chapters.length).toBe(0)
 expect(bad).toEqual([])
 expect(await page.evaluate(()=> (window as any).binaryTextReads||0)).toBe(0)
 expect(consoleErrors.filter(s=>s.includes('InvalidStateError')||s.includes("responseText"))).toEqual([])
})

test('nine active tiles, HLS, spotlight, resource teardown and zero-overlap audio',async({app,page})=>{
 await app.add()
 await page.addInitScript(()=>{
  const evaluate=()=>{
   const n=[...document.querySelectorAll('video')].filter(v=>!v.paused&&!v.muted&&v.volume>0&&v.readyState>=2).length
   ;(window as any).overlap=Math.max((window as any).overlap||0,n)
  }
  setInterval(evaluate,50)
  for(const e of ['playing','volumechange'])document.addEventListener(e,evaluate,true)
 })
 const providers:string[]=[]
 page.on('response',r=>{if(r.url().includes('/live/playplan?')&&r.ok())providers.push(r.url())})
 await page.goto(app.origin+'/#radio')
 await decoded(page)
 await page.keyboard.press('k')
 await page.locator('.tabs').getByRole('button',{name:'直播间'}).click()
 await decoded(page)
 await page.locator('.tabs').getByRole('button',{name:'多画面'}).click()
 for(let i=0;i<9;i++)await addRoom(page,String(Number(room)+i))
 const tiles=page.locator('.wall-tile')
 await expect(tiles).toHaveCount(9)
 await decoded(page,'[data-room="'+(Number(room)+8)+'"] video')
 await expect.poll(()=>page.locator('.wall-tile video').evaluateAll(v=>v.filter(e=>{
  const video=e as HTMLVideoElement
  return video.readyState>=2&&video.videoWidth>0
 }).length),{timeout:34_000}).toBe(9)
 expect(providers.some(url=>url.includes('qn=150'))).toBe(true)
 const first=tiles.first()
 await first.getByRole('button',{name:'独听',exact:true}).click()
 await first.getByRole('button',{name:'聚焦',exact:true}).click()
 await expect(page.locator('.wall-chat')).toBeVisible()
 await first.getByRole('button',{name:'最小化',exact:true}).click()
 await expect(tiles).toHaveCount(8)
 await page.getByRole('button',{name:'已隐藏 1'}).click()
 await page.getByRole('dialog').getByRole('button',{name:'恢复',exact:true}).click()
 await page.keyboard.press('Escape')
 await expect(tiles).toHaveCount(9)
 await page.getByRole('button',{name:'双流同步',exact:true}).click()
 await expect(page.getByRole('dialog')).toContainText('缓冲余量')
 await expect(page.getByRole('dialog').getByRole('button',{name:'+0.5 s',exact:true})).toHaveCount(2)
 expect(await page.evaluate(()=>(window as any).overlap)).toBeLessThanOrEqual(1)
})

test('recording continues after tab close and replays after authenticated restart',async({app,browser})=>{
 const cfg=await app.request<{revision:number;roots:{id:string}[]}>('/settings')
 const roots=await app.request<typeof cfg>('/settings','PATCH',{expected_revision:cfg.revision,roots:[{path:app.output,permissions:['list','read-media','create-output']}]})
 const current=await app.request<{settings:Record<string,unknown>}>('/recorder/settings')
 const saved=await app.request<{revision:number}>('/recorder/settings','PATCH',{expected_revision:roots.revision,settings:{...current.settings,root_id:roots.roots[0].id}})
 await app.request('/recorder/rooms','POST',{expected_revision:saved.revision,value:'https://live.bilibili.com/'+room,auto:false})
 const tab=await browser.newPage()
 await tab.goto(app.origin)
 await tab.locator('.tabs').getByRole('button',{name:'录制台',exact:true}).click()
 await tab.locator('.record-room').getByRole('button',{name:'开始',exact:true}).click()
 await expect(tab.locator('.record-room')).toContainText('录制中')
 await tab.close()
 await expect.poll(async()=> (await app.request<{rooms:{state:string}[]}>('/recorder/rooms')).rooms[0].state).toBe('recording')
 await new Promise(resolve=>setTimeout(resolve,3500))
 await app.stop()
 await app.boot()
 const files=await app.request<{file_id:string;finalization:string}[]>('/recorder/files')
 expect(files[0].finalization).toBe('graceful_q')
 const response=await fetch(app.origin+'/api/v1/recorder/replay/'+files[0].file_id+'?start=1.8')
 expect(response.status).toBe(200)
 expect(new TextDecoder().decode((await response.arrayBuffer()).slice(0,3))).toBe('FLV')
 expect(Number(response.headers.get('X-EchoCast-Origin-MS'))).toBeLessThanOrEqual(1800)
 const next=await browser.newPage()
 try{
  await next.goto(app.origin)
  await next.locator('.tabs').getByRole('button',{name:'录制台',exact:true}).click()
  await next.getByRole('button',{name:'录制文件',exact:true}).click()
  await next.getByRole('button',{name:'播放',exact:true}).click()
  await decoded(next,'dialog video')
  await expect(next.locator('.replay-chat')).toHaveCount(1)
 }finally{await next.close()}
})

test('keyboard defaults, help focus, IME safety and LAN gates',async({app,page})=>{
 await app.add()
 await page.goto(app.origin+'/#radio')
 const keys=(await app.request<{shortcuts:Record<string,string>}>('/settings')).shortcuts
 expect(Object.keys(keys)).toHaveLength(11)
 await expect(page.locator('.radio-workbench')).toBeVisible()
 await page.evaluate(()=>document.body.dispatchEvent(new KeyboardEvent('keydown',{code:'Digit2',isComposing:true,bubbles:true})))
 expect(page.url()).toContain('#radio')
 await page.keyboard.press('Shift+/')
 await expect(page.getByRole('dialog').locator('dt')).toHaveCount(13)
 await page.keyboard.press('Escape')
 await expect(page.getByRole('dialog')).toHaveCount(0)
 await expect(page.locator('.shortcut-trigger')).toBeFocused()
 await page.keyboard.press('2')
 await expect(page.locator('.live-rail')).toBeVisible()
 const send=page.getByRole('button',{name:'发送',exact:true})
 await expect(send).toBeDisabled()
 const measured=await send.evaluate(e=>{const s=getComputedStyle(e);return [s.color,s.backgroundColor,s.borderTopStyle,s.opacity,e.getBoundingClientRect().height]})
 expect(measured[0]).not.toBe(measured[1])
 expect(measured.slice(2,4)).toEqual(['solid','1'])
 const code=await app.request<{id:string}>('/auth/qr/generate','POST',{})
 await app.request('/auth/qr/poll?id='+code.id)
 const compose=page.getByRole('textbox',{name:'输入弹幕'})
 await expect(compose).toBeEnabled()
 await compose.fill('Echo fixture')
 await expect(send).toBeEnabled()
 for(let i=0;i<2;i++){
  const colors=await send.evaluate(e=>{const s=getComputedStyle(e);return [s.color,s.backgroundColor]})
  const luminance=(rgb:string)=>{
   const values=rgb.match(/\d+/g)!.slice(0,3).map(v=>+v/255).map(v=>v<=.04045?v/12.92:((v+.055)/1.055)**2.4)
   return .2126*values[0]+.7152*values[1]+.0722*values[2]
  }
  const [fg,bg]=colors.map(luminance)
  expect((Math.max(fg,bg)+.05)/(Math.min(fg,bg)+.05)).toBeGreaterThanOrEqual(4.5)
  await page.getByRole('button',{name:'切换主题',exact:true}).first().click()
 }
 const raw=(path:string,method:string,headers:Record<string,string>,body?:string)=>new Promise<{status:number;cookie:string[]}>((resolve,reject)=>{
  const req=request(app.origin+'/api/v1'+path,{method,headers:body?{...headers,'Content-Length':String(Buffer.byteLength(body))}:headers},res=>{
   res.resume()
   resolve({status:res.statusCode||0,cookie:res.headers['set-cookie']||[]})
  })
  req.on('error',reject);req.end(body)
 })
 const headers={Host:'fixture.lan'}
 expect((await raw('/channels','GET',headers)).status).toBe(401)
 const pair=await raw('/auth/lan-unlock','POST',{...headers,Origin:'http://fixture.lan','Content-Type':'application/json'},JSON.stringify({token:'deterministic-fixture-only'}))
 expect(pair.status).toBe(200)
 const cookie=pair.cookie[0].split(';',1)[0]
 expect((await raw('/fs/roots','GET',{...headers,Cookie:cookie})).status).toBe(403)
 expect((await raw('/channels','POST',{Origin:'https://foreign.invalid'})).status).toBe(403)
})


test('playlist playback, EPG, dashboard, dynamics and streamer calendar',async({app,page})=>{
 await app.add()
 await page.goto(app.origin+'/#radio')
 await page.locator('.tabs').getByRole('button',{name:'节目单'}).click()
 await expect(page.getByRole('heading',{name:'节目单',exact:true})).toBeVisible()
 await expect(page.locator('tbody tr').first()).toContainText('远方的回声')
 await page.locator('.tabs').getByRole('button',{name:'歌单',exact:true}).click()
 await page.getByRole('button',{name:'新建歌单'}).click()
 await page.getByRole('dialog').getByRole('textbox').fill('Echo test queue')
 await page.getByRole('dialog').getByRole('button',{name:'保存',exact:true}).click()
 await page.getByRole('textbox',{name:'导入视频、系列、合集或收藏夹'}).fill('https://space.bilibili.com/'+uid+'/favlist?fid=1')
 await page.getByRole('button',{name:'导入视频、系列、合集或收藏夹',exact:true}).click()
 const row=page.locator('tbody tr').first()
 await expect(row).toContainText('Echo Fixture Song')
 await row.getByText('Echo Fixture Song').click()
 await expect(page.locator('.song-stage')).toHaveCount(0)
 await row.getByRole('button',{name:'播放 Echo Fixture Song'}).click()
 await decoded(page)
 await page.locator('.tabs').getByRole('button',{name:'弹幕台',exact:true}).click()
 await expect(page.locator('.dashboard-panel')).toHaveCount(5)
 await expect(page.locator('.dashboard-grid')).toContainText('点歌队列')
 await page.locator('.tabs').getByRole('button',{name:'动态',exact:true}).click()
 await expect(page.getByText('合成预约消息')).toBeVisible()
 await page.locator('.tabs').getByRole('button',{name:'观看档案',exact:true}).click()
 await page.getByRole('button',{name:'创作者洞察',exact:true}).click()
 await expect(page.getByRole('heading',{name:/开播日历/})).toBeVisible()
 await expect(page.getByRole('img',{name:'粉丝趋势'})).toBeVisible()
})
