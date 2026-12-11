// A thin wrapper around the limactl command line, the only way the extension reaches Lima. It
// mirrors internal/lima/client.go of the desktop app. Nothing here imports vscode, so it can be
// unit-tested with node --test.
import { spawn, type ChildProcess } from 'node:child_process';
import * as fs from 'node:fs';
import * as path from 'node:path';
import * as readline from 'node:readline';
import type { Env } from './paths';

/** The subset of one line of `limactl list --format json` that the extension uses. */
export interface Instance {
  name: string;
  hostname?: string;
  status: string;
  dir: string;
  vmType?: string;
  arch?: string;
  cpus?: number;
  memory?: number;
  disk?: number;
  sshLocalPort?: number;
  sshAddress?: string;
  sshConfigFile?: string;
  protected?: boolean;
  errors?: string[];
}

export const StatusRunning = 'Running';
export const StatusStopped = 'Stopped';
export const StatusBroken = 'Broken';

/** One line printed by `limactl watch --json`; only the fields the extension uses. */
export interface WatchEvent {
  instance: string;
  event: {
    time?: string;
    status?: {
      running?: boolean;
      degraded?: boolean;
      exiting?: boolean;
      errors?: string[];
    };
  };
}

/** What `limactl info` says that the extension uses. */
export interface Info {
  /** The templates that come with Lima: names such as "default" or "experimental/foo". */
  templates: TemplateRef[];
  /** The sizes of the default template: CPUs, memory and disk in GiB. */
  defaults: Resources;
}

export interface TemplateRef {
  name: string;
  /** The path of the template file. */
  location: string;
}

/** Sizes of an instance; a missing field means "leave as it is" or "the template's default". */
export interface Resources {
  cpus?: number;
  memoryGiB?: number;
  diskGiB?: number;
}

export interface CreateOptions extends Resources {
  name: string;
  /** A built-in template name, or the path of a YAML file. */
  template?: string;
  file?: string;
}

/** How long to wait for an instance to start; passed to `limactl start --timeout`. */
export const startTimeout = '30m0s';

// Only this many trailing characters of stderr are kept for error messages.
const stderrTailChars = 4096;

// An editor started from the Dock does not get the PATH configured in the shell, so the usual
// places limactl is installed in are tried too. They are also added to the PATH of child
// processes, so that limactl finds ssh and its other dependencies.
const unixFallbackDirs = ['/opt/homebrew/bin', '/usr/local/bin', '/usr/bin', '/bin', '/usr/sbin', '/sbin'];

export function fallbackDirs(platform: NodeJS.Platform): string[] {
  return platform === 'win32' ? [] : unixFallbackDirs;
}

export function executableName(platform: NodeJS.Platform): string {
  return platform === 'win32' ? 'limactl.exe' : 'limactl';
}

// Instance names follow Lima's own rule: they start and end with a letter or digit, with . _ -
// allowed as separators in between. A name is checked before it is passed to limactl, so that
// one starting with - is not taken for a flag.
const instanceNameRE = /^[A-Za-z0-9]+(?:[._-][A-Za-z0-9]+)*$/;

export function isValidName(name: string): boolean {
  return instanceNameRE.test(name);
}

// Template names such as "default" or "experimental/foo", and the names of snapshots; the same
// rules as internal/lima/commands.go.
const templateNameRE = /^[A-Za-z0-9][A-Za-z0-9._-]*(?:\/[A-Za-z0-9][A-Za-z0-9._-]*)*$/;
const resourceNameRE = /^[A-Za-z0-9][A-Za-z0-9._-]*$/;

export function isValidTemplateName(name: string): boolean {
  return templateNameRE.test(name);
}

export function isValidSnapshotTag(tag: string): boolean {
  return resourceNameRE.test(tag);
}

function requireValidName(name: string): void {
  if (!isValidName(name)) {
    throw new Error(`invalid instance name "${name}"`);
  }
}

function splitVersionPart(part: string): [number, string] {
  const m = /^(\d*)(.*)$/.exec(part) ?? ['', '', part];
  return [m[1] === '' ? 0 : Number(m[1]), m[2]];
}

/**
 * compareVersions compares versions such as "2.3.0" and "2.4.0-rc.1" part by part, the way
 * CompareVersions in internal/lima/install.go does: a part without a suffix is newer than the same
 * number with one.
 */
export function compareVersions(a: string, b: string): number {
  const as = a.split('.');
  const bs = b.split('.');
  for (let i = 0; i < as.length && i < bs.length; i++) {
    const [an, aSuffix] = splitVersionPart(as[i]);
    const [bn, bSuffix] = splitVersionPart(bs[i]);
    if (an !== bn) {
      return an < bn ? -1 : 1;
    }
    if (aSuffix === bSuffix) {
      continue;
    }
    if (aSuffix === '') {
      return 1;
    }
    if (bSuffix === '') {
      return -1;
    }
    return aSuffix < bSuffix ? -1 : 1;
  }
  return as.length - bs.length;
}

export interface FileSystem {
  isExecutable(file: string): boolean;
  readDir(dir: string): string[];
}

export const nodeFileSystem: FileSystem = {
  isExecutable(file) {
    try {
      const st = fs.statSync(file);
      if (!st.isFile()) {
        return false;
      }
      if (process.platform === 'win32') {
        return true;
      }
      fs.accessSync(file, fs.constants.X_OK);
      return true;
    } catch {
      return false;
    }
  },
  readDir(dir) {
    try {
      return fs
        .readdirSync(dir, { withFileTypes: true })
        .filter((e) => e.isDirectory())
        .map((e) => e.name);
    } catch {
      return [];
    }
  },
};

/** installedBinary returns the limactl of the newest version in the managed directory. */
export function installedBinary(root: string, platform: NodeJS.Platform, fsys: FileSystem): string | undefined {
  const p = platform === 'win32' ? path.win32 : path.posix;
  const exe = executableName(platform);
  const versions = fsys
    .readDir(root)
    // Names starting with a dot are temporary directories of an install in progress.
    .filter((name) => !name.startsWith('.') && fsys.isExecutable(p.join(root, name, 'bin', exe)))
    .sort(compareVersions);
  const latest = versions.at(-1);
  return latest === undefined ? undefined : p.join(root, latest, 'bin', exe);
}

export interface FindOptions {
  /** The lima.limactlPath setting of the extension. */
  configured?: string;
  /** The limactl path set in Lima Desktop. */
  desktopSetting?: string;
  env: Env;
  platform: NodeJS.Platform;
  /** The directory of the Lima downloaded by Lima Desktop (see managedLimaDir). */
  managedDir?: string;
  fsys: FileSystem;
}

export interface Found {
  path: string;
  /** Where it was found, for the log. */
  source: 'setting' | 'desktop-setting' | 'path' | 'fallback' | 'managed';
}

/**
 * findLimactl looks for limactl: the extension setting, the path set in Lima Desktop, PATH, the
 * usual install locations and finally the Lima that Lima Desktop downloaded, which comes last so
 * that one the user installed wins.
 */
export function findLimactl(opts: FindOptions): Found | undefined {
  const { fsys, platform } = opts;
  if (opts.configured) {
    // An explicit setting is used as given; a wrong one is reported, not silently replaced.
    return { path: opts.configured, source: 'setting' };
  }
  if (opts.desktopSetting && fsys.isExecutable(opts.desktopSetting)) {
    return { path: opts.desktopSetting, source: 'desktop-setting' };
  }
  const p = platform === 'win32' ? path.win32 : path.posix;
  const exe = executableName(platform);
  for (const dir of splitPath(opts.env, platform)) {
    const candidate = p.join(dir, exe);
    if (fsys.isExecutable(candidate)) {
      return { path: candidate, source: 'path' };
    }
  }
  for (const dir of fallbackDirs(platform)) {
    const candidate = p.join(dir, exe);
    if (fsys.isExecutable(candidate)) {
      return { path: candidate, source: 'fallback' };
    }
  }
  if (opts.managedDir) {
    const managed = installedBinary(opts.managedDir, platform, fsys);
    if (managed) {
      return { path: managed, source: 'managed' };
    }
  }
  return undefined;
}

function pathKey(env: Env, platform: NodeJS.Platform): string {
  // Environment variable names are case-insensitive on Windows, where it is usually spelled Path.
  if (platform === 'win32') {
    return Object.keys(env).find((k) => k.toUpperCase() === 'PATH') ?? 'Path';
  }
  return 'PATH';
}

function splitPath(env: Env, platform: NodeJS.Platform): string[] {
  const value = env[pathKey(env, platform)] ?? '';
  return value.split(platform === 'win32' ? ';' : ':').filter((d) => d !== '');
}

/**
 * buildEnv returns env with the directory of limactl and the fallback directories added to the
 * end of PATH, skipping the ones already there.
 */
export function buildEnv(env: Env, binDir: string, platform: NodeJS.Platform = process.platform): Env {
  const key = pathKey(env, platform);
  const dirs: string[] = [];
  for (const dir of [...splitPath(env, platform), binDir, ...fallbackDirs(platform)]) {
    if (dir && !dirs.includes(dir)) {
      dirs.push(dir);
    }
  }
  return { ...env, [key]: dirs.join(platform === 'win32' ? ';' : ':') };
}

/** parseInstances parses `limactl list --format json`: one JSON object per line. */
export function parseInstances(output: string): Instance[] {
  const instances: Instance[] = [];
  for (const line of output.split('\n')) {
    const trimmed = line.trim();
    if (trimmed === '') {
      continue;
    }
    const raw = JSON.parse(trimmed) as Instance & { config?: unknown; param?: unknown };
    // config is large and param may hold sensitive values such as tokens; neither is kept.
    delete raw.config;
    delete raw.param;
    instances.push(raw);
  }
  return instances;
}

/**
 * parseEvent parses one line of `limactl watch --json`. Lines that are not JSON (for example
 * "Watching for events...") and lines that cannot be parsed give undefined.
 */
export function parseEvent(line: string): WatchEvent | undefined {
  const trimmed = line.trim();
  if (!trimmed.startsWith('{')) {
    return undefined;
  }
  try {
    const ev = JSON.parse(trimmed) as WatchEvent;
    return typeof ev.instance === 'string' && ev.instance !== '' ? ev : undefined;
  } catch {
    return undefined;
  }
}

/** parseGiB turns a size such as "4GiB", "512MiB" or "100" into GiB; undefined if it cannot. */
export function parseGiB(value: unknown): number | undefined {
  if (typeof value === 'number') {
    return value / 1024 ** 3;
  }
  if (typeof value !== 'string') {
    return undefined;
  }
  const m = /^\s*([\d.]+)\s*([KMGT]i?B?)?\s*$/i.exec(value);
  if (!m) {
    return undefined;
  }
  const n = Number(m[1]);
  const unit = (m[2] ?? 'G').charAt(0).toUpperCase();
  const factor: Record<string, number> = { K: 1 / 1024 ** 2, M: 1 / 1024, G: 1, T: 1024 };
  return Number.isFinite(n) ? n * factor[unit] : undefined;
}

/** parseInfo reads the templates and the default sizes from the output of `limactl info`. */
export function parseInfo(output: string): Info {
  const data = JSON.parse(output) as {
    templates?: Array<{ name?: unknown; location?: unknown }>;
    defaultTemplate?: { cpus?: unknown; memory?: unknown; disk?: unknown };
  };
  const templates: TemplateRef[] = [];
  for (const t of data.templates ?? []) {
    if (typeof t.name === 'string' && isValidTemplateName(t.name)) {
      templates.push({ name: t.name, location: typeof t.location === 'string' ? t.location : '' });
    }
  }
  const d = data.defaultTemplate ?? {};
  return {
    templates,
    defaults: {
      cpus: typeof d.cpus === 'number' ? d.cpus : undefined,
      memoryGiB: parseGiB(d.memory),
      diskGiB: parseGiB(d.disk),
    },
  };
}

/** resourceArgs turns sizes into --flag=value arguments; zero and missing values are left out. */
export function resourceArgs(r: Resources): string[] {
  const args: string[] = [];
  for (const [flag, value] of [
    ['--cpus', r.cpus],
    ['--memory', r.memoryGiB],
    ['--disk', r.diskGiB],
  ] as const) {
    if (value === undefined || value === 0) {
      continue;
    }
    if (!Number.isFinite(value) || value < 0 || (flag === '--cpus' && !Number.isInteger(value))) {
      throw new Error(`invalid value ${value} for ${flag}`);
    }
    args.push(`${flag}=${value}`);
  }
  return args;
}

/** createArgs builds the arguments of `limactl create`, which creates without starting. */
export function createArgs(opts: CreateOptions): string[] {
  requireValidName(opts.name);
  if ((opts.template === undefined) === (opts.file === undefined)) {
    throw new Error('exactly one of template and file must be set');
  }
  let locator: string;
  if (opts.template !== undefined) {
    if (!isValidTemplateName(opts.template)) {
      throw new Error(`invalid template name "${opts.template}"`);
    }
    locator = `template:${opts.template}`;
  } else {
    // An absolute path, so that it cannot be taken for a flag or a template locator.
    if (!path.isAbsolute(opts.file!)) {
      throw new Error(`not an absolute path: ${opts.file}`);
    }
    locator = opts.file!;
  }
  return ['create', `--name=${opts.name}`, ...resourceArgs(opts), locator];
}

export interface LogLine {
  level: string;
  msg: string;
}

/**
 * parseLogLine extracts the level and message from a logrus line such as
 * `time="..." level=info msg="[hostagent] Waiting for the essential requirement 1 of 4"`.
 */
export function parseLogLine(line: string): LogLine | undefined {
  const level = /(?:^|\s)level=(\w+)/.exec(line)?.[1];
  const quoted = /(?:^|\s)msg="((?:[^"\\]|\\.)*)"/.exec(line)?.[1];
  const bare = /(?:^|\s)msg=(\S+)/.exec(line)?.[1];
  if (level === undefined || (quoted === undefined && bare === undefined)) {
    return undefined;
  }
  let msg = quoted ?? bare ?? '';
  if (quoted !== undefined) {
    try {
      msg = JSON.parse(`"${quoted}"`) as string;
    } catch {
      // Not a valid JSON string escape; keep the text as printed.
    }
  }
  return { level, msg };
}

export class CommandError extends Error {
  constructor(
    readonly args: string[],
    readonly code: number | null,
    readonly stderr: string,
  ) {
    const detail = stderr.trim();
    const sub = args.find((a) => !a.startsWith('-')) ?? '';
    super(`limactl ${sub} failed (exit code ${code ?? 'signal'})${detail ? `: ${lastLines(detail, 3)}` : ''}`);
  }
}

function lastLines(text: string, n: number): string {
  return text.split('\n').slice(-n).join('\n');
}

export interface RunOptions {
  signal?: AbortSignal;
  /** Called with every line printed to stdout or stderr. */
  onLine?: (line: string) => void;
}

/** Limactl runs a given limactl executable. */
export class Limactl {
  readonly env: Env;

  constructor(
    readonly bin: string,
    env: Env = process.env,
    platform: NodeJS.Platform = process.platform,
  ) {
    this.env = buildEnv(env, path.dirname(bin), platform);
  }

  /** spawn starts limactl; --tty=false turns off every interactive prompt. */
  spawn(args: string[], signal?: AbortSignal): ChildProcess {
    return spawn(this.bin, ['--tty=false', ...args], {
      env: this.env as NodeJS.ProcessEnv,
      stdio: ['ignore', 'pipe', 'pipe'],
      signal,
      windowsHide: true,
    });
  }

  /** run runs limactl to the end and returns its stdout, or rejects with a CommandError. */
  run(args: string[], opts: RunOptions = {}): Promise<string> {
    return new Promise((resolve, reject) => {
      const child = this.spawn(args, opts.signal);
      let stdout = '';
      let stderr = '';
      child.stdout?.setEncoding('utf8');
      child.stderr?.setEncoding('utf8');
      if (opts.onLine) {
        const onLine = opts.onLine;
        readline.createInterface({ input: child.stdout! }).on('line', (l) => onLine(l));
        readline.createInterface({ input: child.stderr! }).on('line', (l) => onLine(l));
      }
      child.stdout?.on('data', (chunk: string) => {
        stdout += chunk;
      });
      child.stderr?.on('data', (chunk: string) => {
        stderr = (stderr + chunk).slice(-stderrTailChars);
      });
      child.on('error', reject);
      child.on('close', (code) => {
        if (code === 0) {
          resolve(stdout);
        } else {
          reject(new CommandError(args, code, stderr));
        }
      });
    });
  }

  async version(): Promise<string> {
    // The output looks like "limactl version 2.3.0".
    const out = await this.run(['--version']);
    return out.trim().split(/\s+/).at(-1) ?? '';
  }

  async list(): Promise<Instance[]> {
    return parseInstances(await this.run(['list', '--format', 'json']));
  }

  /**
   * start starts an existing instance. `limactl start NAME` would create one from the default
   * template if it did not exist, so the instance is checked to exist first.
   */
  async start(name: string, opts: RunOptions = {}): Promise<void> {
    requireValidName(name);
    const instances = await this.list();
    if (!instances.some((i) => i.name === name)) {
      throw new Error(`instance "${name}" does not exist`);
    }
    // limactl itself waits 10 minutes by default; a first start downloads the image and runs the
    // provision scripts, which often takes longer.
    await this.run(['start', `--timeout=${startTimeout}`, name], opts);
  }

  async stop(name: string, force: boolean, opts: RunOptions = {}): Promise<void> {
    requireValidName(name);
    await this.run(force ? ['stop', '--force', name] : ['stop', name], opts);
  }

  async restart(name: string, opts: RunOptions = {}): Promise<void> {
    requireValidName(name);
    await this.run(['restart', name], opts);
  }

  async delete(name: string, force: boolean, opts: RunOptions = {}): Promise<void> {
    requireValidName(name);
    await this.run(force ? ['delete', '--force', name] : ['delete', name], opts);
  }

  async info(): Promise<Info> {
    return parseInfo(await this.run(['info']));
  }

  async create(opts: CreateOptions, run: RunOptions = {}): Promise<void> {
    await this.run(createArgs(opts), run);
  }

  async clone(name: string, newName: string, opts: RunOptions = {}): Promise<void> {
    requireValidName(name);
    requireValidName(newName);
    await this.run(['clone', name, newName], opts);
  }

  async rename(name: string, newName: string, opts: RunOptions = {}): Promise<void> {
    requireValidName(name);
    requireValidName(newName);
    await this.run(['rename', name, newName], opts);
  }

  /** protect makes `limactl delete` refuse to delete the instance; enable false removes it. */
  async protect(name: string, enable: boolean, opts: RunOptions = {}): Promise<void> {
    requireValidName(name);
    await this.run([enable ? 'protect' : 'unprotect', name], opts);
  }

  /** edit changes the sizes of an instance, which has to be stopped. */
  async edit(name: string, r: Resources, opts: RunOptions = {}): Promise<void> {
    requireValidName(name);
    const args = resourceArgs(r);
    if (args.length === 0) {
      throw new Error('nothing to change');
    }
    await this.run(['edit', ...args, name], opts);
  }

  /** snapshotTags returns the names of the snapshots of an instance (QEMU only). */
  async snapshotTags(name: string): Promise<string[]> {
    requireValidName(name);
    const out = await this.run(['snapshot', 'list', '--quiet', name]);
    return out.split(/\s+/).filter((t) => t !== '');
  }

  async snapshot(action: 'create' | 'apply' | 'delete', name: string, tag: string, opts: RunOptions = {}): Promise<void> {
    requireValidName(name);
    if (!isValidSnapshotTag(tag)) {
      throw new Error(`invalid snapshot tag "${tag}"`);
    }
    await this.run(['snapshot', action, `--tag=${tag}`, name], opts);
  }

  /** k8sNodes returns `kubectl get nodes -o wide`, run on the control plane as root. */
  async k8sNodes(controlPlane: string): Promise<string> {
    requireValidName(controlPlane);
    return this.run([
      'shell',
      '--workdir',
      '/',
      controlPlane,
      'sudo',
      'kubectl',
      '--kubeconfig=/etc/kubernetes/admin.conf',
      'get',
      'nodes',
      '-o',
      'wide',
    ]);
  }

  /** guestHome returns the home directory of the default user inside the instance. */
  async guestHome(name: string): Promise<string> {
    requireValidName(name);
    // --workdir / keeps limactl from trying to cd into the current host directory.
    const out = await this.run(['shell', '--workdir', '/', name, 'printenv', 'HOME']);
    return out.trim();
  }

  /** watch runs `limactl watch --json` and calls onEvent for every event it prints. */
  watch(onEvent: (ev: WatchEvent) => void): ChildProcess {
    const child = this.spawn(['watch', '--json']);
    child.stdout?.setEncoding('utf8');
    readline.createInterface({ input: child.stdout! }).on('line', (line) => {
      const ev = parseEvent(line);
      if (ev) {
        onEvent(ev);
      }
    });
    return child;
  }

  /** shellArgs returns the arguments of an interactive shell in the instance. */
  shellArgs(name: string): string[] {
    requireValidName(name);
    return ['shell', name];
  }
}
