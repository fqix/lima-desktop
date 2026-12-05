import { existsSync, readFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, type Locator, type Page } from '@playwright/test'

const here = path.dirname(fileURLToPath(import.meta.url))
// 与 server.mjs 里的 FAKE_LIMA_ROOT 一致。
const fakeState = path.join(here, '.tmp', 'lima', 'state')

// limactlCalls 返回假 limactl 到目前为止收到的调用（每次一行参数，已去掉 --tty=false）。
export function limactlCalls(): string[] {
  const file = path.join(fakeState, 'calls.log')
  if (!existsSync(file)) {
    return []
  }
  return readFileSync(file, 'utf8')
    .split('\n')
    .filter(Boolean)
    .map((line) => line.replace(/^--tty=false /, ''))
}

// createdTemplate 返回创建实例时经标准输入交给 limactl 的模板内容。
export function createdTemplate(instance: string): string {
  return readFileSync(path.join(fakeState, `${instance}.create.yaml`), 'utf8')
}

// openPage 打开应用并切到侧边栏里的某一页。
export async function openPage(page: Page, name: '实例' | 'Kubernetes' | '磁盘' | '网络' | '诊断与维护') {
  await page.goto('/')
  await page.getByRole('button', { name, exact: true }).click()
  await expect(page.getByRole('heading', { name, exact: true })).toBeVisible()
}

// instanceRow 返回实例列表里某个实例所在的行。
export function instanceRow(page: Page, name: string): Locator {
  return page.getByRole('row').filter({ has: page.getByRole('button', { name, exact: true }) })
}

// confirmByTyping 处理"输入名称以确认"的对话框：没输对之前确认按钮必须是禁用的。
export async function confirmByTyping(page: Page, text: string, confirmLabel: string) {
  const dialog = page.getByRole('alertdialog')
  const confirm = dialog.getByRole('button', { name: confirmLabel, exact: true })
  await expect(confirm).toBeDisabled()
  await dialog.getByRole('textbox').fill(text)
  await confirm.click()
  await expect(dialog).toBeHidden()
}
