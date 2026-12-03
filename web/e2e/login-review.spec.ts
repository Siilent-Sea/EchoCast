import {test,expect,uid} from './runtime'

test('welcome import resumes after phone confirmation and a retried profile check',async({page,app})=>{
 let polls=0
 let deferVerification=true
 // Let the actual fixture commit the session after showing the intermediate states.
 await page.route('**/api/v1/auth/qr/poll?*',async route=>{
  polls++
  if(polls===1)return route.fulfill({status:502,json:{error:{code:'operation_failed'}}})
  if(polls===2)return route.fulfill({json:{code:86090}})
  await route.continue()
 })
 await page.route('**/api/v1/auth/status',async route=>{
  const response=await route.fetch()
  const account=await response.json()
  if(account.logged_in&&deferVerification){
   await route.fulfill({response,json:{...account,logged_in:false,account_unavailable:true}})
  }else await route.fulfill({response})
 })
 await page.route('**/api/v1/channels/followings?*',route=>route.fulfill({json:{total:1,items:[{uid,name:'Fixture channel'}]}}))
 await page.goto(app.origin)
 const importButton=page.getByRole('button',{name:'从关注列表导入',exact:true})
 await importButton.click()
 const dialog=page.getByRole('dialog')
 await expect(dialog.getByText('连接暂时中断，正在重试。')).toBeVisible()
 await expect(dialog.getByText('已扫码，请在手机上确认登录。')).toBeVisible()
 await expect(dialog.getByRole('button',{name:'重新验证账号'})).toBeVisible()
 await expect(dialog.getByRole('img',{name:'扫码登录'})).toHaveCount(0)
 deferVerification=false
 await dialog.getByRole('button',{name:'重新验证账号'}).click()
 await expect(dialog.getByRole('button',{name:/Fixture channel/})).toBeVisible()
 expect(polls).toBe(3)
 await page.keyboard.press('Escape')
 await importButton.click()
 await expect(dialog.getByRole('button',{name:/Fixture channel/})).toBeVisible()
 expect(polls).toBe(3)
})
