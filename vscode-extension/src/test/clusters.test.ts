import assert from 'node:assert/strict';
import * as fs from 'node:fs';
import * as os from 'node:os';
import * as path from 'node:path';
import { describe, it } from 'node:test';
import { clusterNodes, exportKubeconfig, memberships, parseClusters, readClusters, rewriteKubeconfigPort } from '../clusters';

const record = {
  name: 'k8s',
  controlPlane: 'k8s-cp',
  workers: ['k8s-w1', 'k8s-w2'],
  apiPort: 16443,
  release: 'v1.35',
  components: { cni: { id: 'flannel', version: 'v0.28.9' } },
  createdAt: '2026-12-09T16:00:00Z',
  // Runtime fields Lima Desktop does not write, but which must not break parsing.
  phase: '',
};

describe('parseClusters', () => {
  it('reads the fields it uses and ignores the others', () => {
    const [c] = parseClusters(JSON.stringify([record]));
    assert.equal(c.name, 'k8s');
    assert.deepEqual(c.workers, ['k8s-w1', 'k8s-w2']);
    assert.equal(c.apiPort, 16443);
    assert.equal(c.components?.cni?.id, 'flannel');
    assert.equal(c.incomplete, false);
  });
  it('skips records without a name or control plane and tolerates a null worker list', () => {
    const clusters = parseClusters(JSON.stringify([{ name: 'x' }, null, { ...record, workers: null, incomplete: true }]));
    assert.equal(clusters.length, 1);
    assert.deepEqual(clusters[0].workers, []);
    assert.equal(clusters[0].incomplete, true);
  });
  it('skips records whose names are not instance names, as Lima Desktop does', () => {
    const clusters = parseClusters(
      JSON.stringify([{ ...record, name: '../../evil' }, { ...record, controlPlane: '-x' }, { ...record, workers: ['ok', '../w'] }]),
    );
    assert.equal(clusters.length, 1);
    assert.deepEqual(clusters[0].workers, ['ok']);
  });
  it('rejects something that is not a list', () => {
    assert.throws(() => parseClusters('{}'), /expected a list/);
  });
});

describe('readClusters', () => {
  it('gives no clusters when the file does not exist', async () => {
    assert.deepEqual(await readClusters(path.join(os.tmpdir(), 'no-such-dir-lima', 'clusters.json')), []);
  });
});

describe('memberships', () => {
  it('maps every node to its cluster and role', () => {
    const [c] = parseClusters(JSON.stringify([record]));
    const m = memberships([c]);
    assert.deepEqual(m.get('k8s-cp'), { cluster: 'k8s', role: 'control-plane' });
    assert.deepEqual(m.get('k8s-w2'), { cluster: 'k8s', role: 'worker' });
    assert.equal(m.get('other'), undefined);
    assert.deepEqual(clusterNodes(c), ['k8s-cp', 'k8s-w1', 'k8s-w2']);
  });
});

const kubeconfig = `apiVersion: v1
clusters:
- cluster:
    certificate-authority-data: abc
    server: https://127.0.0.1:6443
  name: kubernetes
`;

describe('rewriteKubeconfigPort', () => {
  it('points the server at the API port on the host', () => {
    assert.match(rewriteKubeconfigPort(kubeconfig, 16443), /^ {4}server: https:\/\/127\.0\.0\.1:16443$/m);
  });
  it('leaves the kubeconfig alone without a port', () => {
    assert.equal(rewriteKubeconfigPort(kubeconfig, 0), kubeconfig);
  });
});

describe('exportKubeconfig', () => {
  it('writes the rewritten kubeconfig readable by the owner only', { skip: process.platform === 'win32' }, async () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'lima-vscode-kube-'));
    const cpDir = path.join(dir, 'k8s-cp');
    fs.mkdirSync(path.join(cpDir, 'copied-from-guest'), { recursive: true });
    fs.writeFileSync(path.join(cpDir, 'copied-from-guest', 'kubeconfig.yaml'), kubeconfig);
    const target = path.join(dir, '_desktop', 'kubeconfigs', 'k8s.yaml');
    const [c] = parseClusters(JSON.stringify([record]));
    await exportKubeconfig(c, cpDir, target);
    assert.match(fs.readFileSync(target, 'utf8'), /127\.0\.0\.1:16443/);
    assert.equal(fs.statSync(target).mode & 0o777, 0o600);
  });
});
