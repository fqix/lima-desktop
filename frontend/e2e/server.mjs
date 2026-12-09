// Starts the app under test: lima-desktop in server mode, connected to the fake limactl and
// with a HOME of its own. Run by the webServer of playwright.config.ts; there is no need to run
// it by hand.
import { spawn } from 'node:child_process'
import { existsSync, mkdirSync, openSync, rmSync } from 'node:fs'
import http from 'node:http'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const here = path.dirname(fileURLToPath(import.meta.url))
const tmp = path.join(here, '.tmp')
const binary = process.env.E2E_SERVER_BINARY ?? path.resolve(here, '../../bin/lima-desktop-server')
const port = process.env.E2E_PORT ?? '18650'
const updatePort = process.env.E2E_UPDATE_PORT ?? '18653'

if (!existsSync(binary)) {
  console.error(`${binary} not found; run this in the repository root first: wails3 task build:server`)
  process.exit(1)
}

// Every run starts from a clean state: the instances of the fake limactl and the cluster
// records the app saves are all under this directory.
rmSync(tmp, { recursive: true, force: true })
const home = path.join(tmp, 'home')
const lima = path.join(tmp, 'lima')
mkdirSync(home, { recursive: true })
mkdirSync(lima, { recursive: true })

// Stands in for github.com when the app looks for new versions: like github.com, it answers
// <repository>/releases/latest with a redirect to the page of the latest tag. The app must never
// ask the real one from a test.
const LATEST = { 'fqix/lima-desktop': 'v9.9.9', 'lima-vm/lima': 'v2.4.0' }
const releases = http.createServer((req, res) => {
  const repository = (req.url ?? '').replace(/^\//, '').replace(/\/releases\/latest$/, '')
  const tag = LATEST[repository]
  if (!tag || !(req.url ?? '').endsWith('/releases/latest')) {
    res.writeHead(404).end()
    return
  }
  res.writeHead(302, { Location: `/${repository}/releases/tag/${tag}` }).end()
})
releases.listen(Number(updatePort), '127.0.0.1')

// The app logs a lot, so the log goes to a file to look at after a failure:
// e2e/.tmp/server.log
const log = openSync(path.join(tmp, 'server.log'), 'a')
const child = spawn(binary, [], {
  stdio: ['ignore', log, log],
  env: {
    ...process.env,
    // The app looks for limactl in PATH; the fake one is put in front.
    PATH: `${path.join(here, 'fake')}${path.delimiter}${process.env.PATH ?? ''}`,
    // The settings, the cluster records and the exported kubeconfigs are written to _desktop in
    // the Lima home; the real one must not be touched. LIMA_HOME is set here because a
    // development machine may have its own.
    HOME: home,
    XDG_CONFIG_HOME: path.join(home, '.config'),
    LIMA_HOME: path.join(home, '.lima'),
    FAKE_LIMA_ROOT: lima,
    LIMA_DESKTOP_UPDATE_BASE_URL: `http://127.0.0.1:${updatePort}`,
    WAILS_SERVER_PORT: port,
  },
})

for (const signal of ['SIGINT', 'SIGTERM']) {
  process.on(signal, () => child.kill(signal))
}
child.on('exit', (code) => process.exit(code ?? 1))
