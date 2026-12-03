import {writeFile} from 'node:fs/promises'
import {join} from 'node:path'
import {test,expect,openWorkspace,room} from './runtime'

test('adding an ambiguous numeric room and replaying MP4 sidecar comments',async({app,page})=>{
 const cfg=await app.request<{revision:number;roots:{id:string}[]}>('/settings')
 const saved=await app.request<typeof cfg>('/settings','PATCH',{expected_revision:cfg.revision,roots:[{path:app.output,permissions:['list','read-media','create-output']}]})
 const root=saved.roots[0].id
 const rec=await app.request<{settings:Record<string,unknown>}>('/recorder/settings')
 await app.request('/recorder/settings','PATCH',{expected_revision:saved.revision,settings:{...rec.settings,root_id:root}})
 const response=await fetch(app.upstream+'/vod/vod.mp4')
 expect(response.ok).toBeTruthy()
 await writeFile(join(app.output,'archive.mp4'),Buffer.from(await response.arrayBuffer()))
 await writeFile(join(app.output,'archive.xml'),'<i><d p="0,1,25">Fixture sidecar</d></i>')
 // The file also appears in the local media browser, sharing its stable ID.
 await app.request('/fs/open','POST',{root_id:root,rel:'archive.mp4'})

 await app.add()
 await page.goto(app.origin)
 await openWorkspace(page,'录制台')
 await page.getByRole('textbox',{name:'B 站 UID／房间号／链接'}).fill(room)
 await page.getByRole('button',{name:'添加房间'}).click()
 const choices=page.getByRole('group',{name:'选择创作者'})
 await expect(choices.getByRole('button')).toHaveCount(2)
 await choices.getByRole('button',{name:new RegExp(room+'$')}).click()
 await expect(page.locator('#recorder-'+room)).toBeVisible()
 await page.getByRole('button',{name:'录制文件',exact:true}).click()
 const row=page.getByRole('row').filter({hasText:'archive.mp4'})
 await expect(row).toHaveCount(1)
 await row.getByRole('button',{name:'播放'}).click()
 const overlay=page.locator('dialog .replay-chat')
 await expect(overlay).toContainText('Fixture sidecar')
 await page.getByRole('dialog').getByRole('button',{name:'实时弹幕',exact:true}).click()
 await expect(overlay).toHaveCount(0)
})

test('recording settings preserve other tabs’ changes and flag conflicting edits',async({app,page})=>{
 type Saved={revision:number;settings:{reserve_mb:number;low_mb:number}}
 const route='/recorder/settings'
 await app.add()
 await page.goto(app.origin)
 await openWorkspace(page,'录制台')
 await page.locator('.recorder-nav').getByRole('button',{name:'设置'}).click()
 const reserve=page.getByLabel('预留空间 MiB')
 await reserve.fill('700')
 const initial=await app.request<Saved>(route)
 await app.request(route,'PATCH',{expected_revision:initial.revision,settings:{...initial.settings,low_mb:300}})
 const save=page.getByRole('button',{name:'保存',exact:true})
 await save.click()
 await expect.poll(async()=>(await app.request<Saved>(route)).settings.reserve_mb).toBe(700)
 expect((await app.request<Saved>(route)).settings.low_mb).toBe(300)
 await reserve.fill('800')
 const latest=await app.request<Saved>(route)
 await app.request(route,'PATCH',{expected_revision:latest.revision,settings:{...latest.settings,reserve_mb:900}})
 await save.click()
 await expect(page.getByRole('alert')).toContainText('请重新载入')
 expect((await app.request<Saved>(route)).settings.reserve_mb).toBe(900)
 await page.getByRole('button',{name:'刷新',exact:true}).click()
 await expect(reserve).toHaveValue('900')
})
