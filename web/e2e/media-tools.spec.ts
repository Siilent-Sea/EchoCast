import type {Route} from '@playwright/test'
import {test,expect,openWorkspace} from './runtime'

test('media tools setup is available from radio and exports and refreshes settings in place',async({app,page})=>{
 await app.add()
 type Stage='idle'|'downloading'|'canceled'|'done'
 type Status={id?:string;stage:Stage;mirror:'npmmirror'|'npmjs';downloaded_bytes:number;total_bytes:number;speed_bps:number}
 let job:Status={stage:'idle',mirror:'npmmirror',downloaded_bytes:0,total_bytes:0,speed_bps:0}
 let attempts=0
 const tools=()=>job.stage==='done'?{
  ffmpeg:{path:app.profile+'/bin/ffmpeg',source:'managed'},
  ffprobe:{path:app.profile+'/bin/ffprobe',source:'managed'},
 }:{
  ffmpeg:{path:'',source:'missing'},ffprobe:{path:'',source:'missing'},
 }
 await page.route('**/api/v1/capabilities',async route=>{
  const actual=await route.fetch()
  const body=await actual.json()
  const installed=job.stage==='done'
  await route.fulfill({response:actual,json:{...body,ffmpeg:installed,ffprobe:installed,media_tools:tools()}})
 })
 const respond=(route:Route,status=200)=>route.fulfill({status,json:{...job,...tools()}})
 await page.route('**/api/v1/ffmpeg/install/status',route=>respond(route))
 await page.route('**/api/v1/ffmpeg/install/cancel',route=>{
  job={...job,stage:'canceled',speed_bps:0}
  return respond(route)
 })
 await page.route('**/api/v1/ffmpeg/install',route=>{
  const mirror=route.request().postDataJSON().mirror
  job={id:String(++attempts),stage:'downloading',mirror,downloaded_bytes:5_500_000,total_bytes:59_000_000,speed_bps:2_500_000}
  return respond(route,202)
 })

 await page.goto(app.origin+'/#radio')
 await page.locator('.stage-actions').getByRole('button',{name:'导出片段',exact:true}).click()
 const dialog=page.getByRole('dialog')
 await expect(dialog.getByRole('button',{name:'一键安装 FFmpeg / FFprobe',exact:true})).toBeVisible()
 await dialog.getByRole('button',{name:'导出封面',exact:true}).click()
 await expect(dialog.getByRole('button',{name:'预览封面',exact:true})).toBeDisabled()
 await page.keyboard.press('Escape')
 await page.getByRole('button',{name:'标注',exact:true}).click()
 const analysis=page.locator('.annotation-content')
 const installer=analysis.locator('.media-tools')
 const analyze=analysis.getByRole('button',{name:'分析静音',exact:true})
 await expect(analyze).toBeDisabled()
 await expect(installer.getByRole('combobox')).toHaveValue('npmmirror')
 await installer.getByRole('button',{name:'一键安装 FFmpeg / FFprobe',exact:true}).click()
 expect(job.mirror).toBe('npmmirror')
 await expect(installer.getByRole('progressbar')).toHaveAttribute('value','5500000')
 await expect(installer.getByText('5.5 MB / 59.0 MB · 2.5 MB/s')).toBeVisible()
 await installer.getByRole('button',{name:'取消',exact:true}).click()
 await expect(installer.getByText('安装已取消。')).toBeVisible()
 await installer.getByRole('combobox').selectOption('npmjs')
 await installer.getByRole('button',{name:'一键安装 FFmpeg / FFprobe',exact:true}).click()
 expect(job.mirror).toBe('npmjs')
 job={...job,stage:'done',downloaded_bytes:job.total_bytes,speed_bps:0}
 await expect(analyze).toBeEnabled()
 await page.locator('.stage-actions').getByRole('button',{name:'导出封面',exact:true}).click()
 await expect(dialog.getByRole('button',{name:'预览封面',exact:true})).toBeEnabled()
 await expect(dialog.locator('.media-tools')).toHaveCount(0)
 await page.keyboard.press('Escape')
 await openWorkspace(page,'设置')
 const detected=page.locator('.media-tool-detection')
 await expect(detected.getByText('EchoCast 安装',{exact:true})).toHaveCount(2)
 await expect(detected.getByText(app.profile+'/bin/ffprobe',{exact:true})).toBeVisible()
})
