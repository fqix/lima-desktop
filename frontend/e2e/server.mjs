// 启动被测应用：server 模式的 lima-desktop，接到假 limactl 上，并使用独立的 HOME。
// 由 playwright.config.ts 的 webServer 调用，不需要手动运行。
import { spawn } from 'node:child_process'
import { existsSync, mkdirSync, openSync, rmSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const here = path.dirname(fileURLToPath(import.meta.url))
const tmp = path.join(here, '.tmp')
const binary = process.env.E2E_SERVER_BINARY ?? path.resolve(here, '../../bin/lima-desktop-server')
const port = process.env.E2E_PORT ?? '18650'

if (!existsSync(binary)) {
  console.error(`找不到 ${binary}，请先在仓库根目录执行：wails3 task build:server`)
  process.exit(1)
}

// 每次都从干净的状态开始：假 limactl 的实例、应用保存的集群记录都在这个目录下。
rmSync(tmp, { recursive: true, force: true })
const home = path.join(tmp, 'home')
const lima = path.join(tmp, 'lima')
mkdirSync(home, { recursive: true })
mkdirSync(lima, { recursive: true })

// 应用的日志很多，写到文件里，失败时再去看：e2e/.tmp/server.log
const log = openSync(path.join(tmp, 'server.log'), 'a')
const child = spawn(binary, [], {
  stdio: ['ignore', log, log],
  env: {
    ...process.env,
    // 应用按 PATH 查找 limactl，把假的放在最前面。
    PATH: `${path.join(here, 'fake')}${path.delimiter}${process.env.PATH ?? ''}`,
    // 集群记录和导出的 kubeconfig 写在 HOME 下的配置目录里，不能碰真实的那份。
    HOME: home,
    XDG_CONFIG_HOME: path.join(home, '.config'),
    FAKE_LIMA_ROOT: lima,
    WAILS_SERVER_PORT: port,
  },
})

for (const signal of ['SIGINT', 'SIGTERM']) {
  process.on(signal, () => child.kill(signal))
}
child.on('exit', (code) => process.exit(code ?? 1))
