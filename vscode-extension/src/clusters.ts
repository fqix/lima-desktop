// The Kubernetes clusters recorded by Lima Desktop in _desktop/clusters.json. The extension only
// reads that file; creating, changing and deleting clusters stays with the desktop app.
import * as fs from 'node:fs/promises';
import * as path from 'node:path';
import { isValidName } from './limactl';
import { guestKubeconfig } from './paths';

export interface ClusterComponent {
  id?: string;
  version?: string;
}

/** The fields of a cluster record (ClusterInfo in internal/service) that the extension uses. */
export interface Cluster {
  name: string;
  controlPlane: string;
  workers: string[];
  apiPort: number;
  release?: string;
  components?: {
    cni?: ClusterComponent;
    csi?: ClusterComponent;
    ingress?: ClusterComponent;
  };
  /** The creation did not run to the end; the cluster may not be usable. */
  incomplete?: boolean;
}

export type NodeRole = 'control-plane' | 'worker';

export interface Membership {
  cluster: string;
  role: NodeRole;
}

/** parseClusters parses the content of clusters.json, skipping records it cannot use. */
export function parseClusters(content: string): Cluster[] {
  const data: unknown = JSON.parse(content);
  if (!Array.isArray(data)) {
    throw new Error('clusters.json: expected a list');
  }
  const clusters: Cluster[] = [];
  for (const item of data) {
    if (!item || typeof item !== 'object') {
      continue;
    }
    const c = item as Partial<Cluster>;
    // Lima Desktop skips records whose names are not valid instance names; so does the extension,
    // which also uses the name in the path of the exported kubeconfig.
    if (typeof c.name !== 'string' || typeof c.controlPlane !== 'string' || !isValidName(c.name) || !isValidName(c.controlPlane)) {
      continue;
    }
    clusters.push({
      name: c.name,
      controlPlane: c.controlPlane,
      workers: Array.isArray(c.workers) ? c.workers.filter((w): w is string => typeof w === 'string' && isValidName(w)) : [],
      apiPort: typeof c.apiPort === 'number' ? c.apiPort : 0,
      release: c.release,
      components: c.components,
      incomplete: c.incomplete === true,
    });
  }
  return clusters;
}

/** readClusters reads clusters.json; a missing file means there are no clusters. */
export async function readClusters(file: string): Promise<Cluster[]> {
  let content: string;
  try {
    content = await fs.readFile(file, 'utf8');
  } catch (err) {
    if ((err as NodeJS.ErrnoException).code === 'ENOENT') {
      return [];
    }
    throw err;
  }
  return parseClusters(content);
}

/** memberships maps every instance that belongs to a cluster to that cluster and its role. */
export function memberships(clusters: Cluster[]): Map<string, Membership> {
  const result = new Map<string, Membership>();
  for (const c of clusters) {
    result.set(c.controlPlane, { cluster: c.name, role: 'control-plane' });
    for (const w of c.workers) {
      result.set(w, { cluster: c.name, role: 'worker' });
    }
  }
  return result;
}

/** clusterNodes returns the instances of a cluster, the control plane first. */
export function clusterNodes(c: Cluster): string[] {
  return [c.controlPlane, ...c.workers];
}

const kubeconfigServerRE = /^([ \t]*server:[ \t]*https:\/\/[^:\s]+):[0-9]+[ \t]*$/gm;

/**
 * rewriteKubeconfigPort points the server of a kubeconfig at the API port forwarded to the host,
 * like rewriteKubeconfigPort in internal/lima/k8s.go.
 */
export function rewriteKubeconfigPort(kubeconfig: string, apiPort: number): string {
  if (!apiPort) {
    return kubeconfig;
  }
  return kubeconfig.replace(kubeconfigServerRE, `$1:${apiPort}`);
}

/**
 * exportKubeconfig writes the kubeconfig of a cluster to target with the port rewritten, the same
 * file Lima Desktop writes when it exports one. It reads the copy the k8s template keeps in the
 * directory of the control plane, which exists once the control plane has run.
 */
export async function exportKubeconfig(cluster: Cluster, controlPlaneDir: string, target: string): Promise<void> {
  const content = await fs.readFile(guestKubeconfig(controlPlaneDir), 'utf8');
  await fs.mkdir(path.dirname(target), { recursive: true, mode: 0o700 });
  // The kubeconfig holds the administrator certificate and private key, so only the current user
  // may read it.
  await fs.writeFile(target, rewriteKubeconfigPort(content, cluster.apiPort), { mode: 0o600 });
  await fs.chmod(target, 0o600);
}
