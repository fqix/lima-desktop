// Finding and launching the Lima Desktop app. Free of vscode so that it can be unit-tested.
import { spawn } from 'node:child_process';
import * as fs from 'node:fs';
import * as path from 'node:path';
import type { Env } from './paths';

/** The bundle identifier of the macOS app (productIdentifier in build/config.yml). */
export const macBundleId = 'io.github.fqix.lima-desktop';

/**
 * desktopAppCandidates lists where the install scripts and packages put Lima Desktop: the app
 * bundle on macOS, the executable elsewhere.
 */
export function desktopAppCandidates(platform: NodeJS.Platform, env: Env, home: string): string[] {
  switch (platform) {
    case 'darwin':
      return ['/Applications/Lima Desktop.app', path.posix.join(home, 'Applications', 'Lima Desktop.app')];
    case 'win32': {
      const p = path.win32;
      const local = env.LocalAppData || env.LOCALAPPDATA;
      const programFiles = env.ProgramW6432 || env.ProgramFiles || env.PROGRAMFILES;
      const result: string[] = [];
      // The NSIS installer installs per user into LocalAppData\Programs, or for all users into
      // Program Files\<company>.
      if (local) {
        result.push(p.join(local, 'Programs', 'Lima Desktop', 'lima-desktop.exe'));
      }
      if (programFiles) {
        result.push(p.join(programFiles, 'fqix', 'Lima Desktop', 'lima-desktop.exe'));
      }
      return result;
    }
    default:
      // The deb, rpm and pacman packages install into /usr/bin, the AppImage goes to
      // ~/.local/bin unless LIMA_DESKTOP_BIN_DIR said otherwise.
      return ['/usr/bin/lima-desktop', '/usr/local/bin/lima-desktop', path.posix.join(home, '.local', 'bin', 'lima-desktop')];
  }
}

export function findDesktopApp(
  configured: string | undefined,
  platform: NodeJS.Platform,
  env: Env,
  home: string,
  exists: (p: string) => boolean = fs.existsSync,
): string | undefined {
  if (configured) {
    return configured;
  }
  return desktopAppCandidates(platform, env, home).find((p) => exists(p));
}

/**
 * launchDesktopApp starts the app found at appPath, or on macOS, when none was found, asks
 * Launch Services for the bundle identifier. It resolves once the launcher has been started; the
 * app keeps running on its own.
 */
export function launchDesktopApp(appPath: string | undefined, platform: NodeJS.Platform): Promise<void> {
  let command: string;
  let args: string[];
  if (platform === 'darwin') {
    command = 'open';
    args = appPath ? ['-a', appPath] : ['-b', macBundleId];
  } else if (appPath) {
    command = appPath;
    args = [];
  } else {
    return Promise.reject(new Error('Lima Desktop was not found'));
  }
  return new Promise((resolve, reject) => {
    const child = spawn(command, args, { detached: true, stdio: 'ignore', windowsHide: false });
    child.once('error', reject);
    if (platform === 'darwin') {
      // open exits right away; a non-zero code means Launch Services could not find the app.
      child.once('exit', (code) => (code === 0 ? resolve() : reject(new Error('Lima Desktop was not found'))));
    } else {
      child.once('spawn', () => {
        child.unref();
        resolve();
      });
    }
  });
}
