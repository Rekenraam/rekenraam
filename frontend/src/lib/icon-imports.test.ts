import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { parse } from 'svelte/compiler';
// TypeScript 7 has no compiler API under `typescript`; see docs/developer-workflow.md.
import ts from 'typescript-6';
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
 * an alias from a current name, so every other `@lucide/svelte` module
 * reference is refused.
 *
 * Module references are read from the syntax tree, not from quoted text: an
 * import or `export … from` declaration, a dynamic `import()` (also with a
 * template literal, and also inside Svelte markup), and a type-level
 * `import('…')`. Escaped spellings (`'@lucide/\u0073velte'`) are decoded by the
 * parser, so every source file is parsed. A comment or an ordinary string that
 * names the package is not a reference. A dynamic import whose path is computed from a Lucide prefix
 * cannot be checked, so it is refused too.
 */

const src = fileURLToPath(new URL('../', import.meta.url));
const lucideIcons = fileURLToPath(new URL('../../node_modules/@lucide/svelte/dist/icons/', import.meta.url));
const lucidePackage = /^@lucide\/svelte(?:\/|$)/;
const perIconPath = /^@lucide\/svelte\/icons\/([a-z0-9-]+)$/;

type Reference = { specifier: string } | { computedFrom: string };

// Paraglide's compiled catalog: thousands of generated message modules that
// never import an icon. Parsing them all took the scan past Vitest's timeout.
const generated = new Set([path.join(src, 'lib', 'paraglide')]);

function sourceFiles(dir: string): string[] {
  return readdirSync(dir).flatMap((entry) => {
    const full = path.join(dir, entry);
    if (generated.has(full)) return [];
    if (statSync(full).isDirectory()) return sourceFiles(full);
    return /\.(svelte|ts|js)$/.test(entry) && !entry.endsWith('.test.ts') ? [full] : [];
  });
}

type EsNode = {
  type?: string;
  value?: unknown;
  expressions?: unknown[];
  quasis?: { value: { cooked: string } }[];
  [key: string]: unknown;
};

/** Module references in a Svelte component (script blocks and markup), from its ESTree AST. */
function svelteReferences(text: string): Reference[] {
  const references: Reference[] = [];
  const seen = new Set<object>();
  const fromNode = (node: EsNode | undefined) => {
    if (node?.type === 'Literal' && typeof node.value === 'string') references.push({ specifier: node.value });
    if (node?.type === 'TemplateLiteral' && node.quasis) {
      const head = node.quasis[0].value.cooked;
      references.push(node.expressions?.length ? { computedFrom: head } : { specifier: head });
    }
  };
  const walk = (value: unknown) => {
    if (!value || typeof value !== 'object' || seen.has(value)) return;
    seen.add(value);
    const node = value as EsNode;
    if (['ImportDeclaration', 'ExportNamedDeclaration', 'ExportAllDeclaration', 'ImportExpression'].includes(node.type ?? '')) {
      fromNode(node.source as EsNode | undefined);
    } else if (node.type === 'TSImportType') {
      // typescript-estree nests the literal in a TSLiteralType; Svelte's parser gives it directly.
      const argument = node.argument as EsNode | undefined;
      fromNode((argument?.literal as EsNode | undefined) ?? argument);
    }
    for (const child of Object.values(node)) walk(child);
  };
  walk(parse(text, { modern: true }));
  return references;
}

/** Module references in a TypeScript or JavaScript module, from its TypeScript AST. */
function moduleReferences(text: string, fileName: string): Reference[] {
  const references: Reference[] = [];
  const fromExpression = (node: ts.Node | undefined) => {
    if (!node) return;
    if (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) references.push({ specifier: node.text });
    else if (ts.isTemplateExpression(node)) references.push({ computedFrom: node.head.text });
  };
  const visit = (node: ts.Node) => {
    if (ts.isImportDeclaration(node) || ts.isExportDeclaration(node)) fromExpression(node.moduleSpecifier);
    else if (ts.isCallExpression(node) && node.expression.kind === ts.SyntaxKind.ImportKeyword) fromExpression(node.arguments[0]);
    else if (ts.isImportTypeNode(node) && ts.isLiteralTypeNode(node.argument)) fromExpression(node.argument.literal);
    else if (ts.isExternalModuleReference(node)) fromExpression(node.expression);
    ts.forEachChild(node, visit);
  };
  visit(ts.createSourceFile(fileName, text, ts.ScriptTarget.Latest, true));
  return references;
}

const isCurrentName = (name: string) => existsSync(path.join(lucideIcons, `${name}.svelte`));

/** Each Lucide module reference in a source file that is not a current per-icon path. */
export function lucideImportProblems(text: string, fileName: string): string[] {
  const references = fileName.endsWith('.svelte') ? svelteReferences(text) : moduleReferences(text, fileName);
  return references.flatMap((reference) => {
    if ('computedFrom' in reference) {
      return lucidePackage.test(reference.computedFrom) ? [`${reference.computedFrom}…: computed Lucide path cannot be checked`] : [];
    }
    const { specifier } = reference;
    if (!lucidePackage.test(specifier)) return [];
    const icon = perIconPath.exec(specifier);
    if (!icon) return [`${specifier}: import each icon from @lucide/svelte/icons/<name>`];
    return isCurrentName(icon[1]) ? [] : [`${specifier}: renamed icon`];
  });
}

const inScript = (code: string) => `<script lang="ts">\n${code}\n</script>`;

describe('Lucide icon imports', () => {
  it('refuses renamed icons and every reference that can carry an alias', () => {
    expect(existsSync(path.join(lucideIcons, 'circle-alert.js'))).toBe(true);
    const refused = [
      "import CircleAlert from '@lucide/svelte/icons/circle-alert';",
      "import { CircleAlert } from '@lucide/svelte';",
      "export { CircleAlert } from '@lucide/svelte';",
      "export * from '@lucide/svelte';",
      "const icons = await import('@lucide/svelte');",
      'const icons = await import(`@lucide/svelte`);',
      'const icon = await import(`@lucide/svelte/icons/${name}`);',
      "type Icons = typeof import('@lucide/svelte');",
      "import * as icons from '@lucide/svelte/icons';",
      // Escaped spellings name the same module (PR 151 review, round 4).
      "export { CircleAlert } from '@lucide/\\u0073velte';",
      "export { CircleAlert } from '\\x40lucide/svelte';",
      "import { CircleAlert } from '@lucide/\\u{73}velte';",
      'const icons = await import(`@lucide/\\u0073velte`);',
      "import CircleAlert from '@lucide/svelte/icons/circle-\\u0061lert';"
    ];
    for (const code of refused) {
      expect(lucideImportProblems(code, 'probe.ts'), code).toHaveLength(1);
      expect(lucideImportProblems(inScript(code), 'probe.svelte'), code).toHaveLength(1);
    }
    expect(lucideImportProblems("{#await import(`@lucide/svelte`) then icons}{/await}", 'probe.svelte')).toHaveLength(1);
  });

  it('accepts current per-icon imports and mentions that are not module references', () => {
    const accepted = [
      "import CircleExclamationPoint from '@lucide/svelte/icons/circle-exclamation-point';",
      'const icon = await import(`@lucide/svelte/icons/circle-exclamation-point`);',
      "// Icons come from '@lucide/svelte', one path per icon.",
      "/* see '@lucide/svelte' */ const label = '@lucide/svelte';",
      "import { formatMoney } from '$lib/money';"
    ];
    for (const code of accepted) {
      expect(lucideImportProblems(code, 'probe.ts'), code).toEqual([]);
      expect(lucideImportProblems(inScript(code), 'probe.svelte'), code).toEqual([]);
    }
    expect(lucideImportProblems("<p>Icons from '@lucide/svelte'</p>", 'probe.svelte')).toEqual([]);
  });

  it('imports every icon from its own path, by its current name', () => {
    // Every file is parsed: a module name may be spelled with escapes
    // ('@lucide/\u0073velte'), which only the parser decodes, so no text
    // filter can safely skip a file.
    const files = sourceFiles(src).map((file) => ({ file, text: readFileSync(file, 'utf8') }));
    expect(files.some(({ text }) => text.includes('@lucide/svelte/icons/'))).toBe(true);
    const problems = files.flatMap(({ file, text }) =>
      lucideImportProblems(text, file).map((problem) => `${path.relative(src, file)}: ${problem}`)
    );
    expect(problems).toEqual([]);
    // Parsing all of src grows with the app (about 1.4 s for 412 files);
    // keep the default 5 s limit from failing a correct tree on a slow runner.
  }, 30_000);
});
