import { expect, test } from '@playwright/test'
import { randomUUID } from 'node:crypto'

test('run SQL with the bundled editor and inspect current cluster membership', async ({ page, request, baseURL }) => {
  const clusterResponse = await request.get('/api/cluster')
  expect(clusterResponse.ok()).toBe(true)
  const cluster = await clusterResponse.json()
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await page.route(/^https?:/, route => {
    if (new URL(route.request().url()).origin === new URL(baseURL!).origin) return route.continue()
    return route.abort()
  })
  await page.goto('/')
  await page.getByRole('button', { name: 'Query workspace', exact: true }).click()
  const editor = page.locator('.monaco-editor').first()
  await expect(editor).toBeVisible()
  await page.getByRole('button', { name: /Run query/ }).click()
  await expect(page.getByRole('columnheader', { name: 'table_name' })).toBeVisible()
  await page.getByRole('button', { name: 'JSON', exact: true }).click()
  await expect(page.locator('.json-result')).toContainText('table_name')
  await page.getByTitle('New query tab').click()
  await editor.click()
  await page.keyboard.insertText('SHOW UNKNOWN;')
  await page.keyboard.press('Control+Enter')
  await expect(page.getByText('Query failed', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Query 1', exact: true }).click()
  await expect(editor).toContainText('SHOW TABLES')
  await page.getByRole('button', { name: 'Cluster topology', exact: true }).click()
  await expect(page.getByRole('heading', { name: `${cluster.members.length} of ${cluster.members.length} nodes reachable` })).toBeVisible()
  const member = cluster.members[cluster.members.length - 1]
  await page.locator('.topology-nodes').getByText(member.id, { exact: true }).click()
  await expect(page.locator('.topology-detail h2')).toHaveText(member.id)
  expect(errors).toEqual([])
})

test('create, reopen and delete a native key', async ({ page, request }) => {
  const key = 'studio-e2e/' + randomUUID()
  try {
    await page.goto('/')
    await page.getByRole('button', { name: 'Data explorer' }).click()
    await page.getByRole('button', { name: 'Native keys' }).click()
    await page.getByLabel('Key prefix').fill(key)
    await page.getByLabel('Key', {exact:true}).fill(key)
    await page.getByLabel('Value', {exact:true}).fill('durable value')
    await page.getByRole('button', {name:'Set value'}).click()
    await expect(page.getByText('Value committed.')).toBeVisible()
    await page.getByLabel('Value', {exact:true}).fill('')
    await page.getByRole('button', {name:key,exact:true}).click()
    await expect(page.getByLabel('Value', {exact:true})).toHaveValue('durable value')
    page.once('dialog', dialog => dialog.accept())
    await page.getByRole('button', {name:'Delete key'}).click()
    await expect(page.getByText('Deletion committed.')).toBeVisible()
    const check = await request.post('/api/kv', { data: {operation:'EXISTS',key} })
    expect((await check.json()).rows).toEqual([[false]])
  } finally {
    await request.post('/api/kv', {data:{operation:'DELETE',key}})
  }
})
