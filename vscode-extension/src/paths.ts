// Where Lima and Lima Desktop keep their files. These follow the Go side of the app
// (internal/service/app_dir.go and lima_install.go), so that the extension reads the same files.
import * as os from 'node:os';
import * as path from 'node:path';

export type Env = Record<string, string | undefined>;

/** The directory of the app inside the Lima home; Lima skips directories starting with "_". */
export const appDirName = '_desktop';

/** limaHome returns $LIMA_HOME when it is set, ~/.lima otherwise, the way Lima works it out. */
export function limaHome(env: Env = process.env, home: string = os.homedir()): string {
  const dir = env.LIMA_HOME;
  return dir ? path.resolve(dir) : path.join(home, '.lima');
}

/** appDir is where Lima Desktop keeps its settings, cluster records and kubeconfigs. */
export function appDir(limaHomeDir: string): string {
  return path.join(limaHomeDir, appDirName);
}

export function clustersFile(limaHomeDir: string): string {
  return path.join(appDir(limaHomeDir), 'clusters.json');
}

export function settingsFile(limaHomeDir: string): string {
  return path.join(appDir(limaHomeDir), 'settings.json');
}

export function exportedKubeconfig(limaHomeDir: string, cluster: string): string {
  return path.join(appDir(limaHomeDir), 'kubeconfigs', `${cluster}.yaml`);
}

/** guestKubeconfig is the kubeconfig the k8s template copies out of the control plane. */
export function guestKubeconfig(instanceDir: string): string {
  return path.join(instanceDir, 'copied-from-guest', 'kubeconfig.yaml');
}

/**
 * managedLimaDir returns the directory holding the Lima that Lima Desktop downloaded itself:
 * the application data directory of each system, then lima-desktop/lima.
 */
export function managedLimaDir(
  platform: NodeJS.Platform = process.platform,
  env: Env = process.env,
  home: string = os.homedir(),
): string {
  const p = platform === 'win32' ? path.win32 : path.posix;
  let base: string | undefined;
  switch (platform) {
    case 'darwin':
      base = p.join(home, 'Library', 'Application Support');
      break;
    case 'win32':
      // Go's os.UserConfigDir is %AppData%, used when %LocalAppData% is not set.
      base = env.LocalAppData || env.LOCALAPPDATA || env.AppData || env.APPDATA;
      break;
    default: {
      const xdg = env.XDG_DATA_HOME;
      // The XDG specification says a relative path is invalid; treat it as not set.
      base = xdg && p.isAbsolute(xdg) ? xdg : p.join(home, '.local', 'share');
    }
  }
  return p.join(base ?? home, 'lima-desktop', 'lima');
}
