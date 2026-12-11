import assert from 'node:assert/strict';
import * as fs from 'node:fs';
import * as os from 'node:os';
import * as path from 'node:path';
import { describe, it } from 'node:test';
import {
  buildEnv,
  CommandError,
  compareVersions,
  findLimactl,
  installedBinary,
  isValidName,
  Limactl,
  parseEvent,
  parseInstances,
  parseLogLine,
  type FileSystem,
} from '../limactl';

function fakeFs(executables: string[], dirs: Record<string, string[]> = {}): FileSystem {
  return {
    isExecutable: (file) => executables.includes(file),
    readDir: (dir) => dirs[dir] ?? [],
  };
}

describe('isValidName', () => {
  it('accepts names Lima accepts', () => {
    for (const name of ['default', 'k8s-cp', 'a.b_c-1', 'x']) {
      assert.equal(isValidName(name), true, name);
    }
  });
  it('rejects names that could be taken for flags or paths', () => {
    for (const name of ['', '-rf', 'a/b', 'a..b', 'trailing-', ' space']) {
      assert.equal(isValidName(name), false, name);
    }
  });
});

describe('compareVersions', () => {
  it('orders versions part by part', () => {
    assert.ok(compareVersions('2.3.0', '2.10.0') < 0);
    assert.ok(compareVersions('2.3.1', '2.3.0') > 0);
    assert.equal(compareVersions('2.3.0', '2.3.0'), 0);
  });
  it('puts a release after its release candidates', () => {
    assert.ok(compareVersions('2.4.0-rc.1', '2.4.0') < 0);
  });
});

describe('findLimactl', () => {
  const base = { env: { PATH: '/usr/bin:/custom/bin' }, platform: 'darwin' as const };

  it('uses the extension setting as given', () => {
    const found = findLimactl({ ...base, configured: '/my/limactl', fsys: fakeFs([]) });
    assert.deepEqual(found, { path: '/my/limactl', source: 'setting' });
  });

  it('uses the path set in Lima Desktop when it exists', () => {
    const found = findLimactl({ ...base, desktopSetting: '/app/limactl', fsys: fakeFs(['/app/limactl', '/custom/bin/limactl']) });
    assert.deepEqual(found, { path: '/app/limactl', source: 'desktop-setting' });
  });

  it('prefers PATH, then the usual install locations, then the managed Lima', () => {
    assert.deepEqual(findLimactl({ ...base, fsys: fakeFs(['/custom/bin/limactl', '/opt/homebrew/bin/limactl']) }), {
      path: '/custom/bin/limactl',
      source: 'path',
    });
    assert.deepEqual(findLimactl({ ...base, env: {}, fsys: fakeFs(['/opt/homebrew/bin/limactl']) }), {
      path: '/opt/homebrew/bin/limactl',
      source: 'fallback',
    });
    const managed = findLimactl({
      ...base,
      env: {},
      managedDir: '/data/lima',
      fsys: fakeFs(['/data/lima/2.3.0/bin/limactl', '/data/lima/2.10.0/bin/limactl'], { '/data/lima': ['2.3.0', '2.10.0', '.tmp'] }),
    });
    assert.deepEqual(managed, { path: '/data/lima/2.10.0/bin/limactl', source: 'managed' });
  });

  it('gives undefined when there is none', () => {
    assert.equal(findLimactl({ ...base, fsys: fakeFs([]) }), undefined);
  });

  it('looks for limactl.exe in Path on Windows', () => {
    const found = findLimactl({
      env: { Path: 'C:\\lima\\bin' },
      platform: 'win32',
      fsys: fakeFs(['C:\\lima\\bin\\limactl.exe']),
    });
    assert.deepEqual(found, { path: 'C:\\lima\\bin\\limactl.exe', source: 'path' });
  });
});

describe('installedBinary', () => {
  it('skips directories of an install in progress', () => {
    const fsys = fakeFs(['/r/.3.0.0/bin/limactl', '/r/2.3.0/bin/limactl'], { '/r': ['.3.0.0', '2.3.0'] });
    assert.equal(installedBinary('/r', 'linux', fsys), '/r/2.3.0/bin/limactl');
  });
});

describe('buildEnv', () => {
  it('adds the directory of limactl and the fallback directories once', () => {
    const env = buildEnv({ PATH: '/usr/bin:/a', HOME: '/h' }, '/opt/homebrew/bin', 'darwin');
    assert.equal(env.PATH, '/usr/bin:/a:/opt/homebrew/bin:/usr/local/bin:/bin:/usr/sbin:/sbin');
    assert.equal(env.HOME, '/h');
  });
  it('keeps the spelling of Path on Windows and adds no fallback', () => {
    const env = buildEnv({ Path: 'C:\\a' }, 'C:\\lima', 'win32');
    assert.equal(env.Path, 'C:\\a;C:\\lima');
    assert.equal(env.PATH, undefined);
  });
});

describe('parseInstances', () => {
  it('parses one object per line and drops config and param', () => {
    const out =
      JSON.stringify({ name: 'a', status: 'Running', dir: '/l/a', cpus: 4, config: { big: true }, param: { token: 's' } }) +
      '\n' +
      JSON.stringify({ name: 'b', status: 'Stopped', dir: '/l/b' }) +
      '\n';
    const instances = parseInstances(out);
    assert.equal(instances.length, 2);
    assert.equal(instances[0].cpus, 4);
    assert.equal('config' in instances[0], false);
    assert.equal('param' in instances[0], false);
    assert.equal(instances[1].status, 'Stopped');
  });
  it('gives an empty list for no output', () => {
    assert.deepEqual(parseInstances(''), []);
  });
});

describe('parseEvent', () => {
  it('parses events and skips other lines', () => {
    assert.equal(parseEvent('Watching for events...'), undefined);
    assert.equal(parseEvent('{not json'), undefined);
    assert.equal(parseEvent('{"event":{}}'), undefined);
    const ev = parseEvent('{"instance":"a","event":{"status":{"running":true}}}');
    assert.equal(ev?.instance, 'a');
    assert.equal(ev?.event.status?.running, true);
  });
});

describe('parseLogLine', () => {
  it('extracts the level and the quoted message', () => {
    const line = 'time="2026-12-11T10:00:00+08:00" level=info msg="[hostagent] Waiting for the essential requirement 1 of 4: \\"ssh\\""';
    assert.deepEqual(parseLogLine(line), { level: 'info', msg: '[hostagent] Waiting for the essential requirement 1 of 4: "ssh"' });
  });
  it('accepts a bare message', () => {
    assert.deepEqual(parseLogLine('time="x" level=warning msg=done'), { level: 'warning', msg: 'done' });
  });
  it('gives undefined for other lines', () => {
    assert.equal(parseLogLine('plain output'), undefined);
  });
});

// The fake limactl is a shell script, so these run on macOS and Linux only.
describe('Limactl with a fake limactl', { skip: process.platform === 'win32' }, () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'lima-vscode-test-'));
  const bin = path.join(dir, 'limactl');
  const log = path.join(dir, 'calls.log');
  fs.writeFileSync(
    bin,
    `#!/bin/sh
echo "$@" >> "${log}"
case "$2" in
  --version) echo "limactl version 2.3.1" ;;
  list) echo '{"name":"vm1","status":"Stopped","dir":"/tmp/vm1"}' ;;
  start) echo 'time="t" level=info msg="Starting the instance"' >&2; echo 'time="t" level=info msg="READY."' >&2 ;;
  stop) echo 'time="t" level=fatal msg="expected status Running, got Stopped"' >&2; exit 1 ;;
  shell) echo "/home/user.linux" ;;
esac
`,
    { mode: 0o755 },
  );
  const limactl = new Limactl(bin, { PATH: '/usr/bin:/bin' });

  it('reads the version', async () => {
    assert.equal(await limactl.version(), '2.3.1');
  });

  it('passes --tty=false and the start timeout, and reports each line', async () => {
    const lines: string[] = [];
    await limactl.start('vm1', { onLine: (l) => lines.push(l) });
    assert.deepEqual(lines, ['time="t" level=info msg="Starting the instance"', 'time="t" level=info msg="READY."']);
    const calls = fs.readFileSync(log, 'utf8').trim().split('\n');
    assert.ok(calls.includes('--tty=false start --timeout=30m0s vm1'), calls.join('\n'));
  });

  it('refuses to start an instance that does not exist, so that none is created', async () => {
    await assert.rejects(limactl.start('other'), /does not exist/);
    assert.ok(!fs.readFileSync(log, 'utf8').includes('start --timeout=30m0s other'));
  });

  it('turns a failure into a CommandError with the end of stderr', async () => {
    await assert.rejects(limactl.stop('vm1', false), (err: unknown) => {
      assert.ok(err instanceof CommandError);
      assert.equal(err.code, 1);
      assert.match(err.message, /limactl stop failed \(exit code 1\): .*expected status Running/);
      return true;
    });
  });

  it('passes --force when asked', async () => {
    await limactl.delete('vm1', true);
    assert.ok(fs.readFileSync(log, 'utf8').includes('--tty=false delete --force vm1'));
  });

  it('reads the home directory in the instance without changing to the host directory', async () => {
    assert.equal(await limactl.guestHome('vm1'), '/home/user.linux');
    assert.ok(fs.readFileSync(log, 'utf8').includes('--tty=false shell --workdir / vm1 printenv HOME'));
  });

  it('rejects an invalid name before running limactl', async () => {
    await assert.rejects(limactl.stop('-rf', true), /invalid instance name/);
  });

  it('can be cancelled', async () => {
    const slow = path.join(dir, 'slow');
    fs.writeFileSync(slow, '#!/bin/sh\nsleep 30\n', { mode: 0o755 });
    const abort = new AbortController();
    const p = new Limactl(slow).run(['start', 'x'], { signal: abort.signal });
    setTimeout(() => abort.abort(), 50);
    await assert.rejects(p, { name: 'AbortError' });
  });
});
