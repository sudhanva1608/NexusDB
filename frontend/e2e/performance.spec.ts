import { expect, test } from '@playwright/test'
import { readFile } from 'node:fs/promises'

test('cluster overview, measured throughput and per-node CSV', async ({page,request}) => {
  expect((await request.post('/api/query',{data:{query:'SHOW TABLES'}})).ok()).toBe(true)
  const perf = await (await request.get('/api/performance?seconds=60')).json()
  const follower = perf.members.find((m:{sample?:{status:{role:string}}})=>m.sample?.status.role==='follower')
  expect(follower).toBeTruthy()
  expect(perf.members.find((m:{id:string})=>m.id===perf.observer).sample.resources.window.sql).toBeGreaterThan(0)
  await page.goto('/')
  await expect(page.getByRole('heading',{name:'Cluster overview'})).toBeVisible()
  await expect(page.getByText(perf.members.length+' online · 0 unreachable')).toBeVisible()
  await page.getByText('Recent cluster events').click()
  await expect(page.getByRole('columnheader',{name:'Log index'})).toBeVisible()
  await page.getByRole('button',{name:'Performance',exact:true}).click()
  await page.getByLabel('Node',{exact:true}).selectOption(follower.id)
  await page.getByLabel('Time range').selectOption('300')
  await expect(page.getByLabel('Request throughput').locator('svg.recharts-surface').first()).toBeVisible()
  await expect(page.getByText('Process CPU · 1 core = 100%')).toBeVisible()
  const result = page.waitForEvent('download')
  await page.getByRole('button',{name:'Export CSV'}).click()
  const download=await result
  expect(download.suggestedFilename()).toBe('nexusdb-performance-'+follower.id+'-300s.csv')
  const rows=(await readFile((await download.path())!,'utf8')).split('\r\n')
  expect(rows[0]).toContain('"window_p95_upper_ms"')
  expect(rows[1]).toContain('"'+follower.id+'"')
})
