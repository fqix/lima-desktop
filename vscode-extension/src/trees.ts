// The two tree views: the instances, and the Kubernetes clusters with their nodes.
import * as vscode from 'vscode';
import { clusterNodes, type Cluster, type Membership } from './clusters';
import type { Controller, Operation } from './controller';
import { formatSize, joinParts } from './format';
import { StatusBroken, StatusRunning, StatusStopped, type Instance } from './limactl';

const t = vscode.l10n.t;

export function statusLabel(status: string): string {
  switch (status) {
    case StatusRunning:
      return t('Running');
    case StatusStopped:
      return t('Stopped');
    case StatusBroken:
      return t('Broken');
    default:
      return status;
  }
}

/** operationLabel names an operation in progress, in the words of Lima Desktop. */
export function operationLabel(op: Operation): string {
  switch (op) {
    case 'start':
      return t('Starting');
    case 'stop':
      return t('Stopping');
    case 'restart':
      return t('Restarting');
    case 'delete':
      return t('Deleting');
    case 'create':
      return t('Creating');
    case 'clone':
      return t('Cloning');
    case 'rename':
      return t('Renaming');
    case 'edit':
      return t('Saving configuration');
    case 'protect':
      return t('Updating');
    case 'snapshot':
      return t('Processing snapshot');
  }
}

function roleLabel(m: Membership): string {
  return m.role === 'control-plane' ? t('{0} control plane', m.cluster) : t('{0} worker', m.cluster);
}

/** InstanceItem is an instance, in the instance list or as the node of a cluster. */
export class InstanceItem extends vscode.TreeItem {
  constructor(
    readonly instanceName: string,
    inst: Instance | undefined,
    controller: Controller,
    idPrefix: string,
    showCluster: boolean,
  ) {
    super(instanceName, vscode.TreeItemCollapsibleState.None);
    this.id = `${idPrefix}${instanceName}`;
    const busy = controller.busy.get(instanceName);
    const member = controller.members.get(instanceName);

    if (!inst) {
      // A node recorded in clusters.json whose instance is gone.
      this.iconPath = new vscode.ThemeIcon('question', new vscode.ThemeColor('problemsWarningIcon.foreground'));
      this.description = t('missing');
      this.tooltip = t('Instance "{0}" does not exist.', instanceName);
      this.contextValue = 'missing';
      return;
    }

    const status = inst.status.toLowerCase();
    const state = [StatusRunning, StatusStopped, StatusBroken].includes(inst.status) ? status : 'other';
    this.contextValue = busy
      ? 'instance.busy'
      : `instance.${state}${inst.protected ? '.protected' : ''}${member ? '.cluster' : ''}`;

    if (busy) {
      this.iconPath = new vscode.ThemeIcon('loading~spin');
    } else if (inst.status === StatusRunning) {
      this.iconPath = new vscode.ThemeIcon('vm-running', new vscode.ThemeColor('testing.iconPassed'));
    } else if (inst.status === StatusBroken) {
      this.iconPath = new vscode.ThemeIcon('error', new vscode.ThemeColor('testing.iconFailed'));
    } else {
      this.iconPath = new vscode.ThemeIcon('vm-outline');
    }

    const progress = busy ? controller.progress.get(instanceName) : undefined;
    this.description = joinParts([
      busy ? operationLabel(busy) : statusLabel(inst.status),
      progress,
      !busy && showCluster && member && roleLabel(member),
      !busy && !showCluster && member?.role === 'control-plane' && t('control plane'),
      !busy && inst.cpus ? t('{0} CPU', inst.cpus) : undefined,
      !busy && formatSize(inst.memory),
      !busy && inst.protected && t('protected'),
    ]);

    const md = new vscode.MarkdownString(undefined, true);
    md.appendMarkdown(`**${escape(instanceName)}** — ${escape(statusLabel(inst.status))}\n\n`);
    const rows: Array<[string, string | undefined]> = [
      [t('Cluster'), member && roleLabel(member)],
      [t('VM type'), inst.vmType],
      [t('Architecture'), inst.arch],
      [t('CPUs'), inst.cpus?.toString()],
      [t('Memory'), formatSize(inst.memory)],
      [t('Disk'), formatSize(inst.disk)],
      [t('SSH'), inst.sshLocalPort ? `${inst.sshAddress || '127.0.0.1'}:${inst.sshLocalPort}` : undefined],
      [t('Directory'), inst.dir],
    ];
    for (const [key, value] of rows) {
      if (value) {
        md.appendMarkdown(`${escape(key)}: \`${value.replace(/`/g, "'")}\`  \n`);
      }
    }
    for (const err of inst.errors ?? []) {
      md.appendMarkdown(`\n$(error) ${escape(err)}`);
    }
    this.tooltip = md;
  }
}

function escape(text: string): string {
  return text.replace(/[\\`*_{}[\]()#+\-.!|<>]/g, '\\$&');
}

export class InstancesProvider implements vscode.TreeDataProvider<InstanceItem> {
  readonly onDidChangeTreeData: vscode.Event<void>;

  constructor(private readonly controller: Controller) {
    this.onDidChangeTreeData = controller.onDidChange;
  }

  getTreeItem(item: InstanceItem): vscode.TreeItem {
    return item;
  }

  getChildren(): InstanceItem[] {
    return [...this.controller.instances]
      .sort((a, b) => a.name.localeCompare(b.name))
      .map((inst) => new InstanceItem(inst.name, inst, this.controller, 'instance:', true));
  }
}

/** ClusterItem is a cluster; its children are its nodes. */
export class ClusterItem extends vscode.TreeItem {
  constructor(
    readonly cluster: Cluster,
    controller: Controller,
  ) {
    super(cluster.name, vscode.TreeItemCollapsibleState.Expanded);
    this.id = `cluster:${cluster.name}`;
    const names = clusterNodes(cluster);
    const nodes = names.map((n) => controller.instance(n));
    const running = nodes.filter((n) => n?.status === StatusRunning).length;
    const total = nodes.length;
    const busy = names.map((n) => controller.busy.get(n)).find((op) => op !== undefined);
    // cluster.<running|stopped|partial|busy>: which of start and stop the menu offers.
    this.contextValue = busy
      ? 'cluster.busy'
      : `cluster.${running === 0 ? 'stopped' : running === total ? 'running' : 'partial'}`;

    let color: vscode.ThemeColor | undefined;
    let state: string;
    if (busy) {
      state = operationLabel(busy);
    } else if (cluster.incomplete) {
      color = new vscode.ThemeColor('problemsWarningIcon.foreground');
      state = t('creation not finished');
    } else if (running === total) {
      color = new vscode.ThemeColor('testing.iconPassed');
      state = t('Running');
    } else if (running === 0) {
      state = t('Stopped');
    } else {
      color = new vscode.ThemeColor('problemsWarningIcon.foreground');
      state = t('{0} of {1} nodes running', running, total);
    }
    this.iconPath = busy ? new vscode.ThemeIcon('loading~spin') : new vscode.ThemeIcon('server-environment', color);
    this.description = joinParts([
      state,
      t('{0} nodes', total),
      cluster.apiPort ? t('API :{0}', cluster.apiPort) : undefined,
    ]);

    const md = new vscode.MarkdownString();
    md.appendMarkdown(`**${escape(cluster.name)}** — ${escape(state)}\n\n`);
    const c = cluster.components;
    const rows: Array<[string, string | undefined]> = [
      [t('Control plane'), cluster.controlPlane],
      [t('Workers'), cluster.workers.join(', ') || undefined],
      [t('API server'), cluster.apiPort ? `https://127.0.0.1:${cluster.apiPort}` : undefined],
      [t('Kubernetes'), cluster.release],
      ['CNI', component(c?.cni)],
      ['CSI', component(c?.csi)],
      ['Ingress', component(c?.ingress)],
    ];
    for (const [key, value] of rows) {
      if (value) {
        md.appendMarkdown(`${escape(key)}: \`${value.replace(/`/g, "'")}\`  \n`);
      }
    }
    this.tooltip = md;
  }
}

function component(c: { id?: string; version?: string } | undefined): string | undefined {
  if (!c?.id || c.id === 'none') {
    return undefined;
  }
  return c.version ? `${c.id} ${c.version}` : c.id;
}

export class ClustersProvider implements vscode.TreeDataProvider<ClusterItem | InstanceItem> {
  readonly onDidChangeTreeData: vscode.Event<void>;

  constructor(private readonly controller: Controller) {
    this.onDidChangeTreeData = controller.onDidChange;
  }

  getTreeItem(item: ClusterItem | InstanceItem): vscode.TreeItem {
    return item;
  }

  getChildren(parent?: ClusterItem | InstanceItem): Array<ClusterItem | InstanceItem> {
    if (!parent) {
      return [...this.controller.clusters]
        .sort((a, b) => a.name.localeCompare(b.name))
        .map((c) => new ClusterItem(c, this.controller));
    }
    if (parent instanceof ClusterItem) {
      return clusterNodes(parent.cluster).map(
        (n) => new InstanceItem(n, this.controller.instance(n), this.controller, `cluster:${parent.cluster.name}/`, false),
      );
    }
    return [];
  }
}
