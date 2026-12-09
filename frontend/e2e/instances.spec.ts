import { expect, test } from '@playwright/test'
import { confirmByTyping, instanceRow, limactlCalls, openPage } from './support'

// These tests work on one instance, in order: create → stop and start → details and terminal →
// delete.
test.describe.configure({ mode: 'serial' })

const NAME = 'e2e-web'

test('新建向导：从模板创建并启动实例', async ({ page }) => {
  await openPage(page, '实例')
  await page.getByRole('button', { name: '新建实例' }).first().click()
  const wizard = page.getByRole('dialog', { name: '新建实例' })

  // Step 1: name and template. With an invalid name the next step cannot be reached.
  const next = wizard.getByRole('button', { name: '下一步' })
  await wizard.getByLabel('实例名称').fill('-bad name')
  await expect(next).toBeDisabled()
  await wizard.getByLabel('实例名称').fill(NAME)

  await wizard.getByRole('tab', { name: '容器引擎' }).click()
  await expect(wizard.getByRole('option')).toHaveCount(1)
  await wizard.getByRole('option', { name: /^docker/ }).click()
  await expect(wizard.getByText('已选：docker')).toBeVisible()
  await next.click()

  // Step 2: size.
  await wizard.getByLabel('CPU 核数').fill('2')
  await wizard.getByLabel('内存（GiB）').fill('2')
  await wizard.getByLabel('磁盘（GiB）').fill('20')
  await next.click()

  // Step 3: mounts and networks, left at their defaults.
  await next.click()

  // Step 4: the confirmation page sums up the choices, and can have limactl validate them first.
  await expect(wizard.getByRole('definition').filter({ hasText: NAME })).toBeVisible()
  await wizard.getByRole('button', { name: '让 limactl 校验模板和参数' }).click()
  await expect(wizard.getByText('校验通过')).toBeVisible()
  await expect(wizard.getByRole('checkbox', { name: /创建后立即启动/ })).toBeChecked()
  await wizard.getByRole('button', { name: '创建并启动' }).click()
  await expect(wizard).toBeHidden()

  // The instance appears in the list, becomes running once it has started, and shows its SSH
  // address.
  const row = instanceRow(page, NAME)
  await expect(row).toContainText('运行中')
  await expect(row).toContainText('2 CPU')
  await expect(row).toContainText('127.0.0.1:60022')
  await expect(page.getByText(`${NAME} 已创建并启动`)).toBeVisible()

  // What was filled in became the arguments of limactl as it is.
  const calls = limactlCalls()
  const create = calls.find((call) => call.startsWith(`create --name=${NAME}`))
  expect(create).toBeDefined()
  expect(create).toContain('--cpus=2')
  expect(create).toContain('--memory=2')
  expect(create).toContain('--disk=20')
  expect(create).toMatch(/ template:docker$/)
  expect(calls.some((call) => /^start .*e2e-web$/.test(call))).toBe(true)
})

test('新建向导：自定义 YAML 校验不通过时显示 limactl 的原因', async ({ page }) => {
  await openPage(page, '实例')
  await page.getByRole('button', { name: '新建实例' }).first().click()
  const wizard = page.getByRole('dialog', { name: '新建实例' })
  const next = wizard.getByRole('button', { name: '下一步' })

  await wizard.getByLabel('实例名称').fill('e2e-broken')
  await wizard.getByRole('tab', { name: '自定义 YAML' }).click()
  await wizard.getByRole('tabpanel').getByRole('textbox').fill('# e2e-invalid\ncpus: 1\n')
  await next.click()
  await next.click()
  await next.click()

  await wizard.getByRole('button', { name: '让 limactl 校验模板和参数' }).click()
  await expect(wizard.getByText('校验没有通过')).toBeVisible()
  await expect(wizard.getByText('field `images` must be set')).toBeVisible()

  // Giving up on the creation should leave no instance behind.
  await page.keyboard.press('Escape')
  await expect(wizard).toBeHidden()
  await expect(instanceRow(page, 'e2e-broken')).toHaveCount(0)
})

test('停止后再启动，状态实时更新', async ({ page }) => {
  await openPage(page, '实例')
  const row = instanceRow(page, NAME)

  await row.getByRole('button', { name: '停止', exact: true }).click()
  await expect(row).toContainText('已停止')
  // A stopped instance has no SSH address and cannot open a terminal.
  await expect(row).not.toContainText('127.0.0.1:60022')
  await expect(row.getByRole('button', { name: '终端' })).toHaveCount(0)

  await row.getByRole('button', { name: '启动', exact: true }).click()
  await expect(row).toContainText('运行中')
  await expect(row.getByRole('button', { name: '终端' })).toBeVisible()
})

test('详情面板：模板的使用提示、日志与内嵌终端', async ({ page }) => {
  await openPage(page, '实例')
  await instanceRow(page, NAME).getByRole('button', { name: NAME, exact: true }).click()

  // The usage notes of the template are shown as they are.
  const notes = page.locator('section').filter({ hasText: '使用提示' })
  await expect(notes).toContainText('来自实例的模板')
  await expect(notes).toContainText(`docker context create lima-${NAME}`)

  await page.getByRole('tab', { name: '日志' }).click()
  await expect(page.getByText(/READY\. Run/).first()).toBeVisible()

  await page.getByRole('tab', { name: '终端' }).click()
  const terminal = page.locator('.xterm')
  await expect(terminal).toContainText(`Welcome to the fake shell of ${NAME}`)
  await terminal.click()
  await page.keyboard.type('uname -a')
  await page.keyboard.press('Enter')
  await expect(terminal).toContainText('fake output for: uname -a')
})

test('保护后不能删除，取消保护并输入名称确认后删除', async ({ page }) => {
  await openPage(page, '实例')
  const row = instanceRow(page, NAME)
  const more = row.getByRole('button', { name: `${NAME} 的更多操作` })

  await row.getByRole('button', { name: '停止', exact: true }).click()
  await expect(row).toContainText('已停止')

  await more.click()
  await page.getByRole('menuitem', { name: '保护（禁止删除）' }).click()
  await expect(row).toContainText('受保护')
  await more.click()
  await expect(page.getByRole('menuitem', { name: '删除…' })).toBeDisabled()
  await page.getByRole('menuitem', { name: '取消保护' }).click()
  await expect(row).not.toContainText('受保护')

  await more.click()
  await page.getByRole('menuitem', { name: '删除…' }).click()
  await confirmByTyping(page, NAME, '删除')
  await expect(row).toHaveCount(0)
  expect(limactlCalls().some((call) => /^delete .*e2e-web$/.test(call))).toBe(true)
})
