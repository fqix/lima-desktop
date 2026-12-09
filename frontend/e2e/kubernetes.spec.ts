import { existsSync } from 'node:fs'
import { expect, test, type Page } from '@playwright/test'
import { addonScript, confirmByTyping, createdTemplate, instanceRow, limactlCalls, openPage, tmpPath } from './support'

// These tests work on one cluster, in order: create with the wizard → membership on the
// instances page → usage notes of the control plane → connect → refresh and node status → no
// sideways scrolling → nodes cannot be renamed after a stop → reset → delete.
test.describe.configure({ mode: 'serial' })

const CLUSTER = 'e2e-k8s'
const API_PORT = '26443'
const REPOSITORY = 'registry.cn-hangzhou.aliyuncs.com/google_containers'
const NODES = [`${CLUSTER}-cp`, `${CLUSTER}-worker-1`, `${CLUSTER}-worker-2`]
// Where the volumes are kept: a directory inside the nodes, mounted from one on the host.
const DATA_DIR = '/data/volumes'
const HOST_DIR = tmpPath('k8s volumes')

function clusterCard(page: Page) {
  return page.locator('[data-slot="card"]').filter({ hasText: CLUSTER })
}

test('向导创建带镜像加速的多节点集群', async ({ page }) => {
  await openPage(page, 'Kubernetes')
  await page.getByRole('button', { name: '新建集群' }).first().click()
  const wizard = page.getByRole('dialog', { name: '新建 Kubernetes 集群' })
  const next = wizard.getByRole('button', { name: '下一步' })

  // Basics. The name is prefilled with one that is free; it can be used as is or changed.
  await expect(wizard.getByLabel('集群名称')).toHaveValue(/^k8s(-\d+)?$/)
  await wizard.getByLabel('集群名称').fill(CLUSTER)
  await wizard.getByLabel('API 端口（宿主机）').fill(API_PORT)
  await next.click()

  // Nodes: a single-node cluster by default.
  await expect(wizard.getByLabel('工作节点数')).toHaveValue('0')
  await wizard.getByLabel('工作节点数').fill('2')
  await next.click()

  // Components: the CNI and the storage stay at their defaults (flannel, local-path).
  await expect(wizard.locator('#component-csi')).toContainText('local-path-provisioner')
  // The storage directories: by default the data stays on each node's own disk, and the wizard
  // says what that means. A system directory is not accepted as the data directory.
  const dataDir = wizard.getByLabel('节点上的数据目录')
  await expect(dataDir).toHaveAttribute('placeholder', '/mnt/local-path')
  await expect(wizard.getByText(/不支持 ReadWriteMany/)).toBeVisible()
  await dataDir.fill('/etc/volumes')
  await expect(wizard.getByText('存储：数据目录必须是绝对路径，只能包含字母、数字和 . _ -，并且不能是系统目录')).toBeVisible()
  await expect(next).toBeDisabled()
  await dataDir.fill(DATA_DIR)
  await expect(next).toBeEnabled()
  // With a host directory the volumes are shared by all nodes.
  await wizard.getByLabel('宿主机目录（可选）').fill(HOST_DIR)
  await expect(wizard.getByText(/任何节点都能读写（支持 ReadWriteMany）/)).toBeVisible()
  await expect(wizard.getByText(/chown 不生效/)).toBeVisible()
  // The registry mirrors are turned on as well.
  await wizard.getByLabel('Kubernetes 核心镜像仓库').click()
  await page.getByRole('option', { name: '阿里云（minikube 国内镜像）' }).click()
  await wizard.getByLabel(/按仓库的镜像代理/).fill('docker.io=https://mirror.gcr.io')
  await next.click()

  // Templates: the generated content already has the image mirror configuration, and can be
  // edited.
  const controlPlane = wizard.getByLabel('控制面模板')
  await expect(controlPlane).toHaveValue(new RegExp(`--image-repository=${REPOSITORY.replaceAll('.', '\\.')}`))
  await expect(controlPlane).toHaveValue(/certs\.d\/docker\.io\/hosts\.toml/)
  await wizard.getByRole('button', { name: '让 limactl 校验' }).click()
  await expect(wizard.getByText('校验通过')).toBeVisible()
  await next.click()

  // Confirmation.
  await expect(wizard.getByText(`数据目录 ${DATA_DIR}，挂载自本机的 ${HOST_DIR}（所有节点共享）`)).toBeVisible()
  await expect(wizard.getByText(`核心镜像仓库 ${REPOSITORY}`)).toBeVisible()
  await expect(wizard.getByText(`https://127.0.0.1:${API_PORT}`)).toBeVisible()
  await wizard.getByRole('button', { name: '创建集群' }).click()
  await expect(wizard).toBeHidden()

  // During the creation the card has a checklist: the steps of the whole process, the one that
  // is running, and how long it has taken.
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
  // Under the current step is the finer-grained progress the VM reports itself.
  await expect(steps.getByRole('progressbar').first()).toBeVisible()

  // On the cluster card the three nodes are created and start running one after another, and the
  // checklist goes away.
  await expect(card).toContainText('3/3 个节点运行中', { timeout: 30_000 })
  for (const node of NODES) {
    await expect(card.getByRole('row').filter({ hasText: node })).toContainText('运行中')
  }
  await expect(card).not.toContainText('创建未完成')
  await expect(steps).toHaveCount(0)

  // The control plane uses the user-v2 network and forwards the API port; the workers are created
  // with the join token.
  const calls = limactlCalls()
  const createOf = (node: string) => calls.find((call) => call.startsWith(`create --name=${node} `)) ?? ''
  expect(createOf(NODES[0])).toContain('--network=lima:user-v2')
  expect(createOf(NODES[0])).toContain(`"hostPort": ${API_PORT}`)
  expect(createOf(NODES[0])).not.toContain('--param=token=')
  for (const worker of NODES.slice(1)) {
    expect(createOf(worker)).toContain('--param=token=abcdef.0123456789abcdef')
    expect(createOf(worker)).toContain('--param=url=https://192.168.104.3:6443')
  }
  // Every node mounts the host directory at the data directory, and local-path is told that the
  // data directory is one filesystem shared by all nodes. The app created the host directory.
  for (const node of NODES) {
    expect(createOf(node)).toContain(`.mounts += [{"location": ${JSON.stringify(HOST_DIR)}, "mountPoint": "${DATA_DIR}", "writable": true}]`)
  }
  expect(addonScript(NODES[0])).toContain(String.raw`\"sharedFileSystemPath\":\"${DATA_DIR}\"`)
  expect(existsSync(HOST_DIR)).toBe(true)
  // The image mirrors are in the templates that were actually handed to limactl, and the workers
  // have the containerd mirror configuration too.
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

test('控制面的实例页不照搬模板里连不上的 kubeconfig，而是指向集群', async ({ page }) => {
  await openPage(page, '实例')
  await instanceRow(page, NODES[0]).getByRole('button', { name: NODES[0], exact: true }).click()

  // The template points at the kubeconfig in the instance directory, which names port 6443 of
  // the VM instead of the API port on the host.
  const notes = page.locator('section').filter({ hasText: '使用提示' })
  await expect(notes).toContainText(`集群 ${CLUSTER} 的控制面`)
  await expect(notes).toContainText('请到集群页点「连接」')
  await expect(page.getByRole('main')).not.toContainText('copied-from-guest')

  await notes.getByRole('button', { name: `打开集群 ${CLUSTER}` }).click()
  await expect(clusterCard(page).getByRole('button', { name: '连接' })).toBeVisible()
})

test('连接对话框给出 kubeconfig 和 API 地址', async ({ page }) => {
  await openPage(page, 'Kubernetes')
  await clusterCard(page).getByRole('button', { name: '连接' }).click()

  const dialog = page.getByRole('dialog', { name: `连接集群 ${CLUSTER}` })
  // The port in the kubeconfig has been changed from 6443 to the API port on the host.
  await expect(dialog.getByText(`https://127.0.0.1:${API_PORT}`).first()).toBeVisible()
  // The file is in the directory of the app inside the Lima home.
  await expect(dialog.getByText(new RegExp(`\\.lima/_desktop/kubeconfigs/${CLUSTER}\\.yaml`)).first()).toBeVisible()
  await expect(dialog).not.toContainText('127.0.0.1:6443')
  await dialog.getByRole('button', { name: '关闭' }).first().click()
  await expect(dialog).toBeHidden()
})

test('刷新按钮重新读取状态，并能查看节点状态', async ({ page }) => {
  await openPage(page, 'Kubernetes')
  const card = clusterCard(page)
  await expect(card).toContainText('3/3 个节点运行中')

  // Clicking refresh sends a query to the backend, and does not just repaint the UI.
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

test('实例页和集群页在窗口的最小和默认宽度下都不出现横向滚动', async ({ page }) => {
  // 900 is the smallest width the window can have and 1100 the one it opens with (main.go). The
  // rows of cluster nodes are the widest there are: a name, the cluster they belong to, and all
  // the buttons of a running instance.
  for (const width of [900, 1100]) {
    await page.setViewportSize({ width, height: 680 })
    for (const name of ['实例', 'Kubernetes'] as const) {
      await openPage(page, name)
      await expect(page.getByRole('row').filter({ hasText: NODES[2] })).toContainText('运行中')
      // Nothing in the page is wider than the box it is shown in, whether that box would scroll
      // or cut it off. Text that is shortened with an ellipsis on purpose does not count.
      const overflowing = await page.evaluate(() =>
        [...document.querySelectorAll('main *')]
          .filter((element) => {
            const overflow = getComputedStyle(element).overflowX
            return (
              overflow !== 'visible' &&
              element.clientWidth > 4 &&
              element.scrollWidth > element.clientWidth + 1 &&
              !element.classList.contains('truncate')
            )
          })
          .map((element) => `${element.getAttribute('data-slot') ?? element.tagName} ${element.clientWidth} < ${element.scrollWidth}`),
      )
      expect(overflowing, `${name} page at ${width}px`).toEqual([])
    }
  }
  // The SSH column of the instance list is left out where there is no room for it; copying the
  // SSH command stays in the menu of the row.
  await page.setViewportSize({ width: 900, height: 680 })
  await openPage(page, '实例')
  await expect(page.getByRole('columnheader', { name: 'SSH' })).toBeHidden()
  await instanceRow(page, NODES[0]).getByRole('button', { name: `${NODES[0]} 的更多操作` }).click()
  await expect(page.getByRole('menuitem', { name: '复制 SSH 命令' })).toBeVisible()
  await page.keyboard.press('Escape')
  await page.setViewportSize({ width: 1100, height: 680 })
  await expect(page.getByRole('columnheader', { name: 'SSH' })).toBeVisible()
})

test('集群的节点不能在实例页重命名', async ({ page }) => {
  // A running instance cannot be renamed anyway, so the cluster is stopped first; only then does
  // it show that the restriction comes from "belongs to a cluster".
  await openPage(page, 'Kubernetes')
  const card = clusterCard(page)
  await card.getByRole('button', { name: '停止', exact: true }).click()
  await expect(card).toContainText('0/3 个节点运行中', { timeout: 30_000 })

  await page.getByRole('button', { name: '实例', exact: true }).click()
  await instanceRow(page, NODES[1]).getByRole('button', { name: `${NODES[1]} 的更多操作` }).click()
  // "Clone…" in the same menu is enabled, which shows that the instance is stopped and no other
  // operation is running.
  await expect(page.getByRole('menuitem', { name: '克隆…' })).toBeEnabled()
  await expect(page.getByRole('menuitem', { name: '重命名…' })).toBeDisabled()
  await page.keyboard.press('Escape')
})

test('重置集群要输入名称确认，按原来的设置重建', async ({ page }) => {
  // The cluster was stopped by the test before; a reset does not need it to be running.
  await openPage(page, 'Kubernetes')
  const card = clusterCard(page)
  await expect(card).toContainText('0/3 个节点运行中')
  const before = limactlCalls().length

  await card.getByRole('button', { name: `集群 ${CLUSTER} 的更多操作` }).click()
  await page.getByRole('menuitem', { name: '重置集群…' }).click()
  await expect(page.getByRole('alertdialog')).toContainText('集群的 3 台虚拟机和它们的磁盘会全部删除，再按原来的设置')
  await confirmByTyping(page, CLUSTER, '重置集群')

  // The checklist: delete everything, then the steps of a creation.
  const steps = card.getByRole('list', { name: '操作进度' })
  await expect(steps.getByRole('listitem')).toContainText([
    '删除集群的全部实例',
    `创建并启动控制面 ${NODES[0]}`,
    '安装存储（CSI）组件',
    '向控制面申请加入令牌',
    '创建并加入 2 个工作节点',
  ])
  await expect(card).toContainText(/重置中 · 已用时 \d+:\d{2}/)

  // Once it is through the cluster is complete and running, with the nodes it had.
  await expect(card).toContainText('3/3 个节点运行中', { timeout: 30_000 })
  for (const node of NODES) {
    await expect(card.getByRole('row').filter({ hasText: node })).toContainText('运行中')
  }
  await expect(card).not.toContainText('未完成')
  await expect(card.getByText('上一次操作失败')).toHaveCount(0)
  await expect(steps).toHaveCount(0)

  // Every node was deleted before the control plane was created again, and the nodes were
  // created from the settings of the cluster: the API port, the volume directory, the template
  // with the image mirrors.
  const calls = limactlCalls().slice(before)
  const createOf = (node: string) => calls.findIndex((call) => call.startsWith(`create --name=${node} `))
  for (const node of NODES) {
    const deleted = calls.findIndex((call) => call.startsWith('delete ') && call.endsWith(` ${node}`))
    expect(deleted).toBeGreaterThanOrEqual(0)
    expect(deleted).toBeLessThan(createOf(NODES[0]))
  }
  expect(calls[createOf(NODES[0])]).toContain(`"hostPort": ${API_PORT}`)
  for (const node of NODES) {
    expect(calls[createOf(node)]).toContain(`"mountPoint": "${DATA_DIR}"`)
    expect(createdTemplate(node)).toContain('[host."https://mirror.gcr.io"]')
  }
  expect(createdTemplate(NODES[0])).toContain(`imageRepository: "${REPOSITORY}"`)
  for (const worker of NODES.slice(1)) {
    expect(calls[createOf(worker)]).toContain('--param=token=abcdef.0123456789abcdef')
  }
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
