import assert from 'node:assert/strict';
import * as path from 'node:path';
import { describe, it } from 'node:test';
import { clustersFile, exportedKubeconfig, limaHome, managedLimaDir } from '../paths';
import { desktopAppCandidates, findDesktopApp } from '../desktop-app';
import { formatSize, joinParts } from '../format';

describe('limaHome', () => {
  it('follows LIMA_HOME and defaults to ~/.lima', () => {
    // The paths of the host are built with the path module of the host, so expect the same.
    assert.equal(limaHome({}, '/home/me'), path.join('/home/me', '.lima'));
    assert.equal(limaHome({ LIMA_HOME: '/data/lima' }, '/home/me'), path.resolve('/data/lima'));
  });
  it('puts the files of Lima Desktop in _desktop', () => {
    assert.equal(clustersFile('/h/.lima'), path.join('/h/.lima', '_desktop', 'clusters.json'));
    assert.equal(exportedKubeconfig('/h/.lima', 'k8s'), path.join('/h/.lima', '_desktop', 'kubeconfigs', 'k8s.yaml'));
  });
});

describe('managedLimaDir', () => {
  it('matches limaInstallDir of the desktop app', () => {
    assert.equal(managedLimaDir('darwin', {}, '/Users/me'), '/Users/me/Library/Application Support/lima-desktop/lima');
    assert.equal(managedLimaDir('linux', {}, '/home/me'), '/home/me/.local/share/lima-desktop/lima');
    assert.equal(managedLimaDir('linux', { XDG_DATA_HOME: '/xdg' }, '/home/me'), '/xdg/lima-desktop/lima');
    assert.equal(managedLimaDir('linux', { XDG_DATA_HOME: 'relative' }, '/home/me'), '/home/me/.local/share/lima-desktop/lima');
    assert.equal(
      managedLimaDir('win32', { LocalAppData: 'C:\\Users\\me\\AppData\\Local' }, 'C:\\Users\\me'),
      'C:\\Users\\me\\AppData\\Local\\lima-desktop\\lima',
    );
  });
});

describe('desktop app', () => {
  it('lists where the installers put it', () => {
    assert.deepEqual(desktopAppCandidates('darwin', {}, '/Users/me'), [
      '/Applications/Lima Desktop.app',
      '/Users/me/Applications/Lima Desktop.app',
    ]);
    assert.ok(desktopAppCandidates('linux', {}, '/home/me').includes('/home/me/.local/bin/lima-desktop'));
    assert.deepEqual(desktopAppCandidates('win32', { LOCALAPPDATA: 'C:\\L' }, 'C:\\Users\\me'), [
      'C:\\L\\Programs\\Lima Desktop\\lima-desktop.exe',
    ]);
  });
  it('prefers the setting and otherwise takes the first that exists', () => {
    assert.equal(findDesktopApp('/x', 'darwin', {}, '/Users/me', () => false), '/x');
    assert.equal(
      findDesktopApp(undefined, 'darwin', {}, '/Users/me', (p) => p.startsWith('/Users/me')),
      '/Users/me/Applications/Lima Desktop.app',
    );
    assert.equal(findDesktopApp(undefined, 'linux', {}, '/home/me', () => false), undefined);
  });
});

describe('format', () => {
  it('formats sizes in GiB or MiB', () => {
    assert.equal(formatSize(8 * 1024 ** 3), '8 GiB');
    assert.equal(formatSize(1.5 * 1024 ** 3), '1.5 GiB');
    assert.equal(formatSize(512 * 1024 ** 2), '512 MiB');
    assert.equal(formatSize(undefined), '');
  });
  it('joins the non-empty parts', () => {
    assert.equal(joinParts(['Running', undefined, false, '', '4 CPU']), 'Running · 4 CPU');
  });
});
