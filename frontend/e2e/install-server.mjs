// 启动"找不到 limactl"场景下的被测应用，供 install.spec.ts 使用：
// 应用不看系统里的 limactl，下载地址指向本进程里的一个小文件服务器，
// 压缩包里装的是 e2e/fake 下的假 limactl。由 playwright.config.ts 的 webServer 调用。
import { execFileSync, spawn } from 'node:child_process'
import { createHash, randomBytes } from 'node:crypto'
import { cpSync, existsSync, mkdirSync, openSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const here = path.dirname(fileURLToPath(import.meta.url))
// 与 server.mjs 的 .tmp 分开：两个脚本同时启动，各自清理自己的目录。
const tmp = path.join(here, '.tmp-install')
const binary = process.env.E2E_SERVER_BINARY ?? path.resolve(here, '../../bin/lima-desktop-server')
const port = process.env.E2E_INSTALL_PORT ?? '18651'
const downloadPort = process.env.E2E_DOWNLOAD_PORT ?? '18652'

if (!existsSync(binary)) {
  console.error(`找不到 ${binary}，请先在仓库根目录执行：wails3 task build:server`)
  process.exit(1)
}

rmSync(tmp, { recursive: true, force: true })
const home = path.join(tmp, 'home')
const lima = path.join(tmp, 'lima')
const staging = path.join(tmp, 'staging')
mkdirSync(home, { recursive: true })
mkdirSync(lima, { recursive: true })

// 压缩包的结构和官方发布一致：bin/limactl。假 limactl 在自己所在的目录里找模板，所以整个 fake 目录都放进 bin。
// 另外塞进一段压不动的随机数据，让下载持续得足够久，界面上的进度和"取消"才来得及测。
const version = '9.9.9'
const archiveName = `lima-${version}-e2e.tar.gz`
cpSync(path.join(here, 'fake'), path.join(staging, 'bin'), { recursive: true })
mkdirSync(path.join(staging, 'share', 'lima'), { recursive: true })
writeFileSync(path.join(staging, 'share', 'lima', 'padding.bin'), randomBytes(3 << 20))
execFileSync('tar', ['-czf', path.join(tmp, archiveName), '-C', staging, '.'])
const archive = readFileSync(path.join(tmp, archiveName))

// 发布信息的键是 Go 的 GOOS/GOARCH。
const goarch = { x64: 'amd64', arm64: 'arm64' }[process.arch] ?? process.arch
const release = {
  version,
  baseURL: `http://127.0.0.1:${downloadPort}`,
  assets: {
    [`${process.platform}/${goarch}`]: {
      name: archiveName,
      sha256: createHash('sha256').update(archive).digest('hex'),
      size: archive.length,
    },
  },
}
writeFileSync(path.join(tmp, 'release.json'), JSON.stringify(release, null, 2))

// 文件服务器：一小块一小块地发，整个下载持续两三秒。
// .tmp-install/fail-download 存在时返回 503，测试用它演练下载失败。
const CHUNK = 64 << 10
const CHUNK_DELAY_MS = 40
const downloads = createServer((req, res) => {
  if (existsSync(path.join(tmp, 'fail-download'))) {
    res.writeHead(503).end('unavailable')
    return
  }
  if (req.url !== `/v${version}/${archiveName}`) {
    res.writeHead(404).end('not found')
    return
  }
  res.writeHead(200, { 'Content-Type': 'application/gzip', 'Content-Length': archive.length })
  let offset = 0
  const send = () => {
    if (res.destroyed) {
      return
    }
    res.write(archive.subarray(offset, offset + CHUNK))
    offset += CHUNK
    if (offset >= archive.length) {
      res.end()
      return
    }
    setTimeout(send, CHUNK_DELAY_MS)
  }
  send()
})
downloads.listen(Number(downloadPort), '127.0.0.1')

const log = openSync(path.join(tmp, 'server.log'), 'a')
const child = spawn(binary, [], {
  stdio: ['ignore', log, log],
  env: {
    ...process.env,
    // 开发机上多半装了真的 Lima：让应用只认自己下载的那份。
    LIMA_DESKTOP_IGNORE_SYSTEM_LIMA: '1',
    LIMA_DESKTOP_LIMA_RELEASE: path.join(tmp, 'release.json'),
    // 下载目录在 HOME 下（macOS：Library/Application Support；Linux：XDG 数据目录），不能碰真实的那份。
    HOME: home,
    XDG_CONFIG_HOME: path.join(home, '.config'),
    XDG_DATA_HOME: path.join(home, '.local', 'share'),
    // 下载下来的假 limactl 把状态写在这里。
    FAKE_LIMA_ROOT: lima,
    WAILS_SERVER_PORT: port,
  },
})

for (const signal of ['SIGINT', 'SIGTERM']) {
  process.on(signal, () => child.kill(signal))
}
child.on('exit', (code) => process.exit(code ?? 1))
