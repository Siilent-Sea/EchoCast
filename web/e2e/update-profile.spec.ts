import {expect,test} from './runtime'
import type {Capabilities,Settings} from '../src/types'

test('one-click updater shows progress, cancels a stalled source, retries and reloads',async({app,page})=>{
 const initialHealth=await app.request<{instance_id:string;version:string}>('/health')
 const version='99.0.0'
 let phase=''
 let installed=0
 let restarted=false
 const progress=()=>({phase,version,instance_id:initialHealth.instance_id,source:installed===1?'gh-proxy.com':'GitHub',bytes:256,total:1024})
 await page.route('**/api/v1/updates/check',route=>route.fulfill({json:{
  available:!restarted,verified_install:!restarted,releases:[{version,body:'签名更新测试'}],
  download_url:'https://github.com/Siilent-Sea/EchoCast/releases',source:'gh-proxy.com',
 }}))
 await page.route('**/api/v1/updates/status',route=>restarted?route.abort():route.fulfill({json:progress()}))
 await page.route('**/api/v1/updates/install',route=>{
  expect(route.request().postDataJSON()).toEqual({version})
  installed++
  phase='checking'
  return route.fulfill({status:202,json:progress()})
 })
 await page.route('**/api/v1/updates/cancel',route=>{
  phase='cancelled'
  return route.fulfill({status:202})
 })
 await page.route('**/api/v1/health',route=>route.fulfill({json:restarted?{version,instance_id:'restarted'}:initialHealth}))
 await page.goto(app.origin+'/#settings')
 await page.getByRole('button',{name:'检查更新',exact:true}).click()
 const dialog=page.getByRole('dialog')
 await expect(dialog.getByText('签名更新测试')).toBeVisible()
 await expect(dialog.getByText('下载源 · gh-proxy.com')).toBeVisible()
 await dialog.getByRole('button',{name:'一键更新',exact:true}).click()
 await expect(dialog.getByRole('status')).toContainText('正在检查更新')
 phase='downloading'
 await expect(dialog.getByRole('progressbar')).toHaveAttribute('value','256')
 await expect(dialog.getByText(/25% · 256/)).toBeVisible()
 await expect(dialog.getByRole('status')).toContainText('gh-proxy.com')
 await dialog.getByRole('button',{name:'取消',exact:true}).click()
 await expect(dialog.getByRole('status')).toContainText('已取消下载')
 await dialog.getByRole('button',{name:'重试',exact:true}).click()
 await expect.poll(()=>installed).toBe(2)
 phase='verifying_signature'
 await expect(dialog.getByRole('status')).toContainText('更新清单签名')
 phase='verifying_binary'
 await expect(dialog.getByRole('status')).toContainText('SHA-256')
 phase='restarting'
 await expect(dialog.getByRole('status')).toContainText('正在重启')
 await expect(dialog.getByRole('button',{name:'取消',exact:true})).toHaveCount(0)
 const navigation=page.waitForEvent('framenavigated',{predicate:frame=>frame===page.mainFrame()})
 restarted=true
 await navigation
 await expect(page.getByRole('heading',{name:'设置',exact:true})).toBeVisible()
 await expect(dialog).toHaveCount(0)
})

test('Settings persists a static mirror and follows a Windows profile migration',async({app,page})=>{
 const initialHealth=await app.request<{instance_id:string;version:string}>('/health')
 const actualCaps=await app.request<Capabilities>('/capabilities')
 const legacy=String.raw`C:\Users\Test\AppData\Local\EchoCast`
 const portable=String.raw`C:\EchoCast\data`
 let migrated=false
 await page.route('**/api/v1/capabilities',route=>route.fulfill({json:{...actualCaps,os:'windows',data_profile:migrated?
  {path:portable,mode:'portable',reason:'portable_existing',can_migrate:false,migration:'done'}:
  {path:legacy,mode:'local',reason:'legacy_preserved',can_migrate:true},
 }}))
 await page.route('**/api/v1/desktop/migrate-profile',route=>{
  migrated=true
  return route.fulfill({status:202,json:{instance_id:initialHealth.instance_id}})
 })
 await page.route('**/api/v1/health',route=>route.fulfill({json:{...initialHealth,instance_id:migrated?'portable-instance':initialHealth.instance_id}}))
 await page.goto(app.origin+'/#settings')
 const panel=page.locator('section').filter({has:page.getByRole('heading',{name:'资料目录与更新源'})})
 await expect(panel.getByText(legacy,{exact:true})).toBeVisible()
 await expect(panel.getByText('检测到旧资料，继续使用原目录。')).toBeVisible()
 const mirror=panel.getByRole('textbox',{name:'自定义 HTTPS 更新镜像（可选）'})
 await mirror.fill('https://mirror.example/echocast')
 await panel.getByRole('button',{name:'保存',exact:true}).click()
 await expect.poll(async()=>(await app.request<Settings>('/settings')).update_mirror).toBe('https://mirror.example/echocast')
 await expect(mirror).toHaveValue('https://mirror.example/echocast')
 await panel.getByRole('button',{name:'迁移到便携目录'}).click()
 await expect(panel.getByText(portable,{exact:true})).toBeVisible()
 await expect(panel.getByText(/已切换到便携目录/)).toBeVisible()
 await expect(panel.getByRole('button',{name:'迁移到便携目录'})).toHaveCount(0)
})
