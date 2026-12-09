import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

/**
 * Every Lucide icon is imported by its current name. When Lucide renames an
 * icon it keeps the old path as a re-export of the new component, so an
 * import of the old name still builds and renders: the rename is silent, and
 * the old name later disappears in a major release. `circle-alert` (now
 * `circle-exclamation-point`) and `link-2` (now `link-horizontal`) were found
 * this way in the 2026-12-09 dependency update.
 *
 * A current name has its own `<name>.svelte` component in the package; a
 * renamed one is only a `<name>.js` stub that re-exports another file.
 */

const src = fileURLToPath(new URL('../', import.meta.url));
const lucideIcons = fileURLToPath(new URL('../../node_modules/@lucide/svelte/dist/icons/', import.meta.url));
const iconImport = /from\s+['"]@lucide\/svelte\/icons\/([a-z0-9-]+)['"]/g;

function sourceFiles(dir: string): string[] {
  return readdirSync(dir).flatMap((entry) => {
    const full = path.join(dir, entry);
    if (statSync(full).isDirectory()) return sourceFiles(full);
    return /\.(svelte|ts)$/.test(entry) && !entry.endsWith('.test.ts') ? [full] : [];
  });
}

const isCurrentName = (name: string) => existsSync(path.join(lucideIcons, `${name}.svelte`));

describe('Lucide icon imports', () => {
  it('tells a renamed icon from a current one', () => {
    expect(existsSync(path.join(lucideIcons, 'circle-alert.js'))).toBe(true);
    expect(isCurrentName('circle-alert')).toBe(false);
    expect(isCurrentName('circle-exclamation-point')).toBe(true);
  });

  it('imports every icon by its current name', () => {
    const imports = sourceFiles(src).flatMap((file) =>
      [...readFileSync(file, 'utf8').matchAll(iconImport)].map((match) => ({
        file: path.relative(src, file),
        name: match[1]
      }))
    );
    expect(imports.length).toBeGreaterThan(0);
    expect(imports.filter(({ name }) => !isCurrentName(name))).toEqual([]);
  });
});
