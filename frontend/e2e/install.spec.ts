import { existsSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, test, type Page } from '@playwright/test'

// 这个文件里的用例跑在另一个后端上（见 install-server.mjs）：应用找不到 limactl，
// 下载地址指向本地的文件服务器。用例按顺序执行，最后一个真的把 Lima 装上，之后这个后端就一直有 limactl 了。
const here = path.dirname(fileURLToPath(import.meta.url))
const tmp = path.join(here, '.tmp-install')
const failSwitch = path.join(tmp, 'fail-download')
// 与 install-server.mjs 里文件服务器的端口一致。
const downloadPort = process.env.E2E_DOWNLOAD_PORT ?? '18652'

const downloadButton = (page: Page) => page.getByRole('button', { name: '下载 Lima 9.9.9', exact: true })
const progressBar = (page: Page) => page.getByRole('progressbar')

// 应用下载的 Lima 所在的目录；HOME 被 install-server.mjs 指到了临时目录里。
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
  // 说明里有下载来源、大小和存放位置，也保留自己安装的方法。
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
  // 进度在走：已下载的大小出现，进度条有了数值。
  await expect(page.getByText(/\d+(\.\d)? MiB \/ \d+(\.\d)? MiB/)).toBeVisible()
  await expect.poll(async () => Number(await progressBar(page).getAttribute('aria-valuenow'))).toBeGreaterThan(0)

  // 下载途中刷新页面，仍然显示为进行中。
  await page.reload()
  await expect(progressBar(page)).toBeVisible()

  await page.getByRole('button', { name: '取消', exact: true }).click()
  await expect(progressBar(page)).toHaveCount(0)
  await expect(downloadButton(page)).toBeVisible()
  // 取消不算失败，也不留下任何文件。
  await expect(page.getByRole('alert')).toHaveCount(0)
  expect(readdirSync(limaDir())).toEqual([])
})

test('下载完成后不用重启就能使用', async ({ page }) => {
  await page.goto('/')
  await downloadButton(page).click()
  await expect(progressBar(page)).toBeVisible()

  // 装好以后界面自己切到实例列表，侧边栏显示下载到的 limactl 的版本。
  await expect(page.getByRole('heading', { name: '还没有实例' })).toBeVisible({ timeout: 30_000 })
  await expect(page.getByText('limactl 2.3.0-fake')).toBeVisible()
  await expect(page.getByRole('heading', { name: '找不到可用的 limactl' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: '新建实例' }).first()).toBeEnabled()
  expect(readdirSync(limaDir())).toEqual(['9.9.9'])

  // 其他页面也跟着可用了。
  await page.getByRole('button', { name: '诊断与维护', exact: true }).click()
  await expect(page.getByText('limactl 2.3.0-fake').first()).toBeVisible()
  // 等诊断页的内容读出来（它来自下载到的 limactl）再检查，否则页面还空着时什么断言都能过。
  await expect(page.getByText('# Lima network sudoers')).toBeVisible()
  await expect(page.getByText('找不到可用的 limactl')).toHaveCount(0)

  // 重新打开后直接可用，不再提示下载。
  await page.goto('/')
  await expect(page.getByRole('heading', { name: '还没有实例' })).toBeVisible()
})
