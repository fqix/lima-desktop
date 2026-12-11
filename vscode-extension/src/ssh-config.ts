// Connecting to an instance with Remote - SSH. Lima writes an ssh.config for every instance it
// starts, with the host alias lima-<name>; Remote - SSH can reach that alias once the user's
// ~/.ssh/config includes those files.
import * as path from 'node:path';

export function hostAlias(instance: string): string {
  return `lima-${instance}`;
}

/** remoteAuthority is the authority of a vscode-remote URI that opens the instance over SSH. */
export function remoteAuthority(instance: string): string {
  return `ssh-remote+${hostAlias(instance)}`;
}

/**
 * includePattern returns the Include argument that covers the ssh.config of every instance in
 * the Lima home, written with ~ when the Lima home is inside the home directory and quoted when
 * it holds a space.
 */
export function includePattern(limaHomeDir: string, homeDir: string, platform: NodeJS.Platform = process.platform): string {
  const p = platform === 'win32' ? path.win32 : path.posix;
  let pattern = p.join(limaHomeDir, '*', 'ssh.config');
  const rel = p.relative(homeDir, limaHomeDir);
  if (rel !== '' && !rel.startsWith('..') && !p.isAbsolute(rel)) {
    pattern = ['~', ...rel.split(p.sep), '*', 'ssh.config'].join('/');
  }
  if (platform === 'win32') {
    pattern = pattern.replace(/\\/g, '/');
  }
  return /\s/.test(pattern) ? `"${pattern}"` : pattern;
}

export const includeComment = '# Lima instances, added by the Lima Desktop VS Code extension';

/** includeLine is the line added to ~/.ssh/config. */
export function includeLine(pattern: string): string {
  return `Include ${pattern}`;
}

/** hasInclude reports whether the content of an ssh config already includes the pattern. */
export function hasInclude(content: string, pattern: string): boolean {
  const want = unquote(pattern);
  return content.split(/\r?\n/).some((line) => {
    const m = /^\s*include\s+(.*?)\s*$/i.exec(line);
    return m !== null && splitArgs(m[1]).includes(want);
  });
}

/** splitArgs splits the arguments of an ssh config line, which may be double-quoted. */
function splitArgs(text: string): string[] {
  return [...text.matchAll(/"([^"]*)"|(\S+)/g)].map((m) => m[1] ?? m[2]);
}

function unquote(s: string): string {
  return s.length >= 2 && s.startsWith('"') && s.endsWith('"') ? s.slice(1, -1) : s;
}

/**
 * addInclude puts the Include line at the top of an ssh config. An Include after a Host or Match
 * line would only apply inside that block, so the top is the one place that always works.
 */
export function addInclude(content: string, pattern: string): string {
  const eol = content.includes('\r\n') ? '\r\n' : '\n';
  const head = `${includeComment}${eol}${includeLine(pattern)}${eol}`;
  return content.trim() === '' ? head : `${head}${eol}${content}`;
}

/** parseSshG parses the output of `ssh -G host`: one lowercase keyword and its value per line. */
export function parseSshG(output: string): Map<string, string> {
  const result = new Map<string, string>();
  for (const line of output.split(/\r?\n/)) {
    const m = /^(\S+)\s+(.*)$/.exec(line.trim());
    if (m && !result.has(m[1].toLowerCase())) {
      result.set(m[1].toLowerCase(), m[2]);
    }
  }
  return result;
}

/**
 * aliasResolves reports whether the user's ssh configuration knows the host alias of an
 * instance. Without a matching Host block `ssh -G` echoes the alias back as the hostname; Lima's
 * ssh.config sets it to 127.0.0.1.
 */
export function aliasResolves(sshGOutput: string, alias: string): boolean {
  const hostname = parseSshG(sshGOutput).get('hostname');
  return hostname !== undefined && hostname.toLowerCase() !== alias.toLowerCase();
}

/** sshCommand is a command line that logs in to the instance with Lima's own ssh.config. */
export function sshCommand(instance: string, sshConfigFile: string): string {
  const file = /[\s"'$`\\]/.test(sshConfigFile) ? `"${sshConfigFile.replace(/(["$`\\])/g, '\\$1')}"` : sshConfigFile;
  return `ssh -F ${file} ${hostAlias(instance)}`;
}

/**
 * resolveGuestFolder turns a folder given for the instance into the absolute path a
 * vscode-remote URI needs: ~ and ~/... are taken relative to home, an absolute path is kept,
 * anything else gives undefined.
 */
export function resolveGuestFolder(value: string, home: string): string | undefined {
  if (value === '~' || value.startsWith('~/')) {
    const rest = value.slice(1).replace(/^\/+/, '');
    const base = home.replace(/\/+$/, '');
    return rest ? `${base}/${rest}` : base || '/';
  }
  return value.startsWith('/') ? value : undefined;
}
