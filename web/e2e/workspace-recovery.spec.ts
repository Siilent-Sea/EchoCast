import {test,expect,openWorkspace,room,uid} from './runtime'

test('a wall with no channels survives a refresh with the same hidden and audible rooms',async({app,page})=>{
 await page.goto(app.origin+'/#wall')
 await expect(page.locator('.wall-page')).toBeVisible()
 const ids=[room,String(Number(room)+1)]
 const tile=(id:string)=>page.locator('[data-room="'+id+'"]')
 for(const id of ids){
  await page.getByRole('textbox',{name:'直播房间',exact:true}).fill(id)
  await page.locator('.discovery form').getByRole('button',{name:'添加房间'}).click()
  await expect(tile(id)).toBeVisible()
 }
 await tile(room).getByRole('button',{name:'独听'}).click()
 await tile(room).getByRole('button',{name:'画面弹幕'}).click()
 await tile(ids[1]).getByRole('button',{name:'最小化'}).click()
 await page.reload()
 await expect(tile(room).getByRole('button',{name:'独听'})).toHaveAttribute('aria-pressed','true')
 await expect(tile(room).getByRole('button',{name:'画面弹幕'})).toHaveAttribute('aria-pressed','false')
 await expect(page.locator('.wall-tile')).toHaveCount(1)
 await page.getByRole('button',{name:'已隐藏 1'}).click()
 await page.getByRole('dialog').getByRole('button',{name:'恢复',exact:true}).click()
 await expect(tile(ids[1]).locator('video')).toHaveJSProperty('muted',true)
})

test('switching away from a pending Bilibili feed leaves the unbound Weibo controls usable',async({app,page})=>{
 await app.add()
 let release:()=>void=()=>{}
 const held=new Promise<void>(resolve=>{release=resolve})
 await page.route('**/api/v1/dynamics/'+uid,async route=>{
  await held
  await route.fulfill({json:{posts:[]}}).catch(()=>{})
 })
 try{
  const began=page.waitForRequest(req=>req.url().endsWith('/dynamics/'+uid))
  await page.goto(app.origin+'/#social')
  await began
  await page.getByRole('button',{name:'微博',exact:true}).click()
  const main=page.getByRole('main')
  await expect(main.getByRole('button',{name:'刷新',exact:true})).toBeEnabled()
  await expect(main.getByRole('status')).toHaveCount(0)
 }finally{release()}
 await openWorkspace(page,'节目单')
 const link=page.locator('tbody a').first()
 await expect(link).toHaveAttribute('href','https://www.bilibili.com/video/BVTEST123456/?p=1')
})

test('wall direct close, active sidebar save-to-channel, readable quality labels, and dashboard link paste',async({app,page})=>{
 await page.goto(app.origin+'/#wall')
 await expect(page.locator('.wall-page')).toBeVisible()
 await page.getByRole('textbox',{name:'直播房间',exact:true}).fill('https://live.bilibili.com/'+room)
 await page.locator('.discovery form').getByRole('button',{name:'添加房间'}).click()
 const tile=page.locator('[data-room="'+room+'"]')
 await expect(tile).toBeVisible()
 await expect(tile.getByRole('combobox',{name:'画质'})).toContainText('原画')
 await expect(page.locator('.wall-active-list')).toContainText('当前画面墙')
 await page.locator('.wall-active-list').getByRole('button',{name:'存为频道'}).click()
 await expect(page.locator('.wall-active-list')).toContainText('已是频道')
 await tile.getByRole('button',{name:'关闭画面',exact:true}).click()
 await expect(page.locator('.wall-tile')).toHaveCount(0)
 await openWorkspace(page,'弹幕台')
 await page.getByRole('textbox',{name:'房间号',exact:true}).fill('https://live.bilibili.com/'+String(Number(room)+10))
 await page.getByRole('button',{name:'连接房间',exact:true}).click()
 await expect(page.getByRole('combobox',{name:'直播房间',exact:true})).toHaveValue(String(Number(room)+10))
})
