// Starts the app under test: lima-desktop in server mode, connected to the fake limactl and
// with a HOME of its own. Run by the webServer of playwright.config.ts; there is no need to run
// it by hand.
import { spawn } from 'node:child_process'
import { existsSync, mkdirSync, openSync, rmSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const here = path.dirname(fileURLToPath(import.meta.url))
const tmp = path.join(here, '.tmp')
const binary = process.env.E2E_SERVER_BINARY ?? path.resolve(here, '../../bin/lima-desktop-server')
const port = process.env.E2E_PORT ?? '18650'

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

// The app logs a lot, so the log goes to a file to look at after a failure:
// e2e/.tmp/server.log
const log = openSync(path.join(tmp, 'server.log'), 'a')
const child = spawn(binary, [], {
  stdio: ['ignore', log, log],
  env: {
    ...process.env,
    // The app looks for limactl in PATH; the fake one is put in front.
    PATH: `${path.join(here, 'fake')}${path.delimiter}${process.env.PATH ?? ''}`,
    // The cluster records and exported kubeconfigs are written to the configuration directory
    // under HOME; the real one must not be touched.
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
