import { expect, test } from '@playwright/test'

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
  await page.locator('.topology-nodes button').filter({ hasText: member.id }).click()
  await expect(page.locator('.topology-detail h2')).toHaveText(member.id)
  expect(errors).toEqual([])
})
