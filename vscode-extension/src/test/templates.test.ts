import assert from 'node:assert/strict';
import * as path from 'node:path';
import { describe, it } from 'node:test';
import { createArgs, parseGiB, parseInfo, resourceArgs } from '../limactl';
import { describeTemplates, parseTemplateReadme, suggestName, templateDirs } from '../templates';

const readme = `# Templates

## Template list

⭐ = ["Tier 1"](#tier)

### Default

- [\`default\`](./default.yaml) (⭐Ubuntu, with containerd/nerdctl)

### Linux distributions

- [\`almalinux-10\`](./almalinux-10.yaml), \`almalinux\`: ☆AlmaLinux 10
- [\`fedora\`](./fedora.yaml): ⭐[Fedora](https://fedoraproject.org)

### Container orchestration

- [\`k8s\`](./k8s.yaml): Kubernetes via kubeadm

## Tier

- [\`not-a-template\`](./x.yaml): ignored
`;

describe('parseTemplateReadme', () => {
  it('reads categories, descriptions, stars and aliases of the template list only', () => {
    const infos = parseTemplateReadme(readme);
    assert.deepEqual(infos.get('default'), { category: 'Default', description: 'Ubuntu, with containerd/nerdctl', recommended: true });
    assert.deepEqual(infos.get('almalinux'), { category: 'Linux distributions', description: 'AlmaLinux 10', recommended: false });
    assert.equal(infos.get('fedora')?.description, 'Fedora');
    assert.equal(infos.get('fedora')?.recommended, true);
    assert.equal(infos.has('not-a-template'), false);
  });
});

describe('describeTemplates', () => {
  // limactl reports the locations in the form of the host, so build them with its path module.
  const root = path.resolve('/lima/share/templates');
  const refs = ['default', 'k8s', 'fedora', 'almalinux-10', 'experimental/foo', '_images/ubuntu', '_default/mounts'].map((name) => ({
    name,
    location: path.join(root, `${name}.yaml`),
  }));

  it('finds the template directory from the locations', () => {
    assert.deepEqual(templateDirs(refs), [root]);
  });

  it('hides the pieces starting with _ and sorts by category, star and name', () => {
    const list = describeTemplates(refs, (file) => (file === path.join(root, 'README.md') ? readme : undefined));
    assert.deepEqual(
      list.map((t) => `${t.category || '-'}:${t.name}`),
      ['Default:default', 'Linux distributions:fedora', 'Linux distributions:almalinux-10', 'Container orchestration:k8s', '-:experimental/foo'],
    );
  });

  it('still lists the templates without a README', () => {
    assert.equal(describeTemplates(refs, () => undefined).length, 5);
  });
});

describe('suggestName', () => {
  it('uses the last part of the template name and avoids taken names', () => {
    assert.equal(suggestName('experimental/foo', new Set()), 'foo');
    assert.equal(suggestName('default', new Set(['default', 'default-2'])), 'default-3');
  });
});

describe('parseInfo', () => {
  it('reads the templates and the default sizes', () => {
    const info = parseInfo(
      JSON.stringify({
        templates: [{ name: 'default', location: '/t/default.yaml' }, { name: '-bad' }],
        defaultTemplate: { cpus: 4, memory: '4GiB', disk: '100GiB' },
      }),
    );
    assert.deepEqual(info.templates, [{ name: 'default', location: '/t/default.yaml' }]);
    assert.deepEqual(info.defaults, { cpus: 4, memoryGiB: 4, diskGiB: 100 });
  });
});

describe('sizes', () => {
  it('parses sizes in GiB', () => {
    assert.equal(parseGiB('4GiB'), 4);
    assert.equal(parseGiB('512MiB'), 0.5);
    assert.equal(parseGiB('100'), 100);
    assert.equal(parseGiB(2 * 1024 ** 3), 2);
    assert.equal(parseGiB('lots'), undefined);
  });

  it('turns sizes into flags and leaves out the missing ones', () => {
    assert.deepEqual(resourceArgs({ cpus: 2, diskGiB: 50.5 }), ['--cpus=2', '--disk=50.5']);
    assert.deepEqual(resourceArgs({}), []);
    assert.throws(() => resourceArgs({ cpus: 1.5 }), /invalid value/);
    assert.throws(() => resourceArgs({ memoryGiB: -1 }), /invalid value/);
  });
});

describe('createArgs', () => {
  it('creates from a template or an absolute file', () => {
    assert.deepEqual(createArgs({ name: 'dev', template: 'default', cpus: 2 }), ['create', '--name=dev', '--cpus=2', 'template:default']);
    assert.deepEqual(createArgs({ name: 'dev', file: '/tmp/x.yaml' }), ['create', '--name=dev', '/tmp/x.yaml']);
  });
  it('rejects what could be taken for a flag', () => {
    assert.throws(() => createArgs({ name: '-x', template: 'default' }), /invalid instance name/);
    assert.throws(() => createArgs({ name: 'dev', template: '--set=x' }), /invalid template name/);
    assert.throws(() => createArgs({ name: 'dev', file: 'relative.yaml' }), /not an absolute path/);
    assert.throws(() => createArgs({ name: 'dev' }), /exactly one/);
  });
});
