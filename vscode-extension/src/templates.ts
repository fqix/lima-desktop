// Grouping the built-in templates the way the creation wizard of Lima Desktop does: the
// categories, descriptions and recommendations come from the README of Lima's template directory
// (see internal/lima/templates.go). Free of vscode so that it can be unit-tested.
import * as fs from 'node:fs';
import * as path from 'node:path';
import type { TemplateRef } from './limactl';

export interface TemplateInfo {
  name: string;
  /** The subheading of the README the template is listed under; empty when not listed. */
  category: string;
  description: string;
  /** Tier 1 templates, marked with a star in the README. */
  recommended: boolean;
}

const readmeEntryRE = /^- \[`([^`]+)`\]\([^)]*\)((?:, `[^`]+`)*)[:,]?\s*(.*)$/;
const readmeAliasRE = /`([^`]+)`/g;
const markdownLinkRE = /\[([^\]]+)\]\([^)]*\)/g;

/** The README categories in the order Lima Desktop shows them. */
export const categoryOrder = [
  'Default',
  'Linux distributions',
  'Container engines',
  'Container orchestration',
  'Container image builders',
  'Non-Linux',
  'Alternative package managers',
  'Optional feature enablers',
];

function cleanDescription(s: string): string {
  s = s.replace(markdownLinkRE, '$1').replace(/[⭐☆]/g, '').trim();
  // The description on the line of default is wrapped in parentheses as a whole.
  if (s.startsWith('(') && s.endsWith(')')) {
    s = s.slice(1, -1).trim();
  }
  return s;
}

/** parseTemplateReadme parses the "Template list" section: subheadings are categories. */
export function parseTemplateReadme(text: string): Map<string, Omit<TemplateInfo, 'name'>> {
  const infos = new Map<string, Omit<TemplateInfo, 'name'>>();
  let category = '';
  let inList = false;
  for (const raw of text.split('\n')) {
    const line = raw.replace(/\r$/, '');
    if (line.startsWith('## ')) {
      // Only the "Template list" section lists templates; later sections such as "Tier" do not.
      inList = line.slice(3).trim().toLowerCase() === 'template list';
      category = '';
      continue;
    }
    if (line.startsWith('###')) {
      category = line.replace(/^#+/, '').trim();
      continue;
    }
    if (!inList) {
      continue;
    }
    const m = readmeEntryRE.exec(line);
    if (!m) {
      continue;
    }
    const info = { category, description: cleanDescription(m[3]), recommended: m[3].includes('⭐') };
    infos.set(m[1], info);
    for (const alias of m[2].matchAll(readmeAliasRE)) {
      infos.set(alias[1], info);
    }
  }
  return infos;
}

/** templateDirs works out the template root directories from the template locations. */
export function templateDirs(templates: TemplateRef[]): string[] {
  const dirs: string[] = [];
  for (const t of templates) {
    // The location ends in <separator><name>.yaml; what comes before the separator is the root.
    const suffix = path.sep + path.normalize(t.name) + '.yaml';
    const location = path.normalize(t.location);
    if (!location.endsWith(suffix)) {
      continue;
    }
    const root = location.slice(0, -suffix.length);
    if (root && !dirs.includes(root)) {
      dirs.push(root);
    }
  }
  return dirs;
}

/**
 * describeTemplates returns the templates a user can pick: those starting with "_" are pieces
 * that other templates include. They are sorted the way Lima Desktop shows them: by category, the
 * recommended ones first, then by name.
 */
export function describeTemplates(
  templates: TemplateRef[],
  readFile: (file: string) => string | undefined = (file) => {
    try {
      return fs.readFileSync(file, 'utf8');
    } catch {
      return undefined;
    }
  },
): TemplateInfo[] {
  const infos = new Map<string, Omit<TemplateInfo, 'name'>>();
  for (const dir of templateDirs(templates)) {
    const text = readFile(path.join(dir, 'README.md'));
    if (text === undefined) {
      continue;
    }
    for (const [name, info] of parseTemplateReadme(text)) {
      if (!infos.has(name)) {
        infos.set(name, info);
      }
    }
  }
  const rank = (category: string) => {
    const i = categoryOrder.indexOf(category);
    return i === -1 ? categoryOrder.length : i;
  };
  return templates
    .filter((t) => !t.name.split('/').some((part) => part.startsWith('_')))
    .map((t) => ({ name: t.name, ...(infos.get(t.name) ?? { category: '', description: '', recommended: false }) }))
    .sort(
      (a, b) =>
        rank(a.category) - rank(b.category) ||
        Number(b.recommended) - Number(a.recommended) ||
        a.name.localeCompare(b.name, undefined, { numeric: true }),
    );
}

/** suggestName derives a free instance name from a template name, as Lima itself does. */
export function suggestName(template: string, taken: Set<string>): string {
  const base = template.split('/').at(-1)!.replace(/[^A-Za-z0-9._-]/g, '-');
  if (!taken.has(base)) {
    return base;
  }
  for (let i = 2; ; i++) {
    if (!taken.has(`${base}-${i}`)) {
      return `${base}-${i}`;
    }
  }
}
