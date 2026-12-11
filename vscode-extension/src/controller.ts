// The state of the extension: which limactl is used, the instances and clusters it last saw,
// and the operations in progress. The tree views render from it and the commands act through it.
import * as fs from 'node:fs';
import * as os from 'node:os';
import * as vscode from 'vscode';
import { memberships, readClusters, type Cluster, type Membership } from './clusters';
import {
  CommandError,
  findLimactl,
  Limactl,
  nodeFileSystem,
  parseLogLine,
  type Found,
  type Instance,
} from './limactl';
import { appDir, clustersFile, limaHome, managedLimaDir, settingsFile } from './paths';

/** What is being done to an instance; shown in the tree while it runs. */
export type Operation = 'start' | 'stop' | 'restart' | 'delete' | 'create' | 'clone' | 'rename' | 'edit' | 'protect' | 'snapshot';

/** Log receives a line limactl printed, and the instance it is about. */
export type Log = (line: string, instance?: string) => void;

// How long to wait after a change before listing again, so that a burst of events causes one
// `limactl list`.
const refreshDelayMs = 300;
// limactl watch only reports running instances, and instances created or deleted from the
// command line show up as directories in the Lima home; a slow poll while a view is visible
// catches anything the watchers miss.
const pollIntervalMs = 15_000;
// When `limactl watch` exits on its own it is started again after this long.
const watchRestartMs = 5_000;

export class Controller implements vscode.Disposable {
  readonly output = vscode.window.createOutputChannel('Lima', { log: true });

  limactl: Limactl | undefined;
  found: Found | undefined;
  readonly limaHomeDir = limaHome();
  instances: Instance[] = [];
  clusters: Cluster[] = [];
  members = new Map<string, Membership>();
  /** Operations in progress, by instance name. */
  readonly busy = new Map<string, Operation>();
  /** The last progress message of an operation in progress, by instance name. */
  readonly progress = new Map<string, string>();

  private readonly changed = new vscode.EventEmitter<void>();
  readonly onDidChange = this.changed.event;

  private disposables: vscode.Disposable[] = [this.output, this.changed];
  private refreshTimer: NodeJS.Timeout | undefined;
  private refreshing: Promise<void> | undefined;
  private refreshAgain = false;
  private pollTimer: NodeJS.Timeout | undefined;
  private watchProcess: ReturnType<Limactl['watch']> | undefined;
  private watchRestartTimer: NodeJS.Timeout | undefined;
  /** fs.watch watchers, by directory. */
  private readonly fsWatchers = new Map<string, fs.FSWatcher>();
  private lastError: string | undefined;
  private disposed = false;
  private initializing: Promise<void> = Promise.resolve();

  /**
   * init finds limactl, starts watching for changes and lists the instances. Calls are run one
   * after the other, so that two of them never start two sets of watchers.
   */
  init(): Promise<void> {
    this.initializing = this.initializing.then(
      () => this.doInit(),
      () => this.doInit(),
    );
    return this.initializing;
  }

  private async doInit(): Promise<void> {
    if (this.disposed) {
      return;
    }
    this.stopWatching();
    const configured = vscode.workspace.getConfiguration('lima').get<string>('limactlPath')?.trim();
    this.found = findLimactl({
      configured: configured ? expandHome(configured) : undefined,
      desktopSetting: readDesktopLimactlPath(this.limaHomeDir),
      env: process.env,
      platform: process.platform,
      managedDir: managedLimaDir(),
      fsys: nodeFileSystem,
    });
    this.limactl = this.found ? new Limactl(this.found.path) : undefined;
    await vscode.commands.executeCommand('setContext', 'lima.limactlMissing', this.limactl === undefined);
    if (this.found) {
      this.output.info(`Using limactl at ${this.found.path} (${this.found.source}); Lima home ${this.limaHomeDir}`);
      this.limactl
        ?.version()
        .then((v) => this.output.info(`limactl version ${v}`))
        .catch((err: unknown) => this.output.error(`limactl --version: ${errorMessage(err)}`));
      this.startWatching();
    } else {
      this.output.warn('limactl was not found');
    }
    await this.refreshNow();
  }

  /** refresh lists the instances again a moment from now. */
  refresh(): void {
    if (this.refreshTimer) {
      clearTimeout(this.refreshTimer);
    }
    this.refreshTimer = setTimeout(() => {
      this.refreshTimer = undefined;
      void this.refreshNow();
    }, refreshDelayMs);
  }

  /** refreshNow lists the instances and reads the clusters; concurrent calls are merged. */
  async refreshNow(): Promise<void> {
    if (this.refreshing) {
      this.refreshAgain = true;
      return this.refreshing;
    }
    this.refreshing = (async () => {
      do {
        this.refreshAgain = false;
        await this.load();
      } while (this.refreshAgain && !this.disposed);
    })().finally(() => {
      this.refreshing = undefined;
    });
    return this.refreshing;
  }

  private async load(): Promise<void> {
    const errors: string[] = [];
    if (this.limactl) {
      try {
        this.instances = await this.limactl.list();
      } catch (err) {
        errors.push(errorMessage(err));
      }
    } else {
      this.instances = [];
    }
    try {
      this.clusters = await readClusters(clustersFile(this.limaHomeDir));
      this.members = memberships(this.clusters);
    } catch (err) {
      errors.push(`read ${clustersFile(this.limaHomeDir)}: ${errorMessage(err)}`);
    }
    // The same failure is logged and reported once, not on every poll.
    const error = errors.join('\n') || undefined;
    if (error && error !== this.lastError) {
      this.output.error(error);
      void vscode.window
        .showErrorMessage(vscode.l10n.t('Could not read the Lima instances: {0}', error), vscode.l10n.t('Show Output'))
        .then((choice) => choice && this.output.show());
    }
    this.lastError = error;
    // The Lima home may not have existed when watching began (no instance created yet).
    if (this.limactl && !this.disposed) {
      this.watchDirs();
    }
    await vscode.commands.executeCommand('setContext', 'lima.loaded', true);
    await vscode.commands.executeCommand('setContext', 'lima.hasInstances', this.instances.length > 0);
    this.changed.fire();
  }

  instance(name: string): Instance | undefined {
    return this.instances.find((i) => i.name === name);
  }

  /**
   * setPolling turns the slow poll on while one of the views is visible and off otherwise.
   */
  setPolling(on: boolean): void {
    if (on && !this.pollTimer) {
      this.pollTimer = setInterval(() => this.refresh(), pollIntervalMs);
      this.refresh();
    } else if (!on && this.pollTimer) {
      clearInterval(this.pollTimer);
      this.pollTimer = undefined;
    }
  }

  /**
   * run carries out a limactl operation on an instance with a progress notification; see runMany.
   */
  run(
    name: string,
    op: Operation,
    title: string,
    failedTitle: string,
    action: (limactl: Limactl, log: Log, signal: AbortSignal) => Promise<void>,
  ): Promise<boolean> {
    return this.runMany([name], op, title, failedTitle, action);
  }

  /**
   * runMany carries out an operation on one or more instances (the nodes of a cluster, for
   * example) with a progress notification; the instances are shown as busy meanwhile. The lines
   * limactl prints go to the output channel, and the message of each log line is shown as the
   * progress; a failure is reported as failedTitle and the error. It resolves to whether the
   * operation succeeded.
   */
  async runMany(
    names: string[],
    op: Operation,
    title: string,
    failedTitle: string,
    action: (limactl: Limactl, log: Log, signal: AbortSignal) => Promise<void>,
  ): Promise<boolean> {
    const limactl = this.limactl;
    if (!limactl) {
      void vscode.window.showErrorMessage(vscode.l10n.t('limactl was not found.'));
      return false;
    }
    const busy = names.find((n) => this.busy.has(n));
    if (busy) {
      void vscode.window.showWarningMessage(vscode.l10n.t('Instance "{0}" is busy; wait for the current operation to finish.', busy));
      return false;
    }
    for (const n of names) {
      this.busy.set(n, op);
      this.progress.delete(n);
    }
    this.changed.fire();
    const label = names.join(', ');
    const started = Date.now();
    this.output.info(`[${label}] ${op}`);
    try {
      await vscode.window.withProgress(
        { location: vscode.ProgressLocation.Notification, title, cancellable: op === 'start' || op === 'create' },
        async (progress, token) => {
          const abort = new AbortController();
          token.onCancellationRequested(() => abort.abort());
          const log: Log = (line, instance = names[0]) => {
            this.output.appendLine(`[${instance}] ${line}`);
            const message = parseLogLine(line)?.msg ?? line.trim();
            if (message) {
              progress.report({ message: names.length > 1 ? `${instance}: ${message}` : message });
              this.progress.set(instance, message);
              this.changed.fire();
            }
          };
          await action(limactl, log, abort.signal);
        },
      );
      this.output.info(`[${label}] ${op} finished in ${Math.round((Date.now() - started) / 1000)}s`);
      return true;
    } catch (err) {
      if ((err as Error).name === 'AbortError') {
        this.output.warn(`[${label}] ${op} cancelled`);
        void vscode.window.showWarningMessage(vscode.l10n.t('Cancelled: {0}', title));
        return false;
      }
      const message = errorMessage(err);
      this.output.error(`[${label}] ${op} failed: ${message}`);
      if (err instanceof CommandError && err.stderr) {
        this.output.appendLine(err.stderr);
      }
      // Not awaited: a notification with a button stays until it is closed, and the instance must
      // not stay busy until then.
      void vscode.window
        .showErrorMessage(`${failedTitle}: ${message}`, vscode.l10n.t('Show Output'))
        .then((choice) => choice && this.output.show());
      return false;
    } finally {
      for (const n of names) {
        this.busy.delete(n);
        this.progress.delete(n);
      }
      await this.refreshNow();
    }
  }

  private startWatching(): void {
    // Status changes of running instances: starting, stopping, degraded.
    this.startLimactlWatch();
    this.watchDirs();
  }

  /**
   * watchDirs watches the Lima home (instances created or deleted) and the directory of Lima
   * Desktop (its cluster records), each unless it is watched already. A directory that does not
   * exist yet is tried again on the next load.
   */
  private watchDirs(): void {
    if (!this.fsWatchers.has(this.limaHomeDir)) {
      this.watchDir(this.limaHomeDir, (file) => {
        if (file === '_desktop') {
          this.watchDirs();
        }
        this.refresh();
      });
    }
    const dir = appDir(this.limaHomeDir);
    if (!this.fsWatchers.has(dir)) {
      this.watchDir(dir, (file) => {
        if (file === null || file === 'clusters.json') {
          this.refresh();
        }
      });
    }
  }

  private watchDir(dir: string, onChange: (file: string | null) => void): void {
    try {
      const watcher = fs.watch(dir, { persistent: false }, (_event, file) => onChange(file === null ? null : file.toString()));
      // The directory was removed, for example; watchDirs watches it again once it is back.
      watcher.on('error', () => {
        watcher.close();
        this.fsWatchers.delete(dir);
      });
      this.fsWatchers.set(dir, watcher);
    } catch {
      // The directory does not exist yet (no instance created, Lima Desktop never used).
    }
  }

  private startLimactlWatch(): void {
    const limactl = this.limactl;
    if (!limactl || this.disposed) {
      return;
    }
    const startedAt = Date.now();
    const child = limactl.watch((ev) => {
      if (ev.event.status?.errors?.length) {
        this.output.warn(`[${ev.instance}] ${ev.event.status.errors.join('; ')}`);
      }
      this.refresh();
    });
    this.watchProcess = child;
    let stderr = '';
    child.stderr?.setEncoding('utf8');
    child.stderr?.on('data', (chunk: string) => {
      stderr = (stderr + chunk).slice(-2048);
    });
    child.on('error', (err) => this.output.error(`limactl watch: ${err.message}`));
    child.on('close', (code) => {
      if (this.watchProcess !== child || this.disposed) {
        return;
      }
      this.watchProcess = undefined;
      this.output.warn(`limactl watch exited (code ${code ?? 'signal'})${stderr.trim() ? `: ${stderr.trim()}` : ''}`);
      // One that fails right away (an old Lima without watch, for example) is not restarted in a
      // loop; the poll keeps the views up to date.
      if (Date.now() - startedAt < 2_000 && code !== 0) {
        this.output.warn('limactl watch is not available; falling back to polling');
        return;
      }
      this.watchRestartTimer = setTimeout(() => this.startLimactlWatch(), watchRestartMs);
    });
  }

  private stopWatching(): void {
    if (this.watchRestartTimer) {
      clearTimeout(this.watchRestartTimer);
      this.watchRestartTimer = undefined;
    }
    const child = this.watchProcess;
    this.watchProcess = undefined;
    child?.kill();
    for (const w of this.fsWatchers.values()) {
      w.close();
    }
    this.fsWatchers.clear();
  }

  dispose(): void {
    this.disposed = true;
    this.stopWatching();
    this.setPolling(false);
    if (this.refreshTimer) {
      clearTimeout(this.refreshTimer);
    }
    for (const d of this.disposables) {
      d.dispose();
    }
    this.disposables = [];
  }
}

/** readDesktopLimactlPath returns the limactl path set in Lima Desktop, if any. */
function readDesktopLimactlPath(limaHomeDir: string): string | undefined {
  try {
    const settings = JSON.parse(fs.readFileSync(settingsFile(limaHomeDir), 'utf8')) as { limactlPath?: unknown };
    return typeof settings.limactlPath === 'string' && settings.limactlPath !== '' ? settings.limactlPath : undefined;
  } catch {
    return undefined;
  }
}

export function expandHome(p: string): string {
  return p === '~' || p.startsWith('~/') ? os.homedir() + p.slice(1) : p;
}

export function errorMessage(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}
