// Opening an instance in a Remote - SSH window.
import { execFile } from 'node:child_process';
import * as fs from 'node:fs/promises';
import * as os from 'node:os';
import * as path from 'node:path';
import * as vscode from 'vscode';
import { errorMessage, expandHome, type Controller } from './controller';
import {
  addInclude,
  aliasResolves,
  hasInclude,
  hostAlias,
  includeLine,
  includePattern,
  remoteAuthority,
  resolveGuestFolder,
} from './ssh-config';

const t = vscode.l10n.t;

// Remote - SSH of Microsoft and the compatible extensions of other editors built on VS Code.
const remoteSshExtensions = ['ms-vscode-remote.remote-ssh', 'anysphere.remote-ssh', 'jeanp413.open-remote-ssh'];

export async function connectRemote(controller: Controller, name: string, newWindow: boolean): Promise<void> {
  const inst = controller.instance(name);
  if (!inst || !controller.limactl) {
    return;
  }
  if (!(await ensureRemoteSsh())) {
    return;
  }
  if (!(await ensureSshConfig(controller, name))) {
    return;
  }
  const folder = await pickFolder(controller, name);
  if (folder === undefined) {
    return;
  }
  const uri = vscode.Uri.from({ scheme: 'vscode-remote', authority: remoteAuthority(name), path: folder });
  controller.output.info(`[${name}] open ${uri.toString()}`);
  await vscode.commands.executeCommand('vscode.openFolder', uri, { forceNewWindow: newWindow });
}

async function ensureRemoteSsh(): Promise<boolean> {
  if (remoteSshExtensions.some((id) => vscode.extensions.getExtension(id))) {
    return true;
  }
  const install = t('Install Remote - SSH');
  const anyway = t('Connect Anyway');
  const choice = await vscode.window.showWarningMessage(
    t('Connecting to an instance needs the Remote - SSH extension, which is not installed.'),
    install,
    anyway,
  );
  if (choice === install) {
    await vscode.commands.executeCommand('workbench.extensions.search', `@id:${remoteSshExtensions[0]}`);
  }
  return choice === anyway;
}

/** sshConfigFile is the SSH config that Remote - SSH reads. */
function sshConfigFile(): string {
  const configured = vscode.workspace.getConfiguration('remote.SSH').get<string>('configFile')?.trim();
  return configured ? expandHome(configured) : path.join(os.homedir(), '.ssh', 'config');
}

function sshG(alias: string, configFile: string): Promise<string> {
  return new Promise((resolve, reject) => {
    execFile('ssh', ['-F', configFile, '-G', alias], { timeout: 10_000, windowsHide: true }, (err, stdout) =>
      err ? reject(err) : resolve(stdout),
    );
  });
}

/**
 * ensureSshConfig makes sure the SSH config that Remote - SSH reads knows the host alias of the
 * instance. If it does not, the user is asked before an Include line is added to it.
 */
async function ensureSshConfig(controller: Controller, name: string): Promise<boolean> {
  const alias = hostAlias(name);
  const configFile = sshConfigFile();
  try {
    if (aliasResolves(await sshG(alias, configFile), alias)) {
      return true;
    }
  } catch (err) {
    // Without a working ssh there is nothing to check; Remote - SSH reports what is wrong.
    controller.output.warn(`ssh -G ${alias}: ${errorMessage(err)}`);
    if ((err as NodeJS.ErrnoException).code === 'ENOENT') {
      return true;
    }
  }

  const pattern = includePattern(controller.limaHomeDir, os.homedir());
  const line = includeLine(pattern);
  let content = '';
  try {
    content = await fs.readFile(configFile, 'utf8');
  } catch (err) {
    if ((err as NodeJS.ErrnoException).code !== 'ENOENT') {
      void vscode.window.showErrorMessage(t('Could not read {0}: {1}', configFile, errorMessage(err)));
      return false;
    }
  }
  if (hasInclude(content, pattern)) {
    // The line is there but ssh still does not see the alias: most likely the instance has not
    // written its ssh.config yet, or the Include sits inside a Host block.
    void vscode.window.showWarningMessage(
      t('{0} includes the SSH configs of Lima, but "{1}" is still unknown to ssh. Make sure "{2}" is not inside a Host or Match block.', configFile, alias, line),
    );
    return false;
  }

  const add = t('Add');
  const copy = t('Copy Line');
  const choice = await vscode.window.showInformationMessage(
    t('Remote - SSH reaches Lima instances through the SSH config Lima writes for each of them.'),
    {
      modal: true,
      detail: t('Add the following line to the top of {0}?\n\n{1}', configFile, line),
    },
    add,
    copy,
  );
  if (choice === copy) {
    await vscode.env.clipboard.writeText(line);
    void vscode.window.showInformationMessage(t('Copied. Add it to the top of {0}, then connect again.', configFile));
    return false;
  }
  if (choice !== add) {
    return false;
  }
  try {
    await fs.mkdir(path.dirname(configFile), { recursive: true, mode: 0o700 });
    await fs.writeFile(configFile, addInclude(content, pattern), { mode: 0o600 });
    controller.output.info(`Added "${line}" to ${configFile}`);
    return true;
  } catch (err) {
    void vscode.window.showErrorMessage(t('Could not write {0}: {1}', configFile, errorMessage(err)));
    return false;
  }
}

/**
 * pickFolder returns the folder to open in the instance: the lima.remote.defaultFolder setting,
 * or what the user enters, with the home directory in the instance suggested. ~ stands for that
 * home directory; anything else has to be an absolute path.
 */
async function pickFolder(controller: Controller, name: string): Promise<string | undefined> {
  const configured = vscode.workspace.getConfiguration('lima').get<string>('remote.defaultFolder')?.trim();
  let home: string | undefined;
  const guestHome = async () => {
    if (home === undefined) {
      try {
        home = (await controller.limactl!.guestHome(name)) || '/';
      } catch (err) {
        controller.output.warn(`[${name}] could not find the home directory: ${errorMessage(err)}`);
        home = '/';
      }
    }
    return home;
  };
  if (configured) {
    const folder = resolveGuestFolder(configured, configured.startsWith('~') ? await guestHome() : '/');
    if (folder) {
      return folder;
    }
    void vscode.window.showWarningMessage(
      t('The setting lima.remote.defaultFolder must be an absolute path or start with ~, not "{0}".', configured),
    );
  }
  const suggested = await guestHome();
  const value = await vscode.window.showInputBox({
    title: t('Connect to {0}', name),
    prompt: t('Folder to open inside the instance'),
    value: suggested,
    validateInput: (v) => (resolveGuestFolder(v.trim(), suggested) ? undefined : t('Enter an absolute path.')),
  });
  return value === undefined ? undefined : resolveGuestFolder(value.trim(), suggested);
}
