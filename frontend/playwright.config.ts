import { defineConfig, devices } from '@playwright/test'

// UI end-to-end tests: a browser opens the app in server mode, which is backed by
// e2e/fake/limactl. Build the server in the repository root first: wails3 task build:server
const port = process.env.E2E_PORT ?? '18650'
const baseURL = `http://localhost:${port}`
// The second backend: the scenario where no limactl is found and Lima has to be downloaded
// (e2e/install-server.mjs); only install.spec.ts uses it.
const installPort = process.env.E2E_INSTALL_PORT ?? '18651'
const installURL = `http://localhost:${installPort}`
const chrome = { ...devices['Desktop Chrome'], viewport: { width: 1280, height: 800 }, locale: 'zh-CN' }

export default defineConfig({
  testDir: './e2e',
  // All tests share one backend and one state of the fake limactl, so they can only run
  // serially.
  fullyParallel: false,
  workers: 1,
  forbidOnly: Boolean(process.env.CI),
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  timeout: 60_000,
  expect: { timeout: 15_000 },
  use: {
    baseURL,
    viewport: { width: 1280, height: 800 },
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  // The UI follows the system language by default. The text in the tests is Chinese, so the
  // locale is fixed to Chinese; English is tested separately in language.spec.ts.
  projects: [
    { name: 'chromium', testIgnore: /install\.spec\.ts/, use: chrome },
    { name: 'install', testMatch: /install\.spec\.ts/, use: { ...chrome, baseURL: installURL } },
  ],
  webServer: [
    {
      command: 'node e2e/server.mjs',
      url: baseURL,
      reuseExistingServer: false,
      timeout: 30_000,
      env: { E2E_PORT: port },
    },
    {
      command: 'node e2e/install-server.mjs',
      url: installURL,
      reuseExistingServer: false,
      timeout: 30_000,
      env: { E2E_INSTALL_PORT: installPort },
    },
  ],
})
