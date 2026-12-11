// Managing instances and clusters beyond start and stop: the creation wizard, clone, rename,
// protection, configuration, snapshots, and starting or stopping a cluster as a whole. The steps
// and the wording follow Lima Desktop.
import * as vscode from 'vscode';
import { clusterNodes, type Cluster } from './clusters';
import { errorMessage, type Controller, type Log } from './controller';
import {
  isValidName,
  isValidSnapshotTag,
  StatusRunning,
  StatusStopped,
  type CreateOptions,
  type Info,
  type Limactl,
  type Resources,
} from './limactl';
import { resolveCluster, resolveInstance } from './pick';
import { categoryOrder, describeTemplates, suggestName, type TemplateInfo } from './templates';

const t = vscode.l10n.t;

export function registerManageCommands(
  controller: Controller,
  register: (id: string, fn: (...args: any[]) => unknown) => void,
): void {
  register('lima.create', () => createInstance(controller));
  register('lima.clone', (item?: unknown) => cloneInstance(controller, item));
  register('lima.rename', (item?: unknown) => renameInstance(controller, item));
  register('lima.protect', (item?: unknown) => protect(controller, item, true));
  register('lima.unprotect', (item?: unknown) => protect(controller, item, false));
  register('lima.editConfig', (item?: unknown) => editConfig(controller, item));
  register('lima.snapshots', (item?: unknown) => snapshots(controller, item));
  register('lima.cluster.start', (item?: unknown) => startCluster(controller, item));
  register('lima.cluster.stop', (item?: unknown) => stopCluster(controller, item));
  register('lima.cluster.showNodes', (item?: unknown) => showNodes(controller, item));
}

// ---- Names and sizes ----

/** nameError checks a new instance name the way the wizard of Lima Desktop does. */
function nameError(controller: Controller, value: string, current?: string): string | undefined {
  if (value === '') {
    return t('Enter a name for the instance');
  }
  if (!isValidName(value)) {
    return t('Letters and digits only, with . _ - allowed in between');
  }
  if (value !== current && controller.instances.some((i) => i.name === value)) {
    return t('An instance with this name already exists');
  }
  return undefined;
}

function takenNames(controller: Controller): Set<string> {
  return new Set(controller.instances.map((i) => i.name));
}

/** parseCount parses a CPU count: a positive integer, or empty for none. */
function parseCount(value: string): number | undefined | null {
  if (value.trim() === '') {
    return undefined;
  }
  const n = Number(value);
  return Number.isInteger(n) && n > 0 ? n : null;
}

/** parseSize parses a size in GiB: a positive number, or empty for none. */
function parseSize(value: string): number | undefined | null {
  if (value.trim() === '') {
    return undefined;
  }
  const n = Number(value);
  return Number.isFinite(n) && n > 0 ? n : null;
}

function round1(n: number): number {
  return Math.round(n * 10) / 10;
}

interface SizeStep {
  title: string;
  step: number;
  totalSteps: number;
}

/**
 * askResources asks for CPUs, memory and disk one after the other. With current set the fields
 * start with the current values and must not be emptied; the disk cannot shrink. It returns
 * undefined when the user cancels.
 */
async function askResources(
  steps: SizeStep,
  hints: Resources,
  current?: Resources,
): Promise<Resources | undefined> {
  const ask = async (
    step: number,
    prompt: string,
    hint: number | undefined,
    currentValue: number | undefined,
    parse: (v: string) => number | undefined | null,
    invalid: string,
    extra?: (n: number) => string | undefined,
  ): Promise<number | undefined | false> => {
    const value = await vscode.window.showInputBox({
      title: `${steps.title} (${step}/${steps.totalSteps})`,
      prompt,
      value: currentValue === undefined ? '' : String(currentValue),
      placeHolder: hint === undefined ? t('Template default') : t('Template default: {0}', hint),
      ignoreFocusOut: true,
      validateInput: (v) => {
        const n = parse(v);
        if (n === null || (n === undefined && current)) {
          return invalid;
        }
        return n === undefined ? undefined : extra?.(n);
      },
    });
    return value === undefined ? false : (parse(value) ?? undefined);
  };
  const cpus = await ask(steps.step, t('CPUs'), hints.cpus, current?.cpus, parseCount, t('CPUs must be a positive whole number'));
  if (cpus === false) {
    return undefined;
  }
  const memoryGiB = await ask(
    steps.step + 1,
    t('Memory (GiB)'),
    hints.memoryGiB,
    current?.memoryGiB,
    parseSize,
    t('Memory must be greater than 0'),
  );
  if (memoryGiB === false) {
    return undefined;
  }
  const diskGiB = await ask(
    steps.step + 2,
    t('Disk (GiB)'),
    hints.diskGiB,
    current?.diskGiB,
    parseSize,
    t('Disk must be greater than 0'),
    (n) => (current?.diskGiB !== undefined && n < current.diskGiB ? t('The disk can only grow, not shrink') : undefined),
  );
  if (diskGiB === false) {
    return undefined;
  }
  return { cpus, memoryGiB, diskGiB };
}

// ---- New instance ----

/** The category names of the template README, as Lima Desktop shows them. */
function categoryLabel(category: string): string {
  switch (category) {
    case 'Default':
      return t('Default');
    case 'Linux distributions':
      return t('Linux distributions');
    case 'Container engines':
      return t('Container engines');
    case 'Container orchestration':
      return t('Kubernetes & orchestration');
    case 'Container image builders':
      return t('Image builders');
    case 'Non-Linux':
      return t('Non-Linux');
    case 'Alternative package managers':
      return t('Package managers');
    case 'Optional feature enablers':
      return t('Feature examples');
    default:
      return t('Other');
  }
}

type TemplateChoice = { template: string } | { file: string };

async function pickTemplate(controller: Controller, title: string): Promise<{ choice: TemplateChoice; info: Info } | undefined> {
  const qp = vscode.window.createQuickPick<vscode.QuickPickItem & { template?: TemplateInfo; custom?: boolean }>();
  qp.title = `${title} (1/6)`;
  qp.placeholder = t('Search the templates by name or description, for example docker, kubernetes, fedora');
  qp.matchOnDescription = true;
  qp.ignoreFocusOut = true;
  qp.busy = true;
  // Registered before the templates are loaded, so that closing the list meanwhile is noticed.
  let hidden = false;
  let accepted: (() => void) | undefined;
  const closed = new Promise<void>((resolve) => {
    qp.onDidHide(() => {
      hidden = true;
      resolve();
    });
    accepted = resolve;
  });
  qp.onDidAccept(() => accepted?.());
  qp.show();

  let info: Info;
  try {
    info = await controller.limactl!.info();
  } catch (err) {
    qp.dispose();
    void vscode.window.showErrorMessage(t('Could not read the template list: {0}', errorMessage(err)));
    return undefined;
  }
  if (hidden) {
    qp.dispose();
    return undefined;
  }
  const templates = describeTemplates(info.templates);
  const items: Array<vscode.QuickPickItem & { template?: TemplateInfo; custom?: boolean }> = [
    { label: t('Custom YAML'), kind: vscode.QuickPickItemKind.Separator },
    { label: `$(file) ${t('Choose a YAML file...')}`, custom: true },
  ];
  let category: string | undefined;
  for (const tpl of templates) {
    const known = categoryOrder.includes(tpl.category) ? tpl.category : '';
    if (known !== category) {
      category = known;
      items.push({ label: categoryLabel(known), kind: vscode.QuickPickItemKind.Separator });
    }
    items.push({
      label: tpl.recommended ? `$(star-full) ${tpl.name}` : tpl.name,
      description: tpl.description,
      template: tpl,
    });
  }
  qp.items = items;
  qp.activeItems = items.filter((i) => i.template?.name === 'default');
  qp.busy = false;

  await closed;
  const picked = hidden ? undefined : qp.selectedItems[0];
  qp.dispose();
  if (!picked) {
    return undefined;
  }
  if (picked.custom) {
    const files = await vscode.window.showOpenDialog({
      title,
      canSelectMany: false,
      filters: { YAML: ['yaml', 'yml'] },
    });
    return files?.[0] ? { choice: { file: files[0].fsPath }, info } : undefined;
  }
  return { choice: { template: picked.template!.name }, info };
}

async function createInstance(controller: Controller): Promise<void> {
  if (!controller.limactl) {
    void vscode.window.showErrorMessage(t('limactl was not found.'));
    return;
  }
  const title = t('New instance');
  const template = await pickTemplate(controller, title);
  if (!template) {
    return;
  }
  const { choice, info } = template;
  const base = 'template' in choice ? choice.template : (choice.file.split(/[\\/]/).at(-1) ?? 'lima').replace(/\.ya?ml$/i, '');

  await controller.refreshNow();
  const name = await vscode.window.showInputBox({
    title: `${title} (2/6)`,
    prompt: t('Instance name'),
    value: suggestName(base, takenNames(controller)),
    placeHolder: t('For example dev, k8s-node1'),
    ignoreFocusOut: true,
    validateInput: (v) => nameError(controller, v),
  });
  if (name === undefined) {
    return;
  }

  // The sizes of the default template are only a hint: an empty field keeps whatever the chosen
  // template says.
  const resources = await askResources({ title, step: 3, totalSteps: 6 }, info.defaults);
  if (!resources) {
    return;
  }

  const opts: CreateOptions = { name, ...resources, ...choice };
  const startItem = { label: t('Create and start'), start: true };
  const createItem = { label: t('Create only'), start: false };
  const confirm = await vscode.window.showQuickPick([startItem, createItem], {
    title: `${title} (6/6)`,
    placeHolder: summary(opts),
    ignoreFocusOut: true,
  });
  if (!confirm) {
    return;
  }

  const ok = await controller.run(name, 'create', t('Creating {0}', name), t('Could not create {0}', name), async (limactl, log, signal) => {
    await limactl.create(opts, { onLine: (l) => log(l), signal });
    if (confirm.start) {
      await limactl.start(name, { onLine: (l) => log(l), signal });
    }
  });
  if (ok) {
    void vscode.window.showInformationMessage(confirm.start ? t('{0} created and started', name) : t('{0} created', name));
  }
}

function summary(opts: CreateOptions): string {
  const parts = [
    opts.name,
    'template' in opts && opts.template ? opts.template : opts.file,
    opts.cpus && t('{0} CPU', opts.cpus),
    opts.memoryGiB && t('{0} GiB memory', opts.memoryGiB),
    opts.diskGiB && t('{0} GiB disk', opts.diskGiB),
  ];
  return parts.filter(Boolean).join(' · ');
}

// ---- Clone, rename, protect ----

async function cloneInstance(controller: Controller, item: unknown): Promise<void> {
  const name = await resolveInstance(controller, item, (i) => i.status === StatusStopped && !controller.members.has(i.name));
  if (!name) {
    return;
  }
  if (!(await requireStopped(controller, name)) || refuseClusterNode(controller, name)) {
    return;
  }
  const newName = await vscode.window.showInputBox({
    title: t('Clone {0}', name),
    prompt: t('Name of the copy'),
    value: suggestName(`${name}-clone`, takenNames(controller)),
    validateInput: (v) => nameError(controller, v),
  });
  if (newName === undefined) {
    return;
  }
  const ok = await controller.run(name, 'clone', t('Cloning {0}', name), t('Could not clone {0}', name), (limactl, log, signal) =>
    limactl.clone(name, newName, { onLine: (l) => log(l), signal }),
  );
  if (ok) {
    void vscode.window.showInformationMessage(t('Cloned as {0}', newName));
  }
}

async function renameInstance(controller: Controller, item: unknown): Promise<void> {
  const name = await resolveInstance(controller, item, (i) => i.status === StatusStopped && !controller.members.has(i.name));
  if (!name) {
    return;
  }
  if (!(await requireStopped(controller, name)) || refuseClusterNode(controller, name)) {
    return;
  }
  const newName = await vscode.window.showInputBox({
    title: t('Rename {0}', name),
    prompt: t('New name'),
    value: name,
    validateInput: (v) => (v === name ? t('Enter a different name') : nameError(controller, v, name)),
  });
  if (newName === undefined) {
    return;
  }
  const ok = await controller.run(name, 'rename', t('Renaming {0}', name), t('Could not rename {0}', name), (limactl, log, signal) =>
    limactl.rename(name, newName, { onLine: (l) => log(l), signal }),
  );
  if (ok) {
    void vscode.window.showInformationMessage(t('Renamed to {0}', newName));
  }
}

async function protect(controller: Controller, item: unknown, enable: boolean): Promise<void> {
  const name = await resolveInstance(controller, item, (i) => Boolean(i.protected) !== enable);
  if (!name) {
    return;
  }
  const ok = await controller.run(
    name,
    'protect',
    enable ? t('Protecting {0}', name) : t('Unprotecting {0}', name),
    enable ? t('Could not protect {0}', name) : t('Could not unprotect {0}', name),
    (limactl, log, signal) => limactl.protect(name, enable, { onLine: (l) => log(l), signal }),
  );
  if (ok) {
    void vscode.window.showInformationMessage(enable ? t('{0} is now protected', name) : t('{0} is no longer protected', name));
  }
}

async function requireStopped(controller: Controller, name: string): Promise<boolean> {
  if (controller.instance(name)?.status === StatusStopped) {
    return true;
  }
  void vscode.window.showWarningMessage(t('Stop "{0}" first.', name));
  return false;
}

/** refuseClusterNode reports, and returns true, when the instance is a node of a cluster. */
function refuseClusterNode(controller: Controller, name: string): boolean {
  const member = controller.members.get(name);
  if (!member) {
    return false;
  }
  void vscode.window.showWarningMessage(
    t('"{0}" is a node of cluster "{1}" and cannot be cloned or renamed.', name, member.cluster),
  );
  return true;
}

// ---- Configuration ----

async function editConfig(controller: Controller, item: unknown): Promise<void> {
  const name = await resolveInstance(controller, item, (i) => i.status === StatusStopped);
  const inst = name ? controller.instance(name) : undefined;
  if (!name || !inst || !(await requireStopped(controller, name))) {
    return;
  }
  const current: Resources = {
    cpus: inst.cpus,
    memoryGiB: inst.memory ? round1(inst.memory / 1024 ** 3) : undefined,
    diskGiB: inst.disk ? round1(inst.disk / 1024 ** 3) : undefined,
  };
  const wanted = await askResources({ title: t('Edit configuration of {0}', name), step: 1, totalSteps: 3 }, {}, current);
  if (!wanted) {
    return;
  }
  // Only what changed is passed, so that limactl leaves the rest of lima.yaml alone.
  const changes: Resources = {
    cpus: wanted.cpus !== current.cpus ? wanted.cpus : undefined,
    memoryGiB: wanted.memoryGiB !== current.memoryGiB ? wanted.memoryGiB : undefined,
    diskGiB: wanted.diskGiB !== current.diskGiB ? wanted.diskGiB : undefined,
  };
  if (changes.cpus === undefined && changes.memoryGiB === undefined && changes.diskGiB === undefined) {
    void vscode.window.showInformationMessage(t('Nothing changed.'));
    return;
  }
  const ok = await controller.run(name, 'edit', t('Saving the configuration of {0}', name), t('Could not update the configuration of {0}', name), (limactl, log, signal) =>
    limactl.edit(name, changes, { onLine: (l) => log(l), signal }),
  );
  if (ok) {
    void vscode.window.showInformationMessage(t('Configuration of {0} updated', name));
  }
}

// ---- Snapshots ----

async function snapshots(controller: Controller, item: unknown): Promise<void> {
  const name = await resolveInstance(controller, item, () => true);
  const inst = name ? controller.instance(name) : undefined;
  if (!name || !inst || !controller.limactl) {
    return;
  }
  // Lima implements snapshots for QEMU only; vz answers "unimplemented".
  if (inst.vmType && inst.vmType !== 'qemu') {
    void vscode.window.showInformationMessage(t('The {0} driver does not support snapshots.', inst.vmType));
    return;
  }
  let tags: string[];
  try {
    tags = await controller.limactl.snapshotTags(name);
  } catch (err) {
    void vscode.window.showErrorMessage(t('Could not read the snapshots: {0}', errorMessage(err)));
    return;
  }
  const newItem = { label: `$(add) ${t('New snapshot')}`, tag: undefined as string | undefined };
  const picked = await vscode.window.showQuickPick([newItem, ...tags.map((tag) => ({ label: tag, tag }))], {
    title: t('Snapshots of {0}', name),
    placeHolder: tags.length ? t('Save the current state of the disk, or go back to a saved one.') : t('No snapshots yet.'),
  });
  if (!picked) {
    return;
  }
  const snap = (action: 'create' | 'apply' | 'delete', tag: string, title: string, failed: string) =>
    controller.run(name, 'snapshot', title, failed, (limactl, log, signal) =>
      limactl.snapshot(action, name, tag, { onLine: (l) => log(l), signal }),
    );

  if (picked.tag === undefined) {
    const tag = await vscode.window.showInputBox({
      title: t('New snapshot'),
      placeHolder: t('Snapshot name, for example before-upgrade'),
      validateInput: (v) =>
        !isValidSnapshotTag(v)
          ? t('Letters, digits and . _ - only')
          : tags.includes(v)
            ? t('A snapshot with this name already exists')
            : undefined,
    });
    if (tag && (await snap('create', tag, t('Creating snapshot {0}', tag), t('Could not create snapshot {0}', tag)))) {
      void vscode.window.showInformationMessage(t('Snapshot {0} created', tag));
    }
    return;
  }

  const tag = picked.tag;
  const restore = { label: `$(history) ${t('Restore')}`, action: 'apply' as const };
  const remove = { label: `$(trash) ${t('Delete')}`, action: 'delete' as const };
  const action = await vscode.window.showQuickPick([restore, remove], { title: tag });
  if (!action) {
    return;
  }
  const confirmLabel = action.action === 'apply' ? t('Restore') : t('Delete');
  const choice = await vscode.window.showWarningMessage(
    action.action === 'apply' ? t('Restore snapshot {0}?', tag) : t('Delete snapshot {0}?', tag),
    {
      modal: true,
      detail:
        action.action === 'apply'
          ? t('The disk goes back to the state of the snapshot; changes made since then are lost.')
          : t('This cannot be undone.'),
    },
    confirmLabel,
  );
  if (choice !== confirmLabel) {
    return;
  }
  if (action.action === 'apply') {
    if (await snap('apply', tag, t('Restoring snapshot {0}', tag), t('Could not restore snapshot {0}', tag))) {
      void vscode.window.showInformationMessage(t('Snapshot {0} restored', tag));
    }
  } else if (await snap('delete', tag, t('Deleting snapshot {0}', tag), t('Could not delete snapshot {0}', tag))) {
    void vscode.window.showInformationMessage(t('Snapshot {0} deleted', tag));
  }
}

// ---- Clusters ----

/**
 * existingNodes returns the nodes of a cluster that exist as instances. Nodes that are gone are
 * reported in the output and left out.
 */
function existingNodes(controller: Controller, cluster: Cluster): { controlPlane?: string; workers: string[] } {
  const exists = (n: string) => {
    if (controller.instance(n)) {
      return true;
    }
    controller.output.warn(`[${cluster.name}] instance ${n} does not exist; skipped`);
    return false;
  };
  return {
    controlPlane: exists(cluster.controlPlane) ? cluster.controlPlane : undefined,
    workers: cluster.workers.filter(exists),
  };
}

/** settle runs fn on every item at once and fails with all the errors when any failed. */
async function settle(items: string[], fn: (item: string) => Promise<void>): Promise<void> {
  const results = await Promise.allSettled(items.map(fn));
  const errors = results.flatMap((r, i) => (r.status === 'rejected' ? [`${items[i]}: ${errorMessage(r.reason)}`] : []));
  if (errors.length) {
    throw new Error(errors.join('; '));
  }
}

/** startCluster starts the control plane first, then the workers in parallel. */
async function startCluster(controller: Controller, item: unknown): Promise<void> {
  const cluster = await resolveCluster(controller, item);
  if (!cluster) {
    return;
  }
  const { controlPlane, workers } = existingNodes(controller, cluster);
  if (!controlPlane) {
    void vscode.window.showErrorMessage(t('The control plane "{0}" of cluster "{1}" does not exist.', cluster.controlPlane, cluster.name));
    return;
  }
  const running = (n: string) => controller.instance(n)?.status === StatusRunning;
  await controller.runMany(
    [controlPlane, ...workers],
    'start',
    t('Starting cluster {0}', cluster.name),
    t('Could not start cluster {0}', cluster.name),
    async (limactl: Limactl, log: Log, signal) => {
      if (!running(controlPlane)) {
        log(t('Starting control plane {0}', controlPlane), controlPlane);
        await limactl.start(controlPlane, { onLine: (l) => log(l, controlPlane), signal });
      }
      const pending = workers.filter((w) => !running(w));
      if (pending.length) {
        log(t('Starting workers'), pending[0]);
      }
      await settle(pending, (w) => limactl.start(w, { onLine: (l) => log(l, w), signal }));
    },
  );
}

/** stopCluster stops the workers in parallel first, then the control plane. */
async function stopCluster(controller: Controller, item: unknown): Promise<void> {
  const cluster = await resolveCluster(controller, item);
  if (!cluster) {
    return;
  }
  const { controlPlane, workers } = existingNodes(controller, cluster);
  const running = (n: string) => controller.instance(n)?.status === StatusRunning;
  const nodes = [...(controlPlane ? [controlPlane] : []), ...workers];
  await controller.runMany(
    nodes,
    'stop',
    t('Stopping cluster {0}', cluster.name),
    t('Could not stop cluster {0}', cluster.name),
    async (limactl: Limactl, log: Log, signal) => {
      const pending = workers.filter(running);
      if (pending.length) {
        log(t('Stopping workers'), pending[0]);
      }
      await settle(pending, (w) => limactl.stop(w, false, { onLine: (l) => log(l, w), signal }));
      if (controlPlane && running(controlPlane)) {
        log(t('Stopping control plane {0}', controlPlane), controlPlane);
        await limactl.stop(controlPlane, false, { onLine: (l) => log(l, controlPlane), signal });
      }
    },
  );
}

let nodesChannel: vscode.OutputChannel | undefined;

/** showNodes shows `kubectl get nodes -o wide`, run on the control plane. */
async function showNodes(controller: Controller, item: unknown): Promise<void> {
  const cluster = await resolveCluster(controller, item);
  if (!cluster || !controller.limactl) {
    return;
  }
  if (controller.instance(cluster.controlPlane)?.status !== StatusRunning) {
    void vscode.window.showWarningMessage(t('Start the control plane "{0}" first.', cluster.controlPlane));
    return;
  }
  const limactl = controller.limactl;
  try {
    const out = await vscode.window.withProgress(
      { location: vscode.ProgressLocation.Window, title: t('Reading the nodes of {0}', cluster.name) },
      () => limactl.k8sNodes(cluster.controlPlane),
    );
    nodesChannel ??= vscode.window.createOutputChannel(t('Lima: Kubernetes nodes'));
    nodesChannel.clear();
    nodesChannel.appendLine(`# ${cluster.name} (${clusterNodes(cluster).join(', ')})`);
    nodesChannel.append(out);
    nodesChannel.show(true);
  } catch (err) {
    void vscode.window.showErrorMessage(t('Could not read the nodes of {0}: {1}', cluster.name, errorMessage(err)));
  }
}
