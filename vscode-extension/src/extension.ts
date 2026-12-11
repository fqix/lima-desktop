// Entry point of the extension: the views and commands for Lima instances and the Kubernetes
// clusters built with Lima Desktop.
import * as fs from 'node:fs';
import * as os from 'node:os';
import * as path from 'node:path';
import * as vscode from 'vscode';
import { exportKubeconfig, type Cluster } from './clusters';
import { Controller, errorMessage, expandHome } from './controller';
import { findDesktopApp, launchDesktopApp } from './desktop-app';
import { formatSize } from './format';
import { StatusRunning } from './limactl';
import { exportedKubeconfig } from './paths';
import { registerManageCommands } from './manage';
import { resolveCluster, resolveInstance } from './pick';
import { connectRemote } from './remote';
import { sshCommand } from './ssh-config';
import { ClustersProvider, InstanceItem, InstancesProvider } from './trees';

const t = vscode.l10n.t;

/** What activate returns; the integration tests use it to look at the views. */
export interface Api {
  controller: Controller;
  instances: InstancesProvider;
  clusters: ClustersProvider;
}

export async function activate(context: vscode.ExtensionContext): Promise<Api> {
  const controller = new Controller();
  context.subscriptions.push(controller);
  const instances = new InstancesProvider(controller);
  const clusters = new ClustersProvider(controller);

  const instancesView = vscode.window.createTreeView('lima.instances', {
    treeDataProvider: instances,
    showCollapseAll: false,
  });
  const clustersView = vscode.window.createTreeView('lima.clusters', {
    treeDataProvider: clusters,
    showCollapseAll: true,
  });
  const updatePolling = () => controller.setPolling(instancesView.visible || clustersView.visible);
  context.subscriptions.push(
    instancesView,
    clustersView,
    instancesView.onDidChangeVisibility(updatePolling),
    clustersView.onDidChangeVisibility(updatePolling),
    vscode.workspace.onDidChangeConfiguration((e) => {
      if (e.affectsConfiguration('lima.limactlPath')) {
        void controller.init();
      }
    }),
  );

  const register = (id: string, fn: (...args: any[]) => unknown) =>
    context.subscriptions.push(vscode.commands.registerCommand(id, fn));

  register('lima.refresh', () => controller.init());
  register('lima.showOutput', () => controller.output.show());
  register('lima.openDesktopApp', () => openDesktopApp(controller));
  registerManageCommands(controller, register);

  register('lima.start', async (item?: InstanceItem) => {
    const name = await resolveInstance(controller, item, (i) => i.status !== StatusRunning);
    if (name) {
      await controller.run(name, 'start', t('Starting {0}', name), t('Could not start {0}', name), (limactl, onLine, signal) =>
        limactl.start(name, { onLine, signal }),
      );
    }
  });
  register('lima.stop', (item?: InstanceItem) => stop(controller, item, false));
  register('lima.forceStop', (item?: InstanceItem) => stop(controller, item, true));
  register('lima.restart', async (item?: InstanceItem) => {
    const name = await resolveInstance(controller, item, (i) => i.status === StatusRunning);
    if (name) {
      await controller.run(name, 'restart', t('Restarting {0}', name), t('Could not restart {0}', name), (limactl, onLine, signal) =>
        limactl.restart(name, { onLine, signal }),
      );
    }
  });
  register('lima.delete', (item?: InstanceItem) => deleteInstance(controller, item));

  register('lima.openShell', async (item?: InstanceItem) => {
    const name = await resolveInstance(controller, item, (i) => i.status === StatusRunning);
    if (name && controller.limactl) {
      const terminal = vscode.window.createTerminal({
        name: `Lima: ${name}`,
        shellPath: controller.limactl.bin,
        shellArgs: controller.limactl.shellArgs(name),
        env: controller.limactl.env,
        // limactl shell changes to the same directory inside the instance; the home directory is
        // mounted by default, the workspace folder may not be.
        cwd: os.homedir(),
        iconPath: new vscode.ThemeIcon('vm'),
      });
      terminal.show();
    }
  });
  register('lima.connectRemote', async (item?: InstanceItem) => {
    const name = await resolveInstance(controller, item, (i) => i.status === StatusRunning);
    if (name) {
      await connectRemote(controller, name, false);
    }
  });
  register('lima.connectRemoteNewWindow', async (item?: InstanceItem) => {
    const name = await resolveInstance(controller, item, (i) => i.status === StatusRunning);
    if (name) {
      await connectRemote(controller, name, true);
    }
  });
  register('lima.copySshCommand', async (item?: InstanceItem) => {
    const name = await resolveInstance(controller, item, (i) => i.status === StatusRunning);
    const inst = name ? controller.instance(name) : undefined;
    if (inst) {
      await vscode.env.clipboard.writeText(sshCommand(inst.name, inst.sshConfigFile || path.join(inst.dir, 'ssh.config')));
      void vscode.window.showInformationMessage(t('Copied the SSH command of {0}.', inst.name));
    }
  });
  register('lima.openConfig', (item?: InstanceItem) => openInstanceFile(controller, item, 'lima.yaml'));
  register('lima.openLog', (item?: InstanceItem) => openInstanceFile(controller, item, 'ha.stderr.log'));

  register('lima.cluster.openTerminal', async (item?: unknown) => {
    const cluster = await resolveCluster(controller, item);
    const kubeconfig = cluster && (await clusterKubeconfig(controller, cluster));
    if (cluster && kubeconfig) {
      const terminal = vscode.window.createTerminal({
        name: `kubectl: ${cluster.name}`,
        env: { KUBECONFIG: kubeconfig },
        iconPath: new vscode.ThemeIcon('server-environment'),
      });
      terminal.show();
      // Typed but not run, as a hint of what the terminal is for.
      terminal.sendText('kubectl get nodes -o wide', false);
    }
  });
  register('lima.cluster.copyKubeconfigPath', async (item?: unknown) => {
    const cluster = await resolveCluster(controller, item);
    const kubeconfig = cluster && (await clusterKubeconfig(controller, cluster));
    if (kubeconfig) {
      await vscode.env.clipboard.writeText(kubeconfig);
      void vscode.window.showInformationMessage(t('Copied: {0}', kubeconfig));
    }
  });
  register('lima.cluster.openKubeconfig', async (item?: unknown) => {
    const cluster = await resolveCluster(controller, item);
    const kubeconfig = cluster && (await clusterKubeconfig(controller, cluster));
    if (kubeconfig) {
      await vscode.window.showTextDocument(vscode.Uri.file(kubeconfig), { preview: true });
    }
  });

  updatePolling();
  await controller.init();
  return { controller, instances, clusters };
}

export function deactivate(): void {
  // Everything is disposed through context.subscriptions.
}

async function stop(controller: Controller, item: InstanceItem | undefined, force: boolean): Promise<void> {
  const name = await resolveInstance(controller, item, (i) => i.status !== 'Stopped');
  if (!name) {
    return;
  }
  if (force) {
    const confirm = t('Force Stop');
    const choice = await vscode.window.showWarningMessage(
      t('Force stop {0}?', name),
      {
        modal: true,
        detail: t('This is like pulling the plug: data the VM has not written to disk is lost. Only do this when a normal stop does not respond.'),
      },
      confirm,
    );
    if (choice !== confirm) {
      return;
    }
  }
  await controller.run(
    name,
    'stop',
    force ? t('Force stopping {0}', name) : t('Stopping {0}', name),
    t('Could not stop {0}', name),
    (limactl, onLine, signal) =>
    limactl.stop(name, force, { onLine, signal }),
  );
}

async function deleteInstance(controller: Controller, item: InstanceItem | undefined): Promise<void> {
  const name = await resolveInstance(controller, item, (i) => !i.protected && !controller.members.has(i.name));
  const inst = name ? controller.instance(name) : undefined;
  if (!name || !inst) {
    return;
  }
  if (inst.protected) {
    void vscode.window.showWarningMessage(t('"{0}" is protected; remove the protection first (limactl unprotect).', name));
    return;
  }
  const member = controller.members.get(name);
  if (member) {
    // Deleting a node behind the back of Lima Desktop would leave the cluster record pointing
    // at an instance that is gone; nodes and clusters are removed in the app.
    const open = t('Open Lima Desktop');
    const choice = await vscode.window.showWarningMessage(
      t('"{0}" is a node of cluster "{1}". Remove nodes and clusters in Lima Desktop.', name, member.cluster),
      open,
    );
    if (choice === open) {
      await openDesktopApp(controller);
    }
    return;
  }
  const confirm = t('Delete');
  const running = inst.status === 'Running';
  const choice = await vscode.window.showWarningMessage(
    t('Delete instance {0}?', name),
    {
      modal: true,
      detail: [
        t('The instance disk ({0}) and all data on it will be deleted. This cannot be undone.', formatSize(inst.disk) || '?'),
        running ? t('The instance is running and is stopped first.') : '',
      ]
        .filter(Boolean)
        .join('\n\n'),
    },
    confirm,
  );
  if (choice !== confirm) {
    return;
  }
  await controller.run(name, 'delete', t('Deleting {0}', name), t('Could not delete {0}', name), (limactl, onLine, signal) =>
    limactl.delete(name, running, { onLine, signal }),
  );
}

async function openInstanceFile(controller: Controller, item: InstanceItem | undefined, file: string): Promise<void> {
  const name = await resolveInstance(controller, item, () => true);
  const inst = name ? controller.instance(name) : undefined;
  if (!inst) {
    return;
  }
  const target = path.join(inst.dir, file);
  if (!fs.existsSync(target)) {
    void vscode.window.showWarningMessage(t('{0} does not exist.', target));
    return;
  }
  await vscode.window.showTextDocument(vscode.Uri.file(target), { preview: true });
}

/**
 * clusterKubeconfig exports the kubeconfig of a cluster again from the control plane, the way
 * Lima Desktop does, and returns its path. When the control plane has not written one, an
 * earlier export is used if there is one.
 */
async function clusterKubeconfig(controller: Controller, cluster: Cluster): Promise<string | undefined> {
  const target = exportedKubeconfig(controller.limaHomeDir, cluster.name);
  const cp = controller.instance(cluster.controlPlane);
  if (cp) {
    try {
      await exportKubeconfig(cluster, cp.dir, target);
      return target;
    } catch (err) {
      controller.output.warn(`[${cluster.name}] export kubeconfig: ${errorMessage(err)}`);
    }
  }
  if (fs.existsSync(target)) {
    return target;
  }
  void vscode.window.showErrorMessage(
    t('The kubeconfig of cluster "{0}" is not available yet; start its control plane "{1}" first.', cluster.name, cluster.controlPlane),
  );
  return undefined;
}

async function openDesktopApp(controller: Controller): Promise<void> {
  const configured = vscode.workspace.getConfiguration('lima').get<string>('desktopApp.path')?.trim();
  const app = findDesktopApp(configured ? expandHome(configured) : undefined, process.platform, process.env, os.homedir());
  try {
    await launchDesktopApp(app, process.platform);
  } catch (err) {
    controller.output.warn(`open Lima Desktop: ${errorMessage(err)}`);
    const download = t('Download');
    const choice = await vscode.window.showWarningMessage(t('Lima Desktop was not found.'), download);
    if (choice === download) {
      await vscode.env.openExternal(vscode.Uri.parse('https://github.com/fqix/lima-desktop#installation'));
    }
  }
}
