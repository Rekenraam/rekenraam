import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

/**
 * Every Lucide icon is imported from its own path, by its current name. When
 * Lucide renames an icon it keeps the old name as a re-export of the new
 * component, so the old name still builds and renders: the rename is silent,
 * and the old name later disappears in a major release. `circle-alert` (now
 * `circle-exclamation-point`) and `link-2` (now `link-horizontal`) were found
 * this way in the 2026-12-09 dependency update (bug class 99).
 *
 * A current name has its own `<name>.svelte` component in the package; a
 * renamed one is only a `<name>.js` stub that re-exports another file. The
 * package root and its index paths export the old names as aliases too
 * (`import { CircleAlert } from '@lucide/svelte'`), and nothing there tells
 * an alias from a current name, so every other `@lucide/svelte` specifier
 * (import, `export … from`, dynamic `import()`) is refused.
 */

const src = fileURLToPath(new URL('../', import.meta.url));
const lucideIcons = fileURLToPath(new URL('../../node_modules/@lucide/svelte/dist/icons/', import.meta.url));
const lucideSpecifier = /['"](@lucide\/svelte(?:\/[^'"]*)?)['"]/g;
const perIconPath = /^@lucide\/svelte\/icons\/([a-z0-9-]+)$/;

function sourceFiles(dir: string): string[] {
  return readdirSync(dir).flatMap((entry) => {
    const full = path.join(dir, entry);
    if (statSync(full).isDirectory()) return sourceFiles(full);
    return /\.(svelte|ts|js)$/.test(entry) && !entry.endsWith('.test.ts') ? [full] : [];
  });
}

const isCurrentName = (name: string) => existsSync(path.join(lucideIcons, `${name}.svelte`));

/** Each `@lucide/svelte` specifier in `text` that is not a current per-icon path. */
export function lucideImportProblems(text: string): string[] {
  return [...text.matchAll(lucideSpecifier)].flatMap(([, specifier]) => {
    const icon = perIconPath.exec(specifier);
    if (!icon) return [`${specifier}: import each icon from @lucide/svelte/icons/<name>`];
    return isCurrentName(icon[1]) ? [] : [`${specifier}: renamed icon`];
  });
}

describe('Lucide icon imports', () => {
  it('refuses renamed icons and every path that can carry an alias', () => {
    expect(existsSync(path.join(lucideIcons, 'circle-alert.js'))).toBe(true);
    expect(lucideImportProblems("import CircleExclamationPoint from '@lucide/svelte/icons/circle-exclamation-point';")).toEqual([]);
    for (const text of [
      "import CircleAlert from '@lucide/svelte/icons/circle-alert';",
      "import { CircleAlert } from '@lucide/svelte';",
      "export { CircleAlert } from '@lucide/svelte';",
      "const icons = await import('@lucide/svelte');",
      "import * as icons from '@lucide/svelte/icons';"
    ]) {
      expect(lucideImportProblems(text), text).toHaveLength(1);
    }
  });

  it('imports every icon from its own path, by its current name', () => {
    const files = sourceFiles(src);
    const specifiers = files.flatMap((file) => [...readFileSync(file, 'utf8').matchAll(lucideSpecifier)]);
    expect(specifiers.length).toBeGreaterThan(0);
    const problems = files.flatMap((file) =>
      lucideImportProblems(readFileSync(file, 'utf8')).map((problem) => `${path.relative(src, file)}: ${problem}`)
    );
    expect(problems).toEqual([]);
  });
});
