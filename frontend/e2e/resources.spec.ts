import { expect, test } from '@playwright/test'
import { confirmByTyping, limactlCalls, openPage } from './support'

test('磁盘：新建后出现在列表里，输入名称确认后删除', async ({ page }) => {
  const disk = 'e2e-data'
  await openPage(page, '磁盘')

  await page.getByRole('button', { name: '新建磁盘' }).first().click()
  const dialog = page.getByRole('dialog', { name: '新建磁盘' })
  await dialog.getByLabel('名称').fill(disk)
  await dialog.getByLabel('容量').fill('10GiB')
  await dialog.getByRole('button', { name: '创建', exact: true }).click()
  await expect(dialog).toBeHidden()

  const row = page.getByRole('row').filter({ hasText: disk })
  await expect(row).toBeVisible()
  expect(limactlCalls().some((call) => call.startsWith('disk create --size=10GiB') && call.endsWith(` ${disk}`))).toBe(true)

  await row.getByRole('button', { name: `${disk} 的操作` }).click()
  await page.getByRole('menuitem', { name: '删除…' }).click()
  await confirmByTyping(page, disk, '删除')
  await expect(row).toHaveCount(0)
})

test('网络页列出 Lima 的网络', async ({ page }) => {
  await openPage(page, '网络')
  await expect(page.getByRole('row').filter({ hasText: 'user-v2' })).toBeVisible()
  await expect(page.getByRole('row').filter({ hasText: 'shared' }).first()).toBeVisible()
})

test('诊断页显示 limactl 的版本', async ({ page }) => {
  await openPage(page, '诊断与维护')
  await expect(page.getByText('limactl 2.3.0-fake').first()).toBeVisible()
})
