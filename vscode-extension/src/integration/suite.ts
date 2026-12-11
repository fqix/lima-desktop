// Integration tests run inside a real VS Code by scripts/integration.mjs, against the fake
// limactl in this directory. They check what the unit tests cannot: the tree items VS Code gets
// and the commands end to end. VS Code runs in English: --locale needs a language pack, which
// the test profile does not have; the unit tests check that every string has a translation.
import assert from 'node:assert/strict';
import * as fs from 'node:fs';
import * as path from 'node:path';
import * as vscode from 'vscode';
import type { Api } from '../extension';
import type { ClusterItem, InstanceItem } from '../trees';

const limaHome = process.env.LIMA_HOME!;
const root = path.dirname(limaHome);

function state(): string {
  return fs.readFileSync(path.join(root, 'state'), 'utf8');
}

function calls(): string {
  return fs.readFileSync(path.join(root, 'calls.log'), 'utf8');
}

async function waitFor(what: string, check: () => boolean, timeoutMs = 10_000): Promise<void> {
  const started = Date.now();
  while (!check()) {
    if (Date.now() - started > timeoutMs) {
      throw new Error(`timed out waiting for ${what}`);
    }
    await new Promise((r) => setTimeout(r, 100));
  }
}

type Answer = string | undefined;

/**
 * answer replaces a window.show*Message function with one that records the message and gives
 * the answers in order, so that modal dialogs do not block the test.
 */
function answer(kind: 'showWarningMessage' | 'showInformationMessage' | 'showErrorMessage', answers: Answer[]): string[] {
  const seen: string[] = [];
  const win = vscode.window as unknown as Record<string, unknown>;
  win[kind] = async (message: string) => {
    seen.push(message);
    return answers.shift();
  };
  return seen;
}


/** pick replaces window.showQuickPick: each call is answered by the next chooser. */
function pick(choosers: Array<(items: vscode.QuickPickItem[]) => vscode.QuickPickItem | undefined>): string[][] {
  const seen: string[][] = [];
  (vscode.window as unknown as Record<string, unknown>).showQuickPick = async (items: vscode.QuickPickItem[]) => {
    const list = await items;
    seen.push(list.map((i) => i.label));
    return choosers.shift()?.(list);
  };
  return seen;
}

/** inputs replaces window.showInputBox: each call gets the next answer, null keeps the value. */
function inputs(answers: Array<string | null>): Array<string | undefined> {
  const values: Array<string | undefined> = [];
  (vscode.window as unknown as Record<string, unknown>).showInputBox = async (opts: vscode.InputBoxOptions) => {
    values.push(opts.value);
    const a = answers.shift();
    const value = a === null ? opts.value : a;
    const error = value === undefined ? undefined : await opts.validateInput?.(value);
    assert.ok(!error, `input "${value}" rejected: ${String(error)}`);
    return value;
  };
  return values;
}

/**
 * quickPickChoosing replaces window.createQuickPick with one that accepts, once it has items, the
 * first item that matches.
 */
function quickPickChoosing(match: (item: vscode.QuickPickItem) => boolean): { labels: string[] } {
  const shown = { labels: [] as string[] };
  (vscode.window as unknown as Record<string, unknown>).createQuickPick = () => {
    let accept: (() => void) | undefined;
    const qp: Record<string, unknown> = {
      selectedItems: [],
      show() {},
      dispose() {},
      onDidHide: () => ({ dispose() {} }),
      onDidAccept: (cb: () => void) => {
        accept = cb;
        return { dispose() {} };
      },
    };
    let items: vscode.QuickPickItem[] = [];
    Object.defineProperty(qp, 'items', {
      get: () => items,
      set: (v: vscode.QuickPickItem[]) => {
        items = v;
        shown.labels = v.map((i) => i.label);
        qp.selectedItems = v.filter(match).slice(0, 1);
        setTimeout(() => accept?.(), 0);
      },
    });
    return qp;
  };
  return shown;
}

const tests: Array<[string, (api: Api) => Promise<void>]> = [];
function test(name: string, fn: (api: Api) => Promise<void>): void {
  tests.push([name, fn]);
}

function instanceItems(api: Api): InstanceItem[] {
  return api.instances.getChildren();
}

function item(api: Api, name: string): InstanceItem {
  const found = instanceItems(api).find((i) => i.instanceName === name);
  assert.ok(found, `no tree item for ${name}`);
  return found;
}

test('lists the instances with their status', async (api) => {
  const items = instanceItems(api);
  assert.deepEqual(
    items.map((i) => i.instanceName),
    ['k8s-cp', 'k8s-w1', 'vm-a', 'vm-b', 'vm-q'],
  );
  const vmA = item(api, 'vm-a');
  assert.equal(vmA.contextValue, 'instance.running');
  assert.match(String(vmA.description), /^Running · 2 CPU · 4 GiB$/);
  assert.equal(item(api, 'vm-b').contextValue, 'instance.stopped');
  // A protected cluster node: no delete in its menu.
  const w1 = item(api, 'k8s-w1');
  assert.equal(w1.contextValue, 'instance.stopped.protected.cluster');
  assert.match(String(w1.description), /k8s worker/);
  assert.match(String(w1.description), /protected/);
});

test('shows the clusters with their nodes', async (api) => {
  const [cluster] = api.clusters.getChildren() as ClusterItem[];
  assert.equal(cluster.label, 'k8s');
  assert.equal(cluster.contextValue, 'cluster.partial');
  assert.match(String(cluster.description), /^1 of 3 nodes running · 3 nodes · API :16443$/);
  const nodes = api.clusters.getChildren(cluster) as InstanceItem[];
  assert.deepEqual(
    nodes.map((n) => [n.instanceName, n.contextValue]),
    [
      ['k8s-cp', 'instance.running.cluster'],
      ['k8s-w1', 'instance.stopped.protected.cluster'],
      ['k8s-w2', 'missing'],
    ],
  );
  assert.match(String(nodes[0].description), /control plane/);
});

test('starts an instance and reports the progress', async (api) => {
  const seenProgress: string[] = [];
  const sub = api.controller.onDidChange(() => {
    const p = api.controller.progress.get('vm-b');
    if (p) {
      seenProgress.push(p);
    }
  });
  await vscode.commands.executeCommand('lima.start', item(api, 'vm-b'));
  sub.dispose();
  assert.match(state(), /^vm-b Running/m);
  assert.match(calls(), /^--tty=false start --timeout=30m0s vm-b$/m);
  assert.ok(seenProgress.includes('[hostagent] Waiting for the essential requirement 2 of 3'), seenProgress.join('\n'));
  assert.equal(item(api, 'vm-b').contextValue, 'instance.running');
});

test('stops an instance', async (api) => {
  await vscode.commands.executeCommand('lima.stop', item(api, 'vm-b'));
  assert.match(state(), /^vm-b Stopped/m);
  assert.match(calls(), /^--tty=false stop vm-b$/m);
});

test('asks before a forced stop and does nothing when cancelled', async (api) => {
  const seen = answer('showWarningMessage', [undefined]);
  await vscode.commands.executeCommand('lima.forceStop', item(api, 'vm-a'));
  assert.deepEqual(seen, ['Force stop vm-a?']);
  assert.doesNotMatch(calls(), /stop --force vm-a/);
  assert.match(state(), /^vm-a Running/m);
});

test('refuses to delete a cluster node', async (api) => {
  const seen = answer('showWarningMessage', [undefined]);
  await vscode.commands.executeCommand('lima.delete', item(api, 'k8s-cp'));
  assert.deepEqual(seen, ['"k8s-cp" is a node of cluster "k8s". Remove nodes and clusters in Lima Desktop.']);
  assert.doesNotMatch(calls(), /delete/);
});

test('deletes a running instance with --force after confirmation', async (api) => {
  const seen = answer('showWarningMessage', ['Delete']);
  await vscode.commands.executeCommand('lima.delete', item(api, 'vm-a'));
  assert.deepEqual(seen, ['Delete instance vm-a?']);
  assert.match(calls(), /^--tty=false delete --force vm-a$/m);
  assert.deepEqual(
    instanceItems(api).map((i) => i.instanceName),
    ['k8s-cp', 'k8s-w1', 'vm-b', 'vm-q'],
  );
});

test('picks up an instance created outside the extension', async (api) => {
  fs.mkdirSync(path.join(limaHome, 'vm-c'));
  fs.appendFileSync(path.join(root, 'state'), 'vm-c Stopped false\n');
  // The directory watcher on the Lima home triggers the refresh.
  await waitFor('vm-c in the tree', () => instanceItems(api).some((i) => i.instanceName === 'vm-c'));
});

test('exports and opens the kubeconfig of a cluster', async (api) => {
  const [cluster] = api.clusters.getChildren() as ClusterItem[];
  await vscode.commands.executeCommand('lima.cluster.openKubeconfig', cluster);
  const target = path.join(limaHome, '_desktop', 'kubeconfigs', 'k8s.yaml');
  assert.equal(vscode.window.activeTextEditor?.document.uri.fsPath, fs.realpathSync(target));
  assert.match(fs.readFileSync(target, 'utf8'), /server: https:\/\/127\.0\.0\.1:16443$/m);
  assert.equal(fs.statSync(target).mode & 0o777, 0o600);
  await vscode.commands.executeCommand('workbench.action.closeAllEditors');
});

test('opens a terminal with KUBECONFIG and a shell in an instance', async (api) => {
  const [cluster] = api.clusters.getChildren() as ClusterItem[];
  await vscode.commands.executeCommand('lima.cluster.openTerminal', cluster);
  await vscode.commands.executeCommand('lima.openShell', item(api, 'k8s-cp'));
  const names = vscode.window.terminals.map((t) => t.name);
  assert.ok(names.includes('kubectl: k8s'), names.join(', '));
  assert.ok(names.includes('Lima: k8s-cp'), names.join(', '));
  const kube = vscode.window.terminals.find((t) => t.name === 'kubectl: k8s')!;
  const env = (kube.creationOptions as vscode.TerminalOptions).env;
  assert.equal(env?.KUBECONFIG, path.join(limaHome, '_desktop', 'kubeconfigs', 'k8s.yaml'));
  for (const t of vscode.window.terminals) {
    t.dispose();
  }
});

test('connects with Remote - SSH after adding the Include line', async (api) => {
  const sshConfig = path.join(root, 'ssh', 'config');
  const before = fs.readFileSync(sshConfig, 'utf8');
  // Remote - SSH is not installed in the test profile: connect anyway. Then accept the Include.
  const warnings = answer('showWarningMessage', ['Connect Anyway', 'Connect Anyway']);
  const infos = answer('showInformationMessage', ['Add']);
  const prompts: Array<string | undefined> = [];
  (vscode.window as unknown as Record<string, unknown>).showInputBox = async (opts: vscode.InputBoxOptions) => {
    prompts.push(opts.value);
    return opts.value;
  };
  const opened: Array<[string, unknown]> = [];
  const executeCommand = vscode.commands.executeCommand;
  (vscode.commands as unknown as Record<string, unknown>).executeCommand = async (id: string, ...args: unknown[]) => {
    if (id === 'vscode.openFolder') {
      opened.push([(args[0] as vscode.Uri).toString(), args[1]]);
      return undefined;
    }
    return executeCommand(id, ...args);
  };
  try {
    await vscode.commands.executeCommand('lima.connectRemote', item(api, 'k8s-cp'));
    assert.equal(warnings.length, 1, warnings.join('\n'));
    assert.deepEqual(infos, ['Remote - SSH reaches Lima instances through the SSH config Lima writes for each of them.']);
    const after = fs.readFileSync(sshConfig, 'utf8');
    assert.equal(after, `# Lima instances, added by the Lima Desktop VS Code extension\nInclude ${limaHome}/*/ssh.config\n\n${before}`);
    assert.deepEqual(prompts, ['/home/tester.linux']);
    assert.deepEqual(opened, [['vscode-remote://ssh-remote%2Blima-k8s-cp/home/tester.linux', { forceNewWindow: false }]]);

    // The second time ssh knows the alias, so nothing is asked about the config.
    await vscode.commands.executeCommand('lima.connectRemoteNewWindow', item(api, 'k8s-cp'));
    assert.equal(infos.length, 1);
    assert.equal(fs.readFileSync(sshConfig, 'utf8'), after);
    assert.deepEqual(opened[1], ['vscode-remote://ssh-remote%2Blima-k8s-cp/home/tester.linux', { forceNewWindow: true }]);
  } finally {
    (vscode.commands as unknown as Record<string, unknown>).executeCommand = executeCommand;
  }
});

test('reports a failing command with the error of limactl', async (api) => {
  // The fake limactl fails on a command it does not know. The error notification is never
  // closed here, as a user may leave it: the operation must end and the instance must not stay
  // busy meanwhile.
  const errors: string[] = [];
  (vscode.window as unknown as Record<string, unknown>).showErrorMessage = (message: string) => {
    errors.push(message);
    return new Promise(() => undefined);
  };
  const ok = await api.controller.run('nope', 'stop', 'x', 'Could not stop nope', (limactl, onLine) =>
    limactl.run(['bogus'], { onLine }).then(() => undefined),
  );
  assert.equal(ok, false);
  assert.equal(api.controller.busy.has('nope'), false);
  assert.equal(errors.length, 1);
  assert.match(errors[0], /^Could not stop nope: limactl bogus failed \(exit code 1\): fake limactl: unsupported command bogus$/);
});

test('stops a cluster, the workers before the control plane', async (api) => {
  const [cluster] = api.clusters.getChildren() as ClusterItem[];
  await vscode.commands.executeCommand('lima.cluster.stop', cluster);
  assert.match(state(), /^k8s-cp Stopped/m);
  const [after] = api.clusters.getChildren() as ClusterItem[];
  assert.equal(after.contextValue, 'cluster.stopped');
});

test('starts a cluster, the control plane before the workers', async (api) => {
  const before = calls().length;
  const [cluster] = api.clusters.getChildren() as ClusterItem[];
  await vscode.commands.executeCommand('lima.cluster.start', cluster);
  assert.match(state(), /^k8s-cp Running/m);
  assert.match(state(), /^k8s-w1 Running/m);
  const starts = calls()
    .slice(before)
    .split('\n')
    .filter((l) => l.includes(' start '));
  assert.deepEqual(starts, ['--tty=false start --timeout=30m0s k8s-cp', '--tty=false start --timeout=30m0s k8s-w1']);
  const [after] = api.clusters.getChildren() as ClusterItem[];
  // k8s-w2 does not exist, so 2 of 3.
  assert.equal(after.contextValue, 'cluster.partial');
});

test('shows the nodes of a cluster', async (api) => {
  const [cluster] = api.clusters.getChildren() as ClusterItem[];
  await vscode.commands.executeCommand('lima.cluster.showNodes', cluster);
  assert.match(calls(), /^--tty=false shell --workdir \/ k8s-cp sudo kubectl --kubeconfig=\/etc\/kubernetes\/admin\.conf get nodes -o wide$/m);
});

test('creates and starts an instance with the wizard', async () => {
  const shown = quickPickChoosing((i) => i.label.endsWith(' docker'));
  const values = inputs([null, '2', '', '']);
  const confirms = pick([(items) => items[0]]);
  answer('showInformationMessage', [undefined]);
  await vscode.commands.executeCommand('lima.create');
  // Grouped as Lima Desktop groups them; the _images piece is not offered.
  assert.deepEqual(shown.labels, ['Custom YAML', '$(file) Choose a YAML file...', 'Default', '$(star-full) default', 'Container engines', '$(star-full) docker']);
  assert.deepEqual(values, ['docker', '', '', '']);
  assert.deepEqual(confirms, [['Create and start', 'Create only']]);
  assert.match(calls(), /^--tty=false create --name=docker --cpus=2 template:docker$/m);
  assert.match(calls(), /^--tty=false start --timeout=30m0s docker$/m);
  assert.match(state(), /^docker Running/m);
});

test('clones and renames a stopped instance', async (api) => {
  inputs([null]);
  answer('showInformationMessage', [undefined]);
  await vscode.commands.executeCommand('lima.clone', item(api, 'vm-b'));
  assert.match(calls(), /^--tty=false clone vm-b vm-b-clone$/m);
  inputs(['vm-c2']);
  await vscode.commands.executeCommand('lima.rename', item(api, 'vm-b-clone'));
  assert.match(calls(), /^--tty=false rename vm-b-clone vm-c2$/m);
  assert.ok(instanceItems(api).some((i) => i.instanceName === 'vm-c2'));
});

test('refuses to clone a running instance', async (api) => {
  const warnings = answer('showWarningMessage', [undefined]);
  await vscode.commands.executeCommand('lima.clone', item(api, 'k8s-cp'));
  assert.deepEqual(warnings, ['Stop "k8s-cp" first.']);
});

test('protects and unprotects an instance', async (api) => {
  answer('showInformationMessage', [undefined, undefined]);
  await vscode.commands.executeCommand('lima.protect', item(api, 'vm-c2'));
  assert.equal(item(api, 'vm-c2').contextValue, 'instance.stopped.protected');
  await vscode.commands.executeCommand('lima.unprotect', item(api, 'vm-c2'));
  assert.equal(item(api, 'vm-c2').contextValue, 'instance.stopped');
});

test('edits the configuration, passing only what changed', async (api) => {
  const values = inputs(['3', '8', null]);
  answer('showInformationMessage', [undefined]);
  await vscode.commands.executeCommand('lima.editConfig', item(api, 'vm-b'));
  assert.deepEqual(values, ['2', '4', '100']);
  assert.match(calls(), /^--tty=false edit --cpus=3 --memory=8 vm-b$/m);
});

test('says that vz has no snapshots', async (api) => {
  const infos = answer('showInformationMessage', [undefined]);
  await vscode.commands.executeCommand('lima.snapshots', item(api, 'vm-b'));
  assert.deepEqual(infos, ['The vz driver does not support snapshots.']);
});

test('creates and restores a snapshot of a QEMU instance', async (api) => {
  answer('showInformationMessage', [undefined, undefined]);
  pick([(items) => items[0]]);
  inputs(['snap1']);
  await vscode.commands.executeCommand('lima.snapshots', item(api, 'vm-q'));
  assert.match(calls(), /^--tty=false snapshot create --tag=snap1 vm-q$/m);

  const lists = pick([(items) => items.find((i) => i.label === 'snap1'), (items) => items[0]]);
  const warnings = answer('showWarningMessage', ['Restore']);
  await vscode.commands.executeCommand('lima.snapshots', item(api, 'vm-q'));
  assert.deepEqual(lists[0], ['$(add) New snapshot', 'snap1']);
  assert.deepEqual(warnings, ['Restore snapshot snap1?']);
  assert.match(calls(), /^--tty=false snapshot apply --tag=snap1 vm-q$/m);
});

/** out prints the lines of the suite with a prefix the runner picks out of the VS Code output. */
function out(text: string): void {
  for (const line of text.split('\n')) {
    console.log(`it| ${line}`);
  }
}

export async function run(): Promise<void> {
  const ext = vscode.extensions.getExtension<Api>('fqix.lima-desktop-vscode');
  assert.ok(ext, 'extension not found');
  const api = await ext.activate();
  await api.controller.refreshNow();

  let failed = 0;
  const started = Date.now();
  for (const [i, [name, fn]] of tests.entries()) {
    const step = `[${i + 1}/${tests.length}]`;
    const t0 = Date.now();
    out(`${step} ⏳ ${name} ...`);
    try {
      await fn(api);
      out(`${step} ✅ ${name}  ${Date.now() - t0}ms`);
    } catch (err) {
      failed++;
      out(`${step} ❌ ${name}\n${err instanceof Error ? (err.stack ?? err.message) : String(err)}`);
    }
  }
  out(`${tests.length - failed} passed, ${failed} failed in ${((Date.now() - started) / 1000).toFixed(1)}s`);
  if (failed > 0) {
    throw new Error(`${failed} integration test(s) failed`);
  }
}
