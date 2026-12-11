// Every string the extension shows must have a Chinese translation, and the two package.nls
// files must declare the same keys.
import assert from 'node:assert/strict';
import * as fs from 'node:fs';
import * as path from 'node:path';
import { describe, it } from 'node:test';

// Compiled to out/test, two levels below the root of the extension.
const root = path.join(__dirname, '..', '..');

function readJson(file: string): Record<string, string> {
  return JSON.parse(fs.readFileSync(path.join(root, file), 'utf8')) as Record<string, string>;
}

/** sourceStrings collects the first argument of every t('...') call in src. */
function sourceStrings(): Set<string> {
  const result = new Set<string>();
  const dir = path.join(root, 'src');
  for (const file of fs.readdirSync(dir)) {
    if (!file.endsWith('.ts')) {
      continue;
    }
    const text = fs.readFileSync(path.join(dir, file), 'utf8');
    for (const m of text.matchAll(/\b(?:l10n\.)?t\(\s*'((?:[^'\\]|\\.)*)'/g)) {
      // The literal is a JavaScript string; evaluate its escapes the way the runtime does.
      result.add(JSON.parse(`"${m[1].replace(/\\'/g, "'").replace(/"/g, '\\"')}"`) as string);
    }
  }
  return result;
}

describe('localization', () => {
  it('translates every runtime string into Chinese', () => {
    const bundle = readJson('l10n/bundle.l10n.zh-cn.json');
    const strings = sourceStrings();
    assert.ok(strings.size > 20, `found only ${strings.size} strings`);
    const missing = [...strings].filter((s) => !(s in bundle));
    assert.deepEqual(missing, []);
    const unused = Object.keys(bundle).filter((k) => !strings.has(k));
    assert.deepEqual(unused, []);
  });

  it('declares the same keys in both package.nls files', () => {
    const en = Object.keys(readJson('package.nls.json')).sort();
    const zh = Object.keys(readJson('package.nls.zh-cn.json')).sort();
    assert.deepEqual(zh, en);
  });

  it('has every %key% used in package.json', () => {
    const pkg = fs.readFileSync(path.join(root, 'package.json'), 'utf8');
    const en = readJson('package.nls.json');
    const used = [...pkg.matchAll(/"%([^%"]+)%"/g)].map((m) => m[1]);
    assert.deepEqual(
      used.filter((k) => !(k in en)),
      [],
    );
  });

  it('registers every command it contributes', () => {
    const pkg = JSON.parse(fs.readFileSync(path.join(root, 'package.json'), 'utf8')) as {
      contributes: { commands: Array<{ command: string }> };
    };
    const dir = path.join(root, 'src');
    const sources = fs
      .readdirSync(dir)
      .filter((f) => f.endsWith('.ts'))
      .map((f) => fs.readFileSync(path.join(dir, f), 'utf8'))
      .join('\n');
    const registered = new Set([...sources.matchAll(/register\('([^']+)'/g)].map((m) => m[1]));
    assert.deepEqual(
      pkg.contributes.commands.map((c) => c.command).filter((c) => !registered.has(c)),
      [],
    );
  });
});
