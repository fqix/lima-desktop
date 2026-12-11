// Runs src/integration/suite.ts inside a real VS Code, against a fake limactl and a Lima home in
// a temporary directory, with a profile of its own: nothing of the user's VS Code, Lima or SSH
// configuration is read or changed.
//
// VS Code is the one in VSCODE_BIN, otherwise the one installed in /Applications on macOS (not in
// CI), otherwise a copy downloaded into .vscode-test (VSCODE_VERSION, default stable). On Linux
// without a display, run it under xvfb-run. macOS and Linux only: the fake limactl is a shell
// script.
import { spawn } from 'node:child_process';
import { downloadAndUnzipVSCode } from '@vscode/test-electron';
import * as esbuild from 'esbuild';
import * as fs from 'node:fs';
import * as os from 'node:os';
import * as path from 'node:path';
import { fileURLToPath } from 'node:url';

const extDir = path.dirname(path.dirname(fileURLToPath(import.meta.url)));
const started = Date.now();
const elapsed = () => `${((Date.now() - started) / 1000).toFixed(1)}s`;

async function vscodeBin() {
  if (process.env.VSCODE_BIN) {
    return process.env.VSCODE_BIN;
  }
  const mac = '/Applications/Visual Studio Code.app/Contents/MacOS/Code';
  if (process.platform === 'darwin' && !process.env.CI && fs.existsSync(mac)) {
    return mac;
  }
  return downloadAndUnzipVSCode({ version: process.env.VSCODE_VERSION || 'stable', cachePath: path.join(extDir, '.vscode-test') });
}

console.log('[1/3] ⏳ build the extension and the tests ...');
await esbuild.build({
  entryPoints: { 'dist/extension': 'src/extension.ts', 'out/integration/suite': 'src/integration/suite.ts' },
  outdir: extDir,
  absWorkingDir: extDir,
  bundle: true,
  format: 'cjs',
  platform: 'node',
  target: 'node20',
  external: ['vscode'],
  sourcemap: true,
  logLevel: 'warning',
});
console.log(`[1/3] ✅ build the extension and the tests  ${elapsed()}`);

console.log('[2/3] ⏳ set up the fake Lima home ...');
// realpath: on macOS the temporary directory is reached through the /var -> /private/var link.
const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'lima-vscode-it-')));
const limaHome = path.join(root, 'lima');
for (const name of ['vm-a', 'vm-b', 'vm-q', 'k8s-cp', 'k8s-w1']) {
  const dir = path.join(limaHome, name);
  fs.mkdirSync(dir, { recursive: true });
  fs.writeFileSync(path.join(dir, 'lima.yaml'), 'cpus: 2\n');
  fs.writeFileSync(path.join(dir, 'ssh.config'), `Host lima-${name}\n  Hostname 127.0.0.1\n  Port 60022\n`);
}
fs.mkdirSync(path.join(limaHome, 'k8s-cp', 'copied-from-guest'));
fs.writeFileSync(
  path.join(limaHome, 'k8s-cp', 'copied-from-guest', 'kubeconfig.yaml'),
  'apiVersion: v1\nclusters:\n- cluster:\n    server: https://127.0.0.1:6443\n  name: kubernetes\n',
);
fs.mkdirSync(path.join(limaHome, '_desktop'));
fs.writeFileSync(
  path.join(limaHome, '_desktop', 'clusters.json'),
  JSON.stringify([
    {
      name: 'k8s',
      controlPlane: 'k8s-cp',
      workers: ['k8s-w1', 'k8s-w2'],
      apiPort: 16443,
      release: 'v1.35',
      components: { cni: { id: 'flannel', version: 'v0.28.9' }, ingress: { id: 'none' } },
    },
  ]),
);
fs.writeFileSync(
  path.join(root, 'state'),
  'vm-a Running false vz\nvm-b Stopped false vz\nvm-q Stopped false qemu\nk8s-cp Running false vz\nk8s-w1 Stopped true vz\n',
);
// Two built-in templates and the README that gives them a category.
fs.mkdirSync(path.join(root, 'templates'));
fs.writeFileSync(
  path.join(root, 'templates', 'README.md'),
  '## Template list\n\n### Default\n\n- [`default`](./default.yaml) (⭐Ubuntu)\n\n### Container engines\n\n- [`docker`](./docker.yaml): ⭐Docker\n',
);
fs.writeFileSync(path.join(root, 'calls.log'), '');
fs.mkdirSync(path.join(root, 'bin'));
const limactl = path.join(root, 'bin', 'limactl');
fs.copyFileSync(path.join(extDir, 'src', 'integration', 'fake-limactl'), limactl);
fs.chmodSync(limactl, 0o755);
fs.mkdirSync(path.join(root, 'ssh'));
fs.writeFileSync(path.join(root, 'ssh', 'config'), 'Host example\n  HostName example.com\n');
fs.mkdirSync(path.join(root, 'profile', 'User'), { recursive: true });
fs.writeFileSync(
  path.join(root, 'profile', 'User', 'settings.json'),
  JSON.stringify(
    {
      'lima.limactlPath': limactl,
      'remote.SSH.configFile': path.join(root, 'ssh', 'config'),
      'security.workspace.trust.enabled': false,
      'telemetry.telemetryLevel': 'off',
      'update.mode': 'none',
      'extensions.autoCheckUpdates': false,
      'window.restoreWindows': 'none',
      'workbench.startupEditor': 'none',
    },
    null,
    2,
  ),
);
fs.mkdirSync(path.join(root, 'workspace'));
console.log(`[2/3] ✅ set up the fake Lima home  ${elapsed()}`);
console.log(`📄 ${root}`);

console.log('[3/3] ⏳ run the tests in VS Code ...');
const bin = await vscodeBin();
console.log(`📄 ${bin}`);
// ELECTRON_RUN_AS_NODE, set when this runs from inside VS Code, would start a plain Node.
const env = { ...process.env, LIMA_HOME: limaHome };
delete env.ELECTRON_RUN_AS_NODE;
const child = spawn(
  bin,
  [
    `--user-data-dir=${path.join(root, 'profile')}`,
    `--extensions-dir=${path.join(root, 'extensions')}`,
    `--extensionDevelopmentPath=${extDir}`,
    `--extensionTestsPath=${path.join(extDir, 'out', 'integration', 'suite.js')}`,
    '--locale=en',
    '--disable-extensions',
    '--disable-workspace-trust',
    '--skip-welcome',
    '--skip-release-notes',
    '--new-window',
    path.join(root, 'workspace'),
  ],
  {
    env,
    stdio: ['ignore', 'pipe', 'pipe'],
  },
);
const log = fs.createWriteStream(path.join(root, 'vscode.log'));
for (const stream of [child.stdout, child.stderr]) {
  stream.on('data', (chunk) => {
    log.write(chunk);
    // The lines of the suite; the rest of what VS Code prints goes to the log only.
    for (const line of chunk.toString().split('\n')) {
      const m = /^it\| (.*)$/.exec(line);
      if (m) {
        console.log(`    ${m[1]}`);
      }
    }
  });
}
// 'exit' and not 'close': the crash reporter VS Code starts can outlive it and keep the pipes open.
const code = await new Promise((resolve) => child.on('exit', (c) => resolve(c)));
// Give the last lines a moment to arrive, then stop reading.
await new Promise((r) => setTimeout(r, 500));
child.stdout.destroy();
child.stderr.destroy();
log.end();
if (code === 0) {
  console.log(`[3/3] ✅ run the tests in VS Code  ${elapsed()}`);
} else {
  console.log(`[3/3] ❌ run the tests in VS Code (exit code ${code})  ${elapsed()}`);
  console.log(`📄 ${path.join(root, 'vscode.log')}`);
}
process.exit(code ?? 1);
