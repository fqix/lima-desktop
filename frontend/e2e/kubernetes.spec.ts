import { expect, test, type Page } from '@playwright/test'
import { confirmByTyping, createdTemplate, instanceRow, limactlCalls, openPage } from './support'

// 这一组测试围绕同一个集群依次进行：向导创建 → 实例页的归属 → 连接 → 刷新与节点状态 → 停止后不能重命名节点 → 删除。
test.describe.configure({ mode: 'serial' })

const CLUSTER = 'e2e-k8s'
const API_PORT = '26443'
const REPOSITORY = 'registry.cn-hangzhou.aliyuncs.com/google_containers'
const NODES = [`${CLUSTER}-cp`, `${CLUSTER}-worker-1`, `${CLUSTER}-worker-2`]

function clusterCard(page: Page) {
  return page.locator('[data-slot="card"]').filter({ hasText: CLUSTER })
}

test('向导创建带镜像加速的多节点集群', async ({ page }) => {
  await openPage(page, 'Kubernetes')
  await page.getByRole('button', { name: '新建集群' }).first().click()
  const wizard = page.getByRole('dialog', { name: '新建 Kubernetes 集群' })
  const next = wizard.getByRole('button', { name: '下一步' })

  // 基本信息
  // The name is prefilled with one that is free; it can be used as is or changed.
  await expect(wizard.getByLabel('集群名称')).toHaveValue(/^k8s(-\d+)?$/)
  await wizard.getByLabel('集群名称').fill(CLUSTER)
  await wizard.getByLabel('API 端口（宿主机）').fill(API_PORT)
  await next.click()

  // Nodes: a single-node cluster by default.
  await expect(wizard.getByLabel('工作节点数')).toHaveValue('0')
  await wizard.getByLabel('工作节点数').fill('2')
  await next.click()

  // Components: the CNI and the storage stay at their defaults (flannel, local-path); only the
  // registry mirrors are turned on.
  await expect(wizard.locator('#component-csi')).toContainText('local-path-provisioner')
  await expect(wizard.getByText('/opt/local-path-provisioner')).toBeVisible()
  await wizard.getByLabel('Kubernetes 核心镜像仓库').click()
  await page.getByRole('option', { name: '阿里云（minikube 国内镜像）' }).click()
  await wizard.getByLabel(/按仓库的镜像代理/).fill('docker.io=https://mirror.gcr.io')
  await next.click()

  // 模板：生成的内容已经带上镜像加速的配置，并且可以编辑。
  const controlPlane = wizard.getByLabel('控制面模板')
  await expect(controlPlane).toHaveValue(new RegExp(`--image-repository=${REPOSITORY.replaceAll('.', '\\.')}`))
  await expect(controlPlane).toHaveValue(/certs\.d\/docker\.io\/hosts\.toml/)
  await wizard.getByRole('button', { name: '让 limactl 校验' }).click()
  await expect(wizard.getByText('校验通过')).toBeVisible()
  await next.click()

  // 确认
  await expect(wizard.getByText(`核心镜像仓库 ${REPOSITORY}`)).toBeVisible()
  await expect(wizard.getByText(`https://127.0.0.1:${API_PORT}`)).toBeVisible()
  await wizard.getByRole('button', { name: '创建集群' }).click()
  await expect(wizard).toBeHidden()

  // 创建期间，卡片上有步骤清单：整个流程有哪几步，现在在哪一步，已经用了多久。
  const card = clusterCard(page)
  const steps = card.getByRole('list', { name: '操作进度' })
  await expect(steps).toBeVisible()
  await expect(steps.getByRole('listitem')).toContainText([
    '准备',
    `创建并启动控制面 ${NODES[0]}`,
    '安装存储（CSI）组件',
    '向控制面申请加入令牌',
    `创建并加入 2 个工作节点：${NODES[1]}、${NODES[2]}`,
  ])
  await expect(card).toContainText(/创建中 · 已用时 \d+:\d{2}/)
  // 当前步骤下面是虚拟机自己报告的细分进展。
  await expect(steps.getByRole('progressbar').first()).toBeVisible()

  // 集群卡片上三个节点依次建好并运行，清单随之消失。
  await expect(card).toContainText('3/3 个节点运行中', { timeout: 30_000 })
  for (const node of NODES) {
    await expect(card.getByRole('row').filter({ hasText: node })).toContainText('运行中')
  }
  await expect(card).not.toContainText('创建未完成')
  await expect(steps).toHaveCount(0)

  // 控制面走 user-v2 网络并转发 API 端口；工作节点带着加入令牌创建。
  const calls = limactlCalls()
  const createOf = (node: string) => calls.find((call) => call.startsWith(`create --name=${node} `)) ?? ''
  expect(createOf(NODES[0])).toContain('--network=lima:user-v2')
  expect(createOf(NODES[0])).toContain(`"hostPort": ${API_PORT}`)
  expect(createOf(NODES[0])).not.toContain('--param=token=')
  for (const worker of NODES.slice(1)) {
    expect(createOf(worker)).toContain('--param=token=abcdef.0123456789abcdef')
    expect(createOf(worker)).toContain('--param=url=https://192.168.104.3:6443')
  }
  // 镜像加速写进了实际交给 limactl 的模板，工作节点也有 containerd 的代理配置。
  expect(createdTemplate(NODES[0])).toContain(`imageRepository: "${REPOSITORY}"`)
  for (const node of NODES) {
    expect(createdTemplate(node)).toContain('[host."https://mirror.gcr.io"]')
  }
})

test('实例页标出虚拟机所属的集群', async ({ page }) => {
  await openPage(page, '实例')
  await expect(instanceRow(page, NODES[0])).toContainText(`${CLUSTER} · 控制面`)
  await expect(instanceRow(page, NODES[1])).toContainText(`${CLUSTER} · 工作节点`)
})

test('连接对话框给出 kubeconfig 和 API 地址', async ({ page }) => {
  await openPage(page, 'Kubernetes')
  await clusterCard(page).getByRole('button', { name: '连接' }).click()

  const dialog = page.getByRole('dialog', { name: `连接集群 ${CLUSTER}` })
  // kubeconfig 里的端口已经从 6443 改成宿主机上的 API 端口。
  await expect(dialog.getByText(`https://127.0.0.1:${API_PORT}`).first()).toBeVisible()
  await expect(dialog.getByText(new RegExp(`kubeconfigs/${CLUSTER}\\.yaml`)).first()).toBeVisible()
  await expect(dialog).not.toContainText('127.0.0.1:6443')
  await dialog.getByRole('button', { name: '关闭' }).first().click()
  await expect(dialog).toBeHidden()
})

test('刷新按钮重新读取状态，并能查看节点状态', async ({ page }) => {
  await openPage(page, 'Kubernetes')
  const card = clusterCard(page)
  await expect(card).toContainText('3/3 个节点运行中')

  // 点刷新会向后端发起查询，而不是只重绘界面。
  const [request] = await Promise.all([
    page.waitForRequest((req) => req.method() === 'POST' && req.url().includes('/wails/')),
    page.getByRole('button', { name: '刷新' }).click(),
  ])
  expect(request.failure()).toBeNull()
  await expect(card).toContainText('3/3 个节点运行中')

  await card.getByRole('button', { name: `集群 ${CLUSTER} 的更多操作` }).click()
  await page.getByRole('menuitem', { name: '查看节点状态' }).click()
  const output = page.getByRole('dialog')
  for (const node of NODES) {
    await expect(output).toContainText(`lima-${node} Ready`)
  }
})

test('集群的节点不能在实例页重命名', async ({ page }) => {
  // 运行中的实例本来就不能重命名，所以先把集群停掉，才能看出限制来自"属于集群"。
  await openPage(page, 'Kubernetes')
  const card = clusterCard(page)
  await card.getByRole('button', { name: '停止', exact: true }).click()
  await expect(card).toContainText('0/3 个节点运行中', { timeout: 30_000 })

  await page.getByRole('button', { name: '实例', exact: true }).click()
  await instanceRow(page, NODES[1]).getByRole('button', { name: `${NODES[1]} 的更多操作` }).click()
  // 同一个菜单里的"克隆…"可用，说明实例已经停止而且没有别的操作在进行。
  await expect(page.getByRole('menuitem', { name: '克隆…' })).toBeEnabled()
  await expect(page.getByRole('menuitem', { name: '重命名…' })).toBeDisabled()
  await page.keyboard.press('Escape')
})

test('删除集群要输入名称确认，虚拟机一并删除', async ({ page }) => {
  await openPage(page, 'Kubernetes')
  const card = clusterCard(page)
  await card.getByRole('button', { name: `集群 ${CLUSTER} 的更多操作` }).click()
  await page.getByRole('menuitem', { name: '删除集群…' }).click()
  await confirmByTyping(page, CLUSTER, '删除集群')

  await expect(card).toHaveCount(0, { timeout: 30_000 })
  const calls = limactlCalls()
  for (const node of NODES) {
    expect(calls.some((call) => call.startsWith('delete ') && call.endsWith(` ${node}`))).toBe(true)
  }

  await page.getByRole('button', { name: '实例', exact: true }).click()
  await expect(page.getByRole('heading', { name: '实例', exact: true })).toBeVisible()
  for (const node of NODES) {
    await expect(instanceRow(page, node)).toHaveCount(0)
  }
})
