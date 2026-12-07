import { existsSync, readFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, type Locator, type Page } from '@playwright/test'

const here = path.dirname(fileURLToPath(import.meta.url))
// Same as FAKE_LIMA_ROOT in server.mjs.
const fakeState = path.join(here, '.tmp', 'lima', 'state')

// limactlCalls returns the calls the fake limactl has received so far (one line of arguments
// per call, without --tty=false).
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

// tmpPath returns a path inside the directory that server.mjs wipes before every run.
export function tmpPath(...parts: string[]): string {
  return path.join(here, '.tmp', ...parts)
}

// addonScript returns the latest component install script that was run in the instance.
export function addonScript(instance: string): string {
  return readFileSync(path.join(fakeState, `${instance}.addon.sh`), 'utf8')
}

// createdTemplate returns the template content that was handed to limactl on standard input
// when the instance was created.
export function createdTemplate(instance: string): string {
  return readFileSync(path.join(fakeState, `${instance}.create.yaml`), 'utf8')
}

// openPage opens the app and switches to one of the pages in the sidebar.
export async function openPage(page: Page, name: '实例' | 'Kubernetes' | '磁盘' | '网络' | '诊断与维护' | '设置') {
  await page.goto('/')
  await page.getByRole('button', { name, exact: true }).click()
  await expect(page.getByRole('heading', { name, exact: true })).toBeVisible()
}

// instanceRow returns the row of an instance in the instance list.
export function instanceRow(page: Page, name: string): Locator {
  return page.getByRole('row').filter({ has: page.getByRole('button', { name, exact: true }) })
}

// confirmByTyping handles a "type the name to confirm" dialog: the confirm button has to be
// disabled until the text is right.
export async function confirmByTyping(page: Page, text: string, confirmLabel: string) {
  const dialog = page.getByRole('alertdialog')
  const confirm = dialog.getByRole('button', { name: confirmLabel, exact: true })
  await expect(confirm).toBeDisabled()
  await dialog.getByRole('textbox').fill(text)
  await confirm.click()
  await expect(dialog).toBeHidden()
}
