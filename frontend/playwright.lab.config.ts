import { defineConfig } from '@playwright/test'
import { resolve } from 'node:path'

const suffix = process.platform === 'win32' ? '.exe' : ''
const binary = (name: string) => `"${resolve('../.tools/lab-bin', name + suffix)}"`

export default defineConfig({
  testDir: './e2e',
  testMatch: '**/laboratory.spec.ts',
  workers: 1,
  timeout: 120_000,
  expect: { timeout: 15_000 },
  use: {
    baseURL: 'http://127.0.0.1:5174',
    channel: process.env.PLAYWRIGHT_CHANNEL || undefined,
    trace: 'retain-on-failure',
  },
  webServer: [
    {
      command: `${binary('nexus-controller')} -node ${binary('nexusdb')} -trials ../data/browser-lab`,
      url: 'http://127.0.0.1:5180/state',
      reuseExistingServer: false,
    },
    {
      command: `${binary('nexus-studio')} -assets dist`,
      url: 'http://127.0.0.1:5174',
      reuseExistingServer: false,
    },
  ],
})
