import {mkdir} from 'node:fs/promises'
import {join} from 'node:path'
import {expect,openWorkspace,test} from './runtime'
import type {Root,Settings} from '../src/types'

test('authorize output in the export dialog and reuse it in recorder settings',async({app,page})=>{
 await app.add()
 const child='exports'
 await mkdir(join(app.output,child))
 await page.goto(app.origin+'/#radio')
 await page.getByRole('button',{name:'导出封面',exact:true}).click()
 const dialog=page.getByRole('dialog')
 const path=dialog.getByRole('textbox',{name:'文件夹绝对路径'})
 // Simulate the native dialog returning the user's path without taking desktop focus.
 await page.route('**/api/v1/desktop/action',route=>route.fulfill({json:{path:app.output}}))
 await dialog.getByRole('button',{name:'浏览文件夹'}).click()
 await expect(path).toHaveValue(app.output)
 expect((await app.request<Settings>('/settings')).roots||[]).toHaveLength(0)
 await dialog.getByRole('button',{name:'允许录制与导出'}).click()
 const combo=dialog.getByRole('combobox',{name:'选择文件夹'})
 await expect(combo.locator('option:checked')).toHaveText(app.output)
 const outputId=await combo.inputValue()
 await dialog.getByRole('button',{name:child,exact:true}).click()
 await expect(dialog.locator('.path-row code')).toHaveText(child)
 await dialog.getByRole('button',{name:'关闭',exact:true}).click()

 await openWorkspace(page,'录制台')
 await page.locator('.recorder-nav').getByRole('button',{name:'设置'}).click()
 const panel=page.locator('.recorder-main')
 const pattern=panel.getByLabel('跳过标题正则')
 await pattern.fill('draft-preserved')
 const typed=panel.getByRole('textbox',{name:'文件夹绝对路径'})
 await typed.fill(app.output)
 await typed.press('Enter')
 await expect(panel.getByRole('combobox',{name:'选择文件夹'})).toHaveValue(outputId)
 await expect(pattern).toHaveValue('draft-preserved')
 const grants=await app.request<Root[]>('/fs/roots')
 expect(grants).toHaveLength(1)
 expect(grants[0].permissions.sort()).toEqual(['create-output','list','read-media'])
 await panel.getByRole('button',{name:'保存',exact:true}).click()
 await expect.poll(async()=>(await app.request<{settings:{root_id:string;skip_pattern:string}}>('/recorder/settings')).settings)
  .toMatchObject({root_id:outputId,skip_pattern:'draft-preserved'})
})
