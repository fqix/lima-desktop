import assert from 'node:assert/strict';
import { describe, it } from 'node:test';
import {
  addInclude,
  aliasResolves,
  hasInclude,
  hostAlias,
  includeComment,
  includePattern,
  remoteAuthority,
  resolveGuestFolder,
  sshCommand,
} from '../ssh-config';

describe('host alias', () => {
  it('matches the Host line Lima writes', () => {
    assert.equal(hostAlias('k8s-cp'), 'lima-k8s-cp');
    assert.equal(remoteAuthority('k8s-cp'), 'ssh-remote+lima-k8s-cp');
  });
});

describe('includePattern', () => {
  it('uses ~ for a Lima home inside the home directory', () => {
    assert.equal(includePattern('/Users/me/.lima', '/Users/me', 'darwin'), '~/.lima/*/ssh.config');
  });
  it('uses the absolute path otherwise, quoted when it has a space', () => {
    assert.equal(includePattern('/data/lima', '/Users/me', 'darwin'), '/data/lima/*/ssh.config');
    assert.equal(includePattern('/Volumes/My Disk/lima', '/Users/me', 'darwin'), '"/Volumes/My Disk/lima/*/ssh.config"');
  });
  it('writes forward slashes on Windows', () => {
    assert.equal(includePattern('C:\\Users\\me\\.lima', 'C:\\Users\\me', 'win32'), '~/.lima/*/ssh.config');
  });
});

describe('hasInclude', () => {
  it('finds the pattern among the arguments of an Include line, case-insensitively', () => {
    assert.equal(hasInclude('Host x\n  HostName y\n', '~/.lima/*/ssh.config'), false);
    assert.equal(hasInclude('include ~/.ssh/other ~/.lima/*/ssh.config\n', '~/.lima/*/ssh.config'), true);
    assert.equal(hasInclude('Include "/a b/*/ssh.config"\n', '"/a b/*/ssh.config"'), true);
    assert.equal(hasInclude('# Include ~/.lima/*/ssh.config\n', '~/.lima/*/ssh.config'), false);
  });
});

describe('addInclude', () => {
  it('puts the line at the top, before any Host block', () => {
    const result = addInclude('Host x\n  HostName y\n', '~/.lima/*/ssh.config');
    assert.equal(result, `${includeComment}\nInclude ~/.lima/*/ssh.config\n\nHost x\n  HostName y\n`);
  });
  it('writes just the line into an empty file', () => {
    assert.equal(addInclude('', 'p'), `${includeComment}\nInclude p\n`);
  });
  it('keeps CRLF line endings', () => {
    assert.ok(addInclude('Host x\r\n', 'p').startsWith(`${includeComment}\r\nInclude p\r\n\r\n`));
  });
});

describe('aliasResolves', () => {
  it('tells a configured alias from one ssh echoes back', () => {
    assert.equal(aliasResolves('user me\nhostname 127.0.0.1\nport 58514\n', 'lima-a'), true);
    assert.equal(aliasResolves('user me\nhostname lima-a\nport 22\n', 'lima-a'), false);
    assert.equal(aliasResolves('', 'lima-a'), false);
  });
});

describe('sshCommand', () => {
  it('quotes the config file when needed', () => {
    assert.equal(sshCommand('a', '/Users/me/.lima/a/ssh.config'), 'ssh -F /Users/me/.lima/a/ssh.config lima-a');
    assert.equal(sshCommand('a', '/My Disk/a/ssh.config'), 'ssh -F "/My Disk/a/ssh.config" lima-a');
  });
});

describe('resolveGuestFolder', () => {
  it('expands ~ against the home directory in the instance', () => {
    assert.equal(resolveGuestFolder('~', '/home/me.linux'), '/home/me.linux');
    assert.equal(resolveGuestFolder('~/src/app', '/home/me.linux/'), '/home/me.linux/src/app');
    assert.equal(resolveGuestFolder('~', '/'), '/');
  });
  it('keeps absolute paths and rejects the rest', () => {
    assert.equal(resolveGuestFolder('/srv', '/home/me'), '/srv');
    assert.equal(resolveGuestFolder('src', '/home/me'), undefined);
    assert.equal(resolveGuestFolder('~other/x', '/home/me'), undefined);
    assert.equal(resolveGuestFolder('', '/home/me'), undefined);
  });
});
