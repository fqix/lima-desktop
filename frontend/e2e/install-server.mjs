// Starts the app under test for the "no limactl found" scenario, used by install.spec.ts: the
// app ignores a limactl on the system, the download address points to a small file server in
// this process, and the archive holds the fake limactl from e2e/fake. Run by the webServer of
// playwright.config.ts.
import { execFileSync, spawn } from 'node:child_process'
import { createHash, randomBytes } from 'node:crypto'
import { cpSync, existsSync, mkdirSync, openSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const here = path.dirname(fileURLToPath(import.meta.url))
// Kept apart from the .tmp of server.mjs: both scripts start at the same time, and each cleans
// its own directory.
const tmp = path.join(here, '.tmp-install')
const binary = process.env.E2E_SERVER_BINARY ?? path.resolve(here, '../../bin/lima-desktop-server')
const port = process.env.E2E_INSTALL_PORT ?? '18651'
const downloadPort = process.env.E2E_DOWNLOAD_PORT ?? '18652'

if (!existsSync(binary)) {
  console.error(`${binary} not found; run this in the repository root first: wails3 task build:server`)
  process.exit(1)
}

rmSync(tmp, { recursive: true, force: true })
const home = path.join(tmp, 'home')
const lima = path.join(tmp, 'lima')
const staging = path.join(tmp, 'staging')
mkdirSync(home, { recursive: true })
mkdirSync(lima, { recursive: true })

// The archive is laid out like the official release: bin/limactl. The fake limactl looks for
// templates in its own directory, so the whole fake directory goes into bin. A chunk of
// incompressible random data is added so that the download lasts long enough for the progress
// and "cancel" in the UI to be tested.
const version = '9.9.9'
const archiveName = `lima-${version}-e2e.tar.gz`
cpSync(path.join(here, 'fake'), path.join(staging, 'bin'), { recursive: true })
mkdirSync(path.join(staging, 'share', 'lima'), { recursive: true })
writeFileSync(path.join(staging, 'share', 'lima', 'padding.bin'), randomBytes(3 << 20))
execFileSync('tar', ['-czf', path.join(tmp, archiveName), '-C', staging, '.'])
const archive = readFileSync(path.join(tmp, archiveName))

// Release information is keyed by GOOS/GOARCH of Go.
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

// The file server sends small chunks, so that the whole download takes two or three seconds.
// While .tmp-install/fail-download exists it answers 503; tests use that to rehearse a failed
// download.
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
    // A development machine most likely has the real Lima installed: make the app accept only the
    // copy it downloaded itself.
    LIMA_DESKTOP_IGNORE_SYSTEM_LIMA: '1',
    LIMA_DESKTOP_LIMA_RELEASE: path.join(tmp, 'release.json'),
    // The download directory is under HOME (macOS: Library/Application Support; Linux: the XDG
    // data directory); the real one must not be touched.
    HOME: home,
    XDG_CONFIG_HOME: path.join(home, '.config'),
    XDG_DATA_HOME: path.join(home, '.local', 'share'),
    // The settings are written to _desktop in the Lima home; a development machine may have set
    // its own.
    LIMA_HOME: path.join(home, '.lima'),
    // The downloaded fake limactl writes its state here.
    FAKE_LIMA_ROOT: lima,
    // The check for new versions must not reach github.com from a test. The file server answers
    // 404 to it, which the app takes as "could not check".
    LIMA_DESKTOP_UPDATE_BASE_URL: `http://127.0.0.1:${downloadPort}`,
    WAILS_SERVER_PORT: port,
  },
})

for (const signal of ['SIGINT', 'SIGTERM']) {
  process.on(signal, () => child.kill(signal))
}
child.on('exit', (code) => process.exit(code ?? 1))
