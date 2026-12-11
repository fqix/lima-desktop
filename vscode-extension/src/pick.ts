// Working out what a command acts on: the tree item it was invoked on, or one the user picks
// when it came from the command palette.
import * as vscode from 'vscode';
import type { Cluster } from './clusters';
import type { Controller } from './controller';
import type { Instance } from './limactl';
import { ClusterItem, InstanceItem, statusLabel } from './trees';

const t = vscode.l10n.t;

export async function resolveInstance(
  controller: Controller,
  item: unknown,
  filter: (inst: Instance) => boolean,
): Promise<string | undefined> {
  if (item instanceof InstanceItem) {
    return item.instanceName;
  }
  if (!controller.limactl) {
    void vscode.window.showErrorMessage(t('limactl was not found.'));
    return undefined;
  }
  await controller.refreshNow();
  const candidates = controller.instances.filter(filter);
  if (candidates.length === 0) {
    void vscode.window.showInformationMessage(t('No instance to do this with.'));
    return undefined;
  }
  const picked = await vscode.window.showQuickPick(
    candidates.map((i) => ({ label: i.name, description: statusLabel(i.status) })),
    { placeHolder: t('Choose an instance') },
  );
  return picked?.label;
}

export async function resolveCluster(controller: Controller, item: unknown): Promise<Cluster | undefined> {
  if (item instanceof ClusterItem) {
    return item.cluster;
  }
  await controller.refreshNow();
  if (controller.clusters.length === 0) {
    void vscode.window.showInformationMessage(t('No cluster to do this with.'));
    return undefined;
  }
  const picked = await vscode.window.showQuickPick(
    controller.clusters.map((c) => ({ label: c.name, cluster: c })),
    { placeHolder: t('Choose a cluster') },
  );
  return picked?.cluster;
}
