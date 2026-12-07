import { existsSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, test, type Page } from '@playwright/test'

// The tests in this file run against another backend (see install-server.mjs): the app finds
// no limactl, and the download address points to the local file server. They run in order, and
// the last one really installs Lima, after which this backend has a limactl for good.
const here = path.dirname(fileURLToPath(import.meta.url))
const tmp = path.join(here, '.tmp-install')
const failSwitch = path.join(tmp, 'fail-download')
// Same as the port of the file server in install-server.mjs.
const downloadPort = process.env.E2E_DOWNLOAD_PORT ?? '18652'

const downloadButton = (page: Page) => page.getByRole('button', { name: '下载 Lima 9.9.9', exact: true })
const progressBar = (page: Page) => page.getByRole('progressbar')

// The directory holding the Lima that the app downloaded; install-server.mjs points HOME into
// the temporary directory.
function limaDir(): string {
  const home = path.join(tmp, 'home')
  return process.platform === 'darwin'
    ? path.join(home, 'Library', 'Application Support', 'lima-desktop', 'lima')
    : path.join(home, '.local', 'share', 'lima-desktop', 'lima')
}

test.afterEach(() => {
  rmSync(failSwitch, { force: true })
})

test('找不到 limactl 时说明原因并提供下载', async ({ page }) => {
  await page.goto('/')
  await expect(page.getByRole('heading', { name: '找不到可用的 limactl' })).toBeVisible()
  await expect(downloadButton(page)).toBeVisible()
  // The explanation names the download source, the size and where it is kept, and still says how
  // to install it yourself.
  await expect(page.getByText(`从 127.0.0.1:${downloadPort} 下载官方发布的压缩包（约 3 MiB）`)).toBeVisible()
  await expect(page.getByText(path.join(limaDir(), '9.9.9'))).toBeVisible()
  await expect(page.getByText('也可以自己安装')).toBeVisible()

  await expect(page.getByText('limactl 不可用')).toBeVisible()
  await expect(page.getByRole('button', { name: '新建实例' })).toBeDisabled()
})

test('下载失败时显示原因，可以重试', async ({ page }) => {
  writeFileSync(failSwitch, '')
  await page.goto('/')
  await downloadButton(page).click()

  const alert = page.getByRole('alert')
  await expect(alert).toContainText('下载 Lima 失败')
  await expect(alert).toContainText('503')
  await expect(progressBar(page)).toHaveCount(0)
  await expect(page.getByRole('button', { name: '重试', exact: true })).toBeVisible()
  expect(existsSync(limaDir()) ? readdirSync(limaDir()) : []).toEqual([])
})

test('下载过程显示进度，可以取消', async ({ page }) => {
  await page.goto('/')
  await downloadButton(page).click()

  await expect(progressBar(page)).toBeVisible()
  await expect(page.getByText('正在下载 Lima…')).toBeVisible()
  // Progress is moving: the downloaded size shows, and the progress bar has a value.
  await expect(page.getByText(/\d+(\.\d)? MiB \/ \d+(\.\d)? MiB/)).toBeVisible()
  await expect.poll(async () => Number(await progressBar(page).getAttribute('aria-valuenow'))).toBeGreaterThan(0)

  // Reloading the page during the download still shows it as in progress.
  await page.reload()
  await expect(progressBar(page)).toBeVisible()

  await page.getByRole('button', { name: '取消', exact: true }).click()
  await expect(progressBar(page)).toHaveCount(0)
  await expect(downloadButton(page)).toBeVisible()
  // Cancelling is not a failure, and leaves no files behind.
  await expect(page.getByRole('alert')).toHaveCount(0)
  expect(readdirSync(limaDir())).toEqual([])
})

test('下载完成后不用重启就能使用', async ({ page }) => {
  await page.goto('/')
  await downloadButton(page).click()
  await expect(progressBar(page)).toBeVisible()

  // Once installed, the UI switches to the instance list by itself and the sidebar shows the
  // version of the downloaded limactl.
  await expect(page.getByRole('heading', { name: '还没有实例' })).toBeVisible({ timeout: 30_000 })
  await expect(page.getByText('limactl 2.3.0-fake')).toBeVisible()
  await expect(page.getByRole('heading', { name: '找不到可用的 limactl' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: '新建实例' }).first()).toBeEnabled()
  expect(readdirSync(limaDir())).toEqual(['9.9.9'])

  // The other pages work now as well.
  await page.getByRole('button', { name: '诊断与维护', exact: true }).click()
  await expect(page.getByText('limactl 2.3.0-fake').first()).toBeVisible()
  // Wait for the content of the diagnostics page (it comes from the downloaded limactl) before
  // checking; while the page is still empty, any assertion would pass.
  await expect(page.getByText('# Lima network sudoers')).toBeVisible()
  await expect(page.getByText('找不到可用的 limactl')).toHaveCount(0)

  // After reopening, the app is usable right away and no longer offers the download.
  await page.goto('/')
  await expect(page.getByRole('heading', { name: '还没有实例' })).toBeVisible()
})
