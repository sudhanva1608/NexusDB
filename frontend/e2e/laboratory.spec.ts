import { expect, test } from '@playwright/test'
import { readFile } from 'node:fs/promises'

test('control isolated nodes, verify failover and export measured benchmarks', async ({ page, request }) => {
  const controller = 'http://127.0.0.1:5180'
  const state = async () => (await request.get(controller + '/state')).json()
  const action = async (name: string) => {
    page.once('dialog', dialog => dialog.accept())
    await page.getByRole('button', { name, exact: true }).click()
    await expect(page.getByText('Lab action in progress…')).toBeHidden({ timeout: 60_000 })
    await expect(page.getByRole('alert')).toHaveCount(0)
  }
  expect((await state()).cluster).toBeNull()
  await page.goto('/')
  await page.getByRole('button', { name: 'Fault laboratory', exact: true }).click()
  await expect(page.getByText('Controller online', { exact: true })).toBeVisible()
  page.once('dialog', dialog => dialog.dismiss())
  await page.getByRole('button', { name: 'Start trial', exact: true }).click()
  expect((await state()).cluster).toBeNull()
  try {
    await action('Start trial')
    await expect.poll(async () => (await state()).cluster?.members.filter((member: {role:string}) => member.role === 'leader').length).toBe(1)
    const members = (await state()).cluster.members
    const follower = members.find((member: {role:string}) => member.role === 'follower').id
    await page.getByLabel('Target node').selectOption(follower)
    const row = page.locator('tbody tr').filter({ has: page.getByRole('cell', { name: follower, exact: true }) })
    await action('Stop node')
    await expect(row).toContainText('Stopped')
    await action('Restart node')
    await expect(row).toContainText('follower')
    await page.getByLabel('Connection delay (ms)').fill('40')
    await action('Apply delay')
    await expect(row).toContainText('40 ms delay')
    await action('Disconnect node')
    await expect(row).toContainText('Disconnected')
    await action('Reconnect node')
    await expect(row).toContainText('40 ms delay')
    await action('Restore network')
    await expect(row).toContainText('Connected')
    await action('Partition network')
    await expect(page.getByRole('cell', { name: 'Group 2', exact: true })).toHaveCount(1)
    await action('Restore network')
    await expect.poll(async () => new Set((await state()).cluster.members.map((member: {term:number}) => member.term)).size).toBe(1)
    await action('Run scenario')
    await expect(page.getByText('Verified', { exact: true })).toBeVisible()
    let report = (await state()).latest
    expect(report.name).toBe('leader-crash')
    expect(report.serving_leader).not.toBe(report.initial_leader)
    await page.getByLabel('Scenario', { exact: true }).selectOption('leader-partition')
    await action('Run scenario')
    report = (await state()).latest
    expect(report.marker_verified).toBe(true)
    expect(report.minority_outcome).toMatch(/HTTP 503/)
    await page.getByRole('button', { name: 'Benchmark laboratory', exact: true }).click()
    await page.getByLabel('Operations', { exact: true }).fill('20')
    await page.getByLabel('Clients', { exact: true }).fill('2')
    await action('Run benchmark')
    await expect(page.getByText('Successful ops/s', { exact: true })).toBeVisible()
    const download = page.waitForEvent('download')
    await page.getByRole('button', { name: 'Export JSON', exact: true }).click()
    const artifact = await download
    report = JSON.parse(await readFile((await artifact.path())!, 'utf8'))
    expect(report.completed).toBe(20)
    expect(report.failures).toBe(0)
    expect(report.successful_ops_per_second).toBeGreaterThan(0)
    expect(report.read_latency.count + report.write_latency.count).toBe(20)
    expect(report.after).toBeTruthy()
    await action('Close trial')
    await expect(page.getByRole('button', { name: 'Start trial', exact: true })).toBeVisible()
    expect((await state()).cluster).toBeNull()
  } finally {
    if ((await state()).cluster) {
      const response = await request.post(controller + '/action', {
        headers: { 'X-Nexus-Lab': '1' }, data: {kind: 'close', confirm: true},
      })
      expect(response.ok()).toBe(true)
    }
  }
})
