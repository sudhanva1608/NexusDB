import {expect,test} from '@playwright/test'
import {readFile} from 'node:fs/promises'

test('inspect, filter and export one member’s structured logs', async ({page,request})=>{
  const response=await request.post('/api/query',{data:{query:'SHOW UNKNOWN'}})
  expect(response.status()).toBe(400)
  const logs=await (await request.get('/api/logs')).json()
  expect((await request.get('/api/logs?node=unknown')).status()).toBe(400)
  await page.goto('/')
  await page.getByRole('button',{name:'Logs & events',exact:true}).click()
  await page.getByLabel('Node',{exact:true}).selectOption(logs.node)
  await page.getByLabel('Severity').selectOption('error')
  await page.getByLabel('Search events').fill('HTTP 400')
  const row=page.locator('.log-entry').filter({hasText:'request.error'}).first()
  await expect(row).toBeVisible()
  await row.click()
  await expect(page.getByLabel('Event details')).toContainText('"source": "api"')
  const pending=page.waitForEvent('download')
  await page.getByRole('button',{name:'Export logs'}).click()
  const file=await pending
  const data=(await readFile((await file.path())!,'utf8')).trim().split('\n').map(line=>JSON.parse(line))
  expect(data.every(e=>e.node===logs.node && e.level==='error' && e.message.includes('HTTP 400'))).toBe(true)
  await page.getByLabel('From',{exact:true}).fill('2099-01-01T00:00')
  await expect(page.getByText('No events match these filters.')).toBeVisible()
  await expect(page.getByRole('button',{name:'Export logs'})).toBeDisabled()
})
