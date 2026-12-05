import { defineConfig, devices } from '@playwright/test'

// 界面端到端测试：浏览器访问 server 模式的应用，应用背后是 e2e/fake/limactl。
// 运行前先在仓库根目录构建 server：wails3 task build:server
const port = process.env.E2E_PORT ?? '18650'
const baseURL = `http://localhost:${port}`

export default defineConfig({
  testDir: './e2e',
  // 所有测试共用同一个后端和同一份假 limactl 状态，只能串行。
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
  // 界面默认跟随系统语言。用例里的文案都是中文，所以固定用中文环境；language.spec.ts 里另测英文。
  projects: [
    { name: 'chromium', use: { ...devices['Desktop Chrome'], viewport: { width: 1280, height: 800 }, locale: 'zh-CN' } },
  ],
  webServer: {
    command: 'node e2e/server.mjs',
    url: baseURL,
    reuseExistingServer: false,
    timeout: 30_000,
    env: { E2E_PORT: port },
  },
})
