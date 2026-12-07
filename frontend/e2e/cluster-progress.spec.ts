import { expect, test } from '@playwright/test'
import { confirmByTyping, limactlCalls, openPage } from './support'

// The fake limactl makes instances with e2e-fail in their name fail to start (see start in
// fake/limactl).
const CLUSTER = 'e2e-fail'
const CONTROL_PLANE = `${CLUSTER}-cp`

test('创建失败后，步骤清单标出停在哪一步，并能直接去看那台虚拟机的日志', async ({ page }) => {
  await openPage(page, 'Kubernetes')
  await page.getByRole('button', { name: '新建集群' }).first().click()
  const wizard = page.getByRole('dialog', { name: '新建 Kubernetes 集群' })
  const next = wizard.getByRole('button', { name: '下一步' })
  await wizard.getByLabel('集群名称').fill(CLUSTER)
  await next.click()
  await wizard.getByLabel('工作节点数').fill('1')
  await next.click()
  await next.click()
  await next.click()
  await wizard.getByRole('button', { name: '创建集群' }).click()
  await expect(wizard).toBeHidden()

  const card = page.locator('[data-slot="card"]').filter({ hasText: CLUSTER })
  await expect(card.getByText('上一次操作失败')).toBeVisible({ timeout: 30_000 })
  await expect(card).toContainText('创建未完成')

  // The checklist stays: the steps before are done, the control plane step failed, and the ones
  // after it did not run.
  const items = card.getByRole('list', { name: '操作进度' }).getByRole('listitem')
  await expect(items).toHaveCount(5)
  await expect(items.nth(0)).toHaveAttribute('data-state', 'done')
  await expect(items.nth(1)).toHaveAttribute('data-state', 'failed')
  await expect(items.nth(1)).toContainText(`创建并启动控制面 ${CONTROL_PLANE}`)
  await expect(items.nth(2)).toHaveAttribute('data-state', 'pending')
  await expect(items.nth(3)).toHaveAttribute('data-state', 'pending')
  await expect(items.nth(4)).toHaveAttribute('data-state', 'pending')
  // The operation has ended: no more timer, and no progress bar.
  await expect(card).not.toContainText('已用时')
  await expect(card.getByRole('progressbar')).toHaveCount(0)

  // Jump from the failed step straight to the logs of that VM.
  await items.nth(1).getByRole('button', { name: '查看日志' }).click()
  await expect(page.getByRole('tab', { name: '日志' })).toHaveAttribute('aria-selected', 'true')
  await expect(page.getByText('the guest did not come up').first()).toBeVisible()

  // Clean up: delete this cluster so that other tests are not affected.
  await page.getByRole('button', { name: 'Kubernetes', exact: true }).click()
  await card.getByRole('button', { name: `集群 ${CLUSTER} 的更多操作` }).click()
  await page.getByRole('menuitem', { name: '删除集群…' }).click()
  await confirmByTyping(page, CLUSTER, '删除集群')
  await expect(card).toHaveCount(0, { timeout: 30_000 })
})

test('向导里什么都不改，就能建出一个带默认存储的单节点集群', async ({ page }) => {
  await openPage(page, 'Kubernetes')
  await page.getByRole('button', { name: '新建集群' }).first().click()
  const wizard = page.getByRole('dialog', { name: '新建 Kubernetes 集群' })
  const next = wizard.getByRole('button', { name: '下一步' })

  // The prefilled name is selected, so it can be replaced by typing; here it is kept.
  const nameInput = wizard.getByLabel('集群名称')
  const name = await nameInput.inputValue()
  expect(name).toMatch(/^k8s(-\d+)?$/)
  await expect(nameInput).toBeFocused()
  expect(await nameInput.evaluate((input: HTMLInputElement) => input.selectionEnd! - input.selectionStart!)).toBe(name.length)

  for (let step = 0; step < 4; step++) {
    await next.click()
  }
  await wizard.getByRole('button', { name: '创建集群' }).click()
  await expect(wizard).toBeHidden()

  // No worker steps in the checklist: the control plane, then the storage component.
  const card = page.locator('[data-slot="card"]').filter({ hasText: `${name}-cp` })
  const steps = card.getByRole('list', { name: '操作进度' })
  await expect(steps.getByRole('listitem')).toContainText(['准备', `创建并启动控制面 ${name}-cp`, '安装存储（CSI）组件'])
  await expect(card).toContainText('1/1 个节点运行中', { timeout: 30_000 })
  await expect(card).not.toContainText('创建未完成')
  await expect(steps).toHaveCount(0)

  // The storage component was installed on the control plane, and no worker was created.
  const calls = limactlCalls()
  expect(calls.filter((call) => call.startsWith(`shell ${name}-cp `) && call.includes('bash -s')).length).toBeGreaterThan(0)
  expect(calls.filter((call) => call.startsWith(`create --name=${name}-worker-`))).toHaveLength(0)

  // Clean up.
  await card.getByRole('button', { name: `集群 ${name} 的更多操作` }).click()
  await page.getByRole('menuitem', { name: '删除集群…' }).click()
  await confirmByTyping(page, name, '删除集群')
  await expect(card).toHaveCount(0, { timeout: 30_000 })
})

test('创建中断后可以继续：补上没做完的步骤，集群变成可用', async ({ page }) => {
  // The fake limactl makes e2e-flaky-cp fail its first start and succeed the second time.
  const name = 'e2e-flaky'
  const nodes = [`${name}-cp`, `${name}-worker-1`]

  await openPage(page, 'Kubernetes')
  await page.getByRole('button', { name: '新建集群' }).first().click()
  const wizard = page.getByRole('dialog', { name: '新建 Kubernetes 集群' })
  const next = wizard.getByRole('button', { name: '下一步' })
  await wizard.getByLabel('集群名称').fill(name)
  await next.click()
  await wizard.getByLabel('工作节点数').fill('1')
  await next.click()
  await next.click()
  await next.click()
  await wizard.getByRole('button', { name: '创建集群' }).click()
  await expect(wizard).toBeHidden()

  const card = page.locator('[data-slot="card"]').filter({ hasText: name })
  await expect(card.getByText('上一次操作失败')).toBeVisible({ timeout: 30_000 })
  await expect(card).toContainText('创建未完成')

  // Resume: the checklist lists only what is left to do: start the control plane, install the
  // storage component that is selected by default, then create the worker that was never created.
  await card.getByRole('button', { name: '继续创建' }).click()
  const steps = card.getByRole('list', { name: '操作进度' })
  await expect(steps.getByRole('listitem')).toContainText([
    `启动控制面 ${nodes[0]}`,
    '安装存储（CSI）组件',
    '向控制面申请加入令牌',
    `创建并加入 1 个工作节点：${nodes[1]}`,
  ])
  // It cannot be clicked again while it is running.
  await expect(card.getByRole('button', { name: '继续创建' })).toHaveCount(0)

  // Once it is through, the cluster is complete: both nodes are running, and the mark, the error
  // and the button are gone.
  await expect(card).toContainText('2/2 个节点运行中', { timeout: 30_000 })
  await expect(card).not.toContainText('创建未完成')
  await expect(card.getByText('上一次操作失败')).toHaveCount(0)
  await expect(steps).toHaveCount(0)
  await expect(card.getByRole('button', { name: '继续创建' })).toHaveCount(0)

  // The worker was only created this time; the control plane was not recreated, just started
  // once more.
  const calls = limactlCalls()
  expect(calls.filter((call) => call.startsWith(`create --name=${nodes[0]} `))).toHaveLength(1)
  expect(calls.filter((call) => call.startsWith(`create --name=${nodes[1]} `))).toHaveLength(1)
  expect(calls.filter((call) => call === `start --timeout=30m0s ${nodes[0]}`)).toHaveLength(2)

  // Clean up.
  await card.getByRole('button', { name: `集群 ${name} 的更多操作` }).click()
  await page.getByRole('menuitem', { name: '删除集群…' }).click()
  await confirmByTyping(page, name, '删除集群')
  await expect(card).toHaveCount(0, { timeout: 30_000 })
})
