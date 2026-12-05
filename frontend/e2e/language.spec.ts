import { expect, test, type Page } from '@playwright/test'

// 侧边栏底部的语言菜单；按钮的名称随当前语言变化。
async function chooseLanguage(page: Page, menu: '语言' | 'Language', item: string) {
  await page.getByRole('button', { name: menu, exact: true }).click()
  await page.getByRole('menuitemradio', { name: item, exact: true }).click()
}

test('切换语言：界面立即变化，重新打开后保持，选回"跟随系统"后恢复', async ({ page }) => {
  await page.goto('/')
  await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN')
  await expect(page.getByRole('heading', { name: '实例', exact: true })).toBeVisible()

  await chooseLanguage(page, '语言', 'English')
  await expect(page.locator('html')).toHaveAttribute('lang', 'en')
  await expect(page.getByRole('heading', { name: 'Instances', exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'New instance' }).first()).toBeVisible()
  await expect(page.getByRole('button', { name: '实例', exact: true })).toHaveCount(0)

  // 其他页面和来自后端的文案（诊断页的说明）也是英文。
  await page.getByRole('button', { name: 'Diagnostics', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Diagnostics', exact: true })).toBeVisible()
  await expect(page.getByText('Prune cache', { exact: true })).toBeVisible()

  // 选择记在本地存储里，重新打开后仍然是英文。
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Instances', exact: true })).toBeVisible()

  await chooseLanguage(page, 'Language', 'System default')
  await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN')
  await expect(page.getByRole('heading', { name: '实例', exact: true })).toBeVisible()
})

test.describe('系统语言是英文', () => {
  test.use({ locale: 'en-US' })

  test('没有选过语言时跟随系统；集群向导里后端给的组件说明也是英文', async ({ page }) => {
    await page.goto('/')
    await expect(page.locator('html')).toHaveAttribute('lang', 'en')
    await expect(page.getByRole('heading', { name: 'Instances', exact: true })).toBeVisible()

    await page.getByRole('button', { name: 'Kubernetes', exact: true }).click()
    await page.getByRole('button', { name: 'New cluster' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'New Kubernetes cluster' })
    await dialog.getByLabel('Cluster name').fill('lang-test')
    await dialog.getByRole('button', { name: 'Next', exact: true }).click()
    await dialog.getByRole('button', { name: 'Next', exact: true }).click()
    await expect(dialog.getByText('Network plugin (CNI)', { exact: true })).toBeVisible()
    await expect(dialog.getByText('The default network plugin of the Lima template: a simple VXLAN overlay network')).toBeVisible()
    await dialog.getByRole('button', { name: 'Back', exact: true }).click()
    await dialog.getByRole('button', { name: 'Back', exact: true }).click()
    await dialog.getByRole('button', { name: 'Cancel', exact: true }).click()
    await expect(dialog).toBeHidden()
  })
})

test.describe('系统语言既不是中文也不是英文', () => {
  test.use({ locale: 'fr-FR' })

  test('用英文显示', async ({ page }) => {
    await page.goto('/')
    await expect(page.getByRole('heading', { name: 'Instances', exact: true })).toBeVisible()
  })
})
