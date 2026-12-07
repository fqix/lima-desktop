import { chmodSync, mkdirSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, test } from '@playwright/test'
import { openPage, tmpPath } from './support'

const here = path.dirname(fileURLToPath(import.meta.url))
const fakeLimactl = path.join(here, 'fake', 'limactl')

// These tests change settings of the one backend all tests share, so they run in order and put
// back what they changed.
test.describe.configure({ mode: 'serial' })

// otherLimactl writes a second limactl: the fake one behind a wrapper that reports another
// version, so that it can be told apart from the one found in PATH.
function otherLimactl(): string {
  const dir = tmpPath('other-lima', 'bin')
  mkdirSync(dir, { recursive: true })
  const file = path.join(dir, 'limactl')
  writeFileSync(
    file,
    `#!/bin/sh
for arg in "$@"; do
  if [ "$arg" = "--version" ]; then echo "limactl version 2.9.9-other"; exit 0; fi
done
exec "${fakeLimactl}" "$@"
`,
  )
  chmodSync(file, 0o755)
  return file
}

test('设置页显示正在使用的 limactl 和应用的版本', async ({ page }) => {
  await openPage(page, '设置')
  await expect(page.getByText(/^Lima Desktop \d+\.\d+\.\d+$/)).toBeVisible()

  const inUse = page.locator('dl[aria-label="正在使用"]')
  await expect(inUse).toContainText(fakeLimactl)
  await expect(inUse).toContainText('系统里安装的')
  await expect(inUse).toContainText('2.3.0-fake')
  // Nothing was chosen, so the app finds limactl itself and there is nothing to apply.
  await expect(page.getByRole('radio', { name: /^自动查找/ })).toBeChecked()
  await expect(page.getByRole('button', { name: '应用', exact: true })).toBeDisabled()
})

test('更新检查：启动时查过一次，列出应用和 Lima 的新版本，可以关掉', async ({ page }) => {
  await page.goto('/')
  // The check at start-up found new versions; the settings entry in the sidebar says so.
  const entry = page.getByRole('listitem').filter({ has: page.getByRole('button', { name: '设置', exact: true }) })
  await expect(entry).toContainText('新')

  await page.getByRole('button', { name: '设置', exact: true }).click()
  const versions = page.getByRole('list', { name: '更新' }).getByRole('listitem')
  await expect(versions.nth(0)).toContainText('Lima Desktop')
  await expect(versions.nth(0)).toContainText('最新 9.9.9')
  await expect(versions.nth(0)).toContainText('有新版本')
  await expect(versions.nth(0)).toContainText('/fqix/lima-desktop/releases/tag/v9.9.9')
  await expect(versions.nth(0).getByRole('button', { name: '查看发布页' })).toBeVisible()
  // The app under test runs from a build directory, which cannot replace itself; an installed
  // copy offers to download and install the new version here.
  await expect(versions.nth(0)).toContainText('这是开发构建，不能在应用内升级。')
  await expect(versions.nth(0).getByRole('button', { name: '下载并安装' })).toHaveCount(0)
  await expect(versions.nth(1)).toContainText('当前 2.3.0-fake · 最新 2.4.0')
  await expect(versions.nth(1)).toContainText('brew upgrade lima')
  await expect(page.getByText(/^上次检查：/)).toBeVisible()

  // Checking by hand asks again and ends with the same answer.
  const [request] = await Promise.all([
    page.waitForRequest((req) => req.method() === 'POST'),
    page.getByRole('button', { name: '立即检查' }).click(),
  ])
  expect(request).toBeTruthy()
  await expect(page.getByRole('button', { name: '立即检查' })).toBeEnabled()
  await expect(versions.nth(0)).toContainText('最新 9.9.9')

  // The automatic check is on by default; turning it off is remembered.
  const auto = page.getByRole('switch', { name: /启动时自动检查更新/ })
  await expect(auto).toBeChecked()
  await auto.click()
  await expect(auto).not.toBeChecked()
  await page.reload()
  await page.getByRole('button', { name: '设置', exact: true }).click()
  await expect(page.getByRole('switch', { name: /启动时自动检查更新/ })).not.toBeChecked()
  // What was found before is still shown without asking again.
  await expect(page.getByRole('list', { name: '更新' }).getByRole('listitem').nth(0)).toContainText('最新 9.9.9')

  await page.getByRole('switch', { name: /启动时自动检查更新/ }).click()
  await expect(page.getByRole('switch', { name: /启动时自动检查更新/ })).toBeChecked()
})

test('指定 limactl 的路径：立即生效，无效的路径不会被采用，可以改回自动查找', async ({ page }) => {
  const other = otherLimactl()
  await openPage(page, '设置')
  const inUse = page.locator('dl[aria-label="正在使用"]')
  const apply = page.getByRole('button', { name: '应用', exact: true })

  await page.getByRole('radio', { name: /^指定路径/ }).click()
  const input = page.getByLabel('limactl 的路径')
  // Nothing to apply until a path is given.
  await expect(apply).toBeDisabled()

  // A path that is not a limactl is refused, and the one in use stays.
  await input.fill(tmpPath('no-such-limactl'))
  await apply.click()
  await expect(page.getByText('切换 limactl 失败')).toBeVisible()
  await expect(inUse).toContainText(fakeLimactl)

  await input.fill(other)
  await apply.click()
  await expect(inUse).toContainText(other)
  await expect(inUse).toContainText('指定的')
  await expect(inUse).toContainText('2.9.9-other')
  // The rest of the app follows: the sidebar shows the version of the new limactl.
  await expect(page.getByText('limactl 2.9.9-other').first()).toBeVisible()
  await expect(apply).toBeDisabled()

  // It is remembered across a reload.
  await page.reload()
  await page.getByRole('button', { name: '设置', exact: true }).click()
  await expect(page.getByRole('radio', { name: /^指定路径/ })).toBeChecked()
  await expect(page.getByLabel('limactl 的路径')).toHaveValue(other)

  // Back to finding it automatically.
  await page.getByRole('radio', { name: /^自动查找/ }).click()
  await page.getByRole('button', { name: '应用', exact: true }).click()
  await expect(page.locator('dl[aria-label="正在使用"]')).toContainText('系统里安装的')
  await expect(page.getByText('limactl 2.3.0-fake').first()).toBeVisible()
})
