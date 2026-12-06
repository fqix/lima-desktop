import { expect, test } from '@playwright/test'
import { confirmByTyping, openPage } from './support'

// 假 limactl 让名字里带 e2e-fail 的实例启动失败（见 fake/limactl 的 start）。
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

  // 清单还在：前面的步骤完成了，控制面那一步失败，后面的没有执行。
  const items = card.getByRole('list', { name: '操作进度' }).getByRole('listitem')
  await expect(items).toHaveCount(4)
  await expect(items.nth(0)).toHaveAttribute('data-state', 'done')
  await expect(items.nth(1)).toHaveAttribute('data-state', 'failed')
  await expect(items.nth(1)).toContainText(`创建并启动控制面 ${CONTROL_PLANE}`)
  await expect(items.nth(2)).toHaveAttribute('data-state', 'pending')
  await expect(items.nth(3)).toHaveAttribute('data-state', 'pending')
  // 操作已经结束，不再计时，也没有进度条。
  await expect(card).not.toContainText('已用时')
  await expect(card.getByRole('progressbar')).toHaveCount(0)

  // 从出错的那一步直接跳到这台虚拟机的日志。
  await items.nth(1).getByRole('button', { name: '查看日志' }).click()
  await expect(page.getByRole('tab', { name: '日志' })).toHaveAttribute('aria-selected', 'true')
  await expect(page.getByText('the guest did not come up').first()).toBeVisible()

  // 收尾：删掉这个集群，不影响其他用例。
  await page.getByRole('button', { name: 'Kubernetes', exact: true }).click()
  await card.getByRole('button', { name: `集群 ${CLUSTER} 的更多操作` }).click()
  await page.getByRole('menuitem', { name: '删除集群…' }).click()
  await confirmByTyping(page, CLUSTER, '删除集群')
  await expect(card).toHaveCount(0, { timeout: 30_000 })
})
