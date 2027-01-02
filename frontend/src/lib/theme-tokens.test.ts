import { readFileSync, readdirSync, statSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { parse } from 'svelte/compiler';
// TypeScript 7 has no compiler API under `typescript`; see docs/developer-workflow.md.
import ts from 'typescript-6';
import { describe, expect, it } from 'vitest';

/**
 * Every colour utility in the frontend names a semantic token from app.css
 * (#324, found by the #278 audit; extends the #259 badge check to the whole pattern).
 *
 * Tailwind emits nothing for a colour it does not know, so a utility such as
 * `text-destructive` or `text-warning-foreground` compiles silently and leaves
 * the element in its inherited colour. That is how 22 error messages and
 * negative gains lost their danger colour, and how the warning and danger
 * confirmation buttons were drawn in foreground text on their own fill — under
 * 2:1 in the dark theme — without any build or type check noticing. Palette
 * colours (`text-green-700`, `bg-black/50`) bypass the theme the same way.
 *
 * Utilities are read only where classes can live: markup attribute values
 * (except `style`), `class:` directives and string or template literals in
 * markup, scripts and `.ts` modules, including both branches of a dynamic class
 * and the keys of a `class={[..., { 'name': condition }]}` object. CSS,
 * comments and markup text are never read, so `border-radius: 0;` in a
 * component `<style>` block is not a `border-*` colour (#462).
 */

const src = fileURLToPath(new URL('..', import.meta.url));
const css = readFileSync(path.join(src, 'app.css'), 'utf8');
const themeBlock = /@theme inline\s*\{([^}]*)\}/.exec(css)?.[1] ?? '';
const tokens = new Set([...themeBlock.matchAll(/--color-([a-z0-9-]+):/g)].map(([, name]) => name));

const keywords = new Set(['inherit', 'current', 'transparent']);
// Utility prefixes whose value is a colour. Each also has non-colour values
// (sizes, alignment, widths, styles), which the pattern below leaves out. A
// name followed by `:` is a CSS declaration inside a string, not a utility.
const colourUtility =
  /(?<![\w/.-])(?:[a-z0-9[\]=&-]+:)*(text|bg|border(?:-[trblxy])?|ring(?:-offset)?|outline|fill|stroke|divide|decoration|accent|caret|from|via|to|placeholder|shadow)-([a-z][a-z0-9-]*)(?:\/\d+)?(?![\w-]|\s*:)/g;
const nonColour =
  /^(xs|sm|base|md|lg|xl|\d?xl|left|right|center|justify|start|end|wrap|nowrap|balance|pretty|ellipsis|clip|solid|dashed|dotted|double|none|collapse|separate|x|y|t|b|l|r|s|e|fixed|local|scroll|cover|contain|auto|top|bottom|no-repeat|repeat|origin|offset|inset|underline|thin|thick|slice|clone|linear|radial|conic|opacity|px|panel)(-.*)?$/;

type Segment = { start: number; end: number };

// Svelte AST keys that never lead to class text. `loc` and `name_loc` hold
// line/column objects on every script node: about 70% of the objects a walk
// would otherwise visit (#570).
const skippedKeys = new Set(['metadata', 'leadingComments', 'trailingComments', 'loc', 'name_loc']);

// Source ranges that can hold class names: see the comment at the top.
function classSegments(file: string, text: string): Segment[] {
  const segments: Segment[] = [];
  if (file.endsWith('.ts')) {
    const visit = (node: ts.Node) => {
      if (ts.isStringLiteral(node) || ts.isTemplateLiteralToken(node)) segments.push({ start: node.getStart(), end: node.end });
      ts.forEachChild(node, visit);
    };
    visit(ts.createSourceFile(file, text, ts.ScriptTarget.Latest, true));
    return segments;
  }
  const visit = (node: unknown): void => {
    if (Array.isArray(node)) return node.forEach(visit);
    if (!node || typeof node !== 'object') return;
    const { type, start, end, name, value } = node as { type?: string; start: number; end: number; name?: string; value?: unknown };
    if (type === 'StyleSheet' || type === 'StyleDirective') return;
    if (type === 'Attribute' && name === 'style') return;
    if (type === 'Literal' && typeof value === 'string') segments.push({ start, end });
    if (type === 'TemplateElement' || type === 'ClassDirective') segments.push({ start, end });
    if (type === 'Attribute' && Array.isArray(value)) {
      for (const part of value as { type: string; start: number; end: number }[]) if (part.type === 'Text') segments.push(part);
    }
    for (const [key, child] of Object.entries(node)) if (!skippedKeys.has(key)) visit(child);
  };
  visit(parse(text, { modern: true }));
  return segments.sort((a, b) => a.start - b.start);
}

function unknownUtilities(file: string, text: string): string[] {
  const unknown: string[] = [];
  for (const { start, end } of classSegments(file, text)) {
    for (const match of text.slice(start, end).matchAll(colourUtility)) {
      const [utility, , value] = match;
      if (tokens.has(value) || keywords.has(value) || nonColour.test(value)) continue;
      const line = text.slice(0, start + match.index).split('\n').length;
      unknown.push(`${file}:${line} ${utility}`);
    }
  }
  return unknown;
}

type Expression = { type: string; start: number; end: number; operator?: string; argument?: Expression; left?: Expression; right?: Expression };
type Truth = Map<string, boolean>;
type Condition = { atoms: string[]; holds: (truth: Truth) => boolean };
type ClassPart = { text: string; when: Condition[] };

/** A class condition as a function of its smallest parts, with `a !== b` read as the opposite of `a === b`. */
function condition(node: Expression, text: string): Condition {
  if (node.type === 'UnaryExpression' && node.operator === '!') return opposite(condition(node.argument!, text));
  if (node.type === 'LogicalExpression' && (node.operator === '&&' || node.operator === '||')) {
    const [left, right] = [condition(node.left!, text), condition(node.right!, text)];
    return {
      atoms: [...left.atoms, ...right.atoms],
      holds: node.operator === '&&' ? (truth) => left.holds(truth) && right.holds(truth) : (truth) => left.holds(truth) || right.holds(truth)
    };
  }
  const source = (part: Expression) => text.slice(part.start, part.end);
  if (node.type === 'BinaryExpression' && /^[!=]==?$/.test(node.operator!)) {
    const equal = atom(`${source(node.left!)} === ${source(node.right!)}`);
    return node.operator!.startsWith('!') ? opposite(equal) : equal;
  }
  return atom(source(node));
}

function atom(name: string): Condition {
  return { atoms: [name], holds: (truth) => truth.get(name)! };
}

function opposite({ atoms, holds }: Condition): Condition {
  return { atoms, holds: (truth) => !holds(truth) };
}

/** Whether some combination of true and false parts makes every condition hold. */
function canHoldTogether(when: Condition[]): boolean {
  const atoms = [...new Set(when.flatMap((each) => each.atoms))];
  return Array.from({ length: 2 ** atoms.length }).some((_, row) => {
    const truth: Truth = new Map(atoms.map((name, index) => [name, Math.floor(row / 2 ** index) % 2 === 1]));
    return when.every((each) => each.holds(truth));
  });
}

/**
 * The parts of each `class` attribute, each with the conditions it needs:
 * ternary arms, the right side of `&&`, and object keys. Only text written in
 * the attribute is read; a class name built in a script constant is not.
 */
function classLists(text: string): { line: number; parts: ClassPart[] }[] {
  const lists: { line: number; parts: ClassPart[] }[] = [];
  const collect = (node: unknown, parts: ClassPart[], when: Condition[]): void => {
    if (Array.isArray(node)) return node.forEach((child) => collect(child, parts, when));
    if (!node || typeof node !== 'object') return;
    const { type, start, end, value } = node as { type?: string; start: number; end: number; value?: unknown };
    if (type === 'Text' || type === 'TemplateElement' || (type === 'Literal' && typeof value === 'string')) {
      parts.push({ text: text.slice(start, end), when });
      return;
    }
    // A condition's own strings are not classes, so only what it guards is read.
    if (type === 'ConditionalExpression') {
      const { test, consequent, alternate } = node as unknown as Record<'test' | 'consequent' | 'alternate', Expression>;
      collect(consequent, parts, [...when, condition(test, text)]);
      collect(alternate, parts, [...when, opposite(condition(test, text))]);
      return;
    }
    if (type === 'LogicalExpression' && (node as unknown as Expression).operator === '&&') {
      const { left, right } = node as unknown as Record<'left' | 'right', Expression>;
      collect(right, parts, [...when, condition(left, text)]);
      return;
    }
    if (type === 'Property') {
      const { key, value: test } = node as unknown as { key: Expression; value: Expression };
      collect(key, parts, [...when, condition(test, text)]);
      return;
    }
    for (const [key, child] of Object.entries(node)) if (!skippedKeys.has(key)) collect(child, parts, when);
  };
  const visit = (node: unknown): void => {
    if (Array.isArray(node)) return node.forEach(visit);
    if (!node || typeof node !== 'object') return;
    const { type, start, name, value } = node as { type?: string; start: number; name?: string; value?: unknown };
    if (type === 'Attribute' && name === 'class') {
      const parts: ClassPart[] = [];
      collect(value, parts, []);
      lists.push({ line: text.slice(0, start).split('\n').length, parts });
      return;
    }
    for (const [key, child] of Object.entries(node)) if (!skippedKeys.has(key)) visit(child);
  };
  visit(parse(text, { modern: true }).fragment);
  return lists;
}

// Text that is only readable on its own fill, such as the accent or selected one.
const pairedText = /(?<![\w:-])text-(?:[a-z-]+-foreground|background)(?![\w-])/;
const hoverFill = /(?<![\w-])hover:bg-/;
const colourFade = /(?<![\w-])transition(?:-all|-colors|-\[[^\]]*(?:color|all)[^\]]*\])?(?![\w-])/;

/**
 * Controls that select by swapping to text paired with a fill, and either let
 * a hover fill replace that fill or fade between the two text colours (bug
 * classes 16 and 55, https://github.com/Rekenraam/rekenraam/issues/320).
 */
function unreadableSelections(file: string, text: string): string[] {
  return classLists(text).flatMap(({ line, parts }) => {
    const found = new Set<string>();
    for (const selected of parts.filter((part) => pairedText.test(part.text) && part.when.length > 0)) {
      const together = parts.filter((part) => canHoldTogether([...selected.when, ...part.when]));
      if (together.some((part) => hoverFill.test(part.text))) found.add(`${file}:${line} hover fill over selected text`);
      if (parts.some((part) => colourFade.test(part.text))) found.add(`${file}:${line} fades to selected text`);
    }
    return [...found];
  });
}

function sources(directory: string): string[] {
  return readdirSync(directory).flatMap((name) => {
    const file = path.join(directory, name);
    if (statSync(file).isDirectory()) return name === 'paraglide' ? [] : sources(file);
    return /\.(svelte|ts)$/.test(name) && !/\.(test|d)\.ts$/.test(name) ? [file] : [];
  });
}

describe('theme tokens', () => {
  it('reads the theme tokens from app.css', () => {
    expect(tokens.has('danger')).toBe(true);
    expect(tokens.has('surface-strong')).toBe(true);
  });

  it('reads utilities from classes and strings, not CSS, comments or text', () => {
    const component = [
      '<script lang="ts">',
      '  // text-destructive in a comment',
      "  const tone = 'text-green-700';",
      "  const fill = (soft: boolean) => `px-2 ${soft ? 'bg-accent-soft' : 'bg-surface'} text-center`;",
      '</script>',
      '<p class="text-sm text-danger border-b border-border {tone ? \'text-muted\' : \'text-destructive\'}" class:bg-black={tone} style="border-radius: 0">',
      '  text-destructive as copy',
      '</p>',
      "<span class={['px-2', { 'text-green-700 text-muted': tone }]}></span>",
      '<style>.pill { border-radius: 0; text-align: center; outline-offset: 2px; }</style>'
    ].join('\n');
    expect(unknownUtilities('fixture.svelte', component)).toEqual([
      'fixture.svelte:3 text-green-700',
      'fixture.svelte:4 bg-accent-soft',
      'fixture.svelte:6 text-destructive',
      'fixture.svelte:6 class:bg-black',
      'fixture.svelte:9 text-green-700'
    ]);

    const module = [
      '/* bg-subtle in a comment */',
      "export const danger = 'text-destructive focus-visible:outline-foreground';",
      'export const rows = (warn: boolean) => `${warn ? `bg-warning-subtle` : "bg-surface"} rounded-md`;',
      "export const css = 'border-radius: 0';"
    ].join('\n');
    expect(unknownUtilities('fixture.ts', module)).toEqual(['fixture.ts:2 text-destructive', 'fixture.ts:3 bg-warning-subtle']);
  });

  // Parsing every source file is the cost: 1.7 s idle on 8 cores for 370
  // files, 3.7-4.5 s in the full suite beside a backend test run (load 16-22,
  // 2026-11-18). Earlier runs on a loaded machine timed out at vitest's 5 s
  // default (#570); the budget leaves room for heavier load and for src to grow.
  it('uses only colour utilities that name a semantic token', { timeout: 20_000 }, () => {
    const unknown = sources(src).flatMap((file) => unknownUtilities(path.relative(src, file), readFileSync(file, 'utf8')));
    expect(unknown).toEqual([]);
  });

  it('tells a selected state that hover or a fade makes unreadable from one it does not', () => {
    const component = [
      "<a class={['px-3 transition hover:bg-control-hover', { 'bg-selected text-selected-foreground': on, 'text-foreground': !on }]}></a>",
      '<a class="hover:bg-control-hover {on ? \'bg-accent text-accent-foreground\' : \'bg-control\'}"></a>',
      "<a class={`transition-colors ${on ? 'bg-accent text-accent-foreground' : 'bg-control'}`}></a>",
      "<a class={['px-3', on && 'bg-selected text-selected-foreground hover:bg-control-hover']}></a>",
      "<a class={['px-3', { 'bg-selected text-selected-foreground': on, 'text-foreground hover:bg-control-hover': !on }]}></a>",
      "<a class={`px-3 ${on ? 'bg-accent text-accent-foreground' : 'bg-control hover:bg-control-hover'}`}></a>",
      "<a class={['transition hover:bg-control-hover text-foreground', { 'bg-control-hover': on }]}></a>",
      '<a class="bg-accent text-accent-foreground transition hover:opacity-95"></a>',
      // Two conditions that can both hold, then the same choice written as opposites.
      "<a class={['px-3', { 'bg-selected text-selected-foreground': on, 'hover:bg-control-hover': !disabled }]}></a>",
      `<a class="px-3 {on ? 'bg-selected text-selected-foreground' : 'bg-control'} {disabled ? '' : 'hover:bg-control-hover'}"></a>`,
      "<a class={[on && 'bg-selected text-selected-foreground', !disabled && 'hover:bg-control-hover']}></a>",
      "<a class={[tab === 'due' && 'bg-selected text-selected-foreground', { 'hover:bg-control-hover': tab !== 'due' }]}></a>",
      // The opposite can be one side of an `&&`; one side of an `||` proves nothing.
      "<a class={{ 'bg-selected text-selected-foreground': on, 'hover:bg-control-hover': !on && !disabled }}></a>",
      "<a class={{ 'bg-selected text-selected-foreground': on && !disabled, 'hover:bg-control-hover': !on }}></a>",
      "<a class={[on && 'bg-selected text-selected-foreground', !on && !disabled && 'hover:bg-control-hover']}></a>",
      "<a class={{ 'bg-selected text-selected-foreground': on, 'hover:bg-control-hover': !on || active }}></a>",
      "<a class={{ 'bg-selected text-selected-foreground': on, 'hover:bg-control-hover': !(on && active) }}></a>",
      // Opposites of a combined condition, whole or side by side.
      "<a class={on && !disabled ? 'bg-selected text-selected-foreground' : 'hover:bg-control-hover'}></a>",
      "<a class={on || active ? 'bg-selected text-selected-foreground' : 'hover:bg-control-hover'}></a>",
      "<a class={{ 'bg-selected text-selected-foreground': on && active, 'hover:bg-control-hover': !(on && active) }}></a>",
      "<a class={{ 'bg-selected text-selected-foreground': on || active, 'hover:bg-control-hover': !on && !active }}></a>",
      // A colour fade as a property list or behind a variant, then transitions that leave colour alone.
      "<a class={['transition-[color,background-color]', { 'bg-selected text-selected-foreground': on }]}></a>",
      "<a class={['motion-safe:transition-colors', { 'bg-selected text-selected-foreground': on }]}></a>",
      "<a class={['transition-opacity transition-[width] motion-reduce:transition-none', { 'bg-selected text-selected-foreground': on }]}></a>"
    ].join('\n');
    expect(unreadableSelections('fixture.svelte', component)).toEqual([
      'fixture.svelte:1 hover fill over selected text',
      'fixture.svelte:1 fades to selected text',
      'fixture.svelte:2 hover fill over selected text',
      'fixture.svelte:3 fades to selected text',
      'fixture.svelte:4 hover fill over selected text',
      'fixture.svelte:9 hover fill over selected text',
      'fixture.svelte:10 hover fill over selected text',
      'fixture.svelte:11 hover fill over selected text',
      'fixture.svelte:16 hover fill over selected text',
      'fixture.svelte:17 hover fill over selected text',
      'fixture.svelte:22 fades to selected text',
      'fixture.svelte:23 fades to selected text'
    ]);
  });

  it('never hovers or fades a selected control through unreadable colours', { timeout: 20_000 }, () => {
    const unreadable = sources(src)
      .filter((file) => file.endsWith('.svelte'))
      .flatMap((file) => unreadableSelections(path.relative(src, file), readFileSync(file, 'utf8')));
    expect(unreadable).toEqual([]);
  });

  // Fading a warning fill to 90% opacity over the surface reads 4.2:1 in the
  // light theme (#341); warning buttons show hover without changing colour.
  it('never fades a warning-filled control on hover', () => {
    const faded: string[] = [];
    for (const file of sources(src)) {
      readFileSync(file, 'utf8').split('\n').forEach((line, index) => {
        if (/(?<![\w-])bg-warning(?![\w/-])/.test(line) && /hover:opacity-/.test(line)) faded.push(`${path.relative(src, file)}:${index + 1}`);
      });
    }
    expect(faded).toEqual([]);
  });

  // A 90% accent fade read 4.39:1 over the light page background in the
  // transfer-dialog E2E check (2026-11-10). Danger fills stay at 90% because
  // their hovered pair remains above AA (#341).
  it('never fades an accent-filled control below 95% on hover', () => {
    const faded: string[] = [];
    for (const file of sources(src)) {
      readFileSync(file, 'utf8').split('\n').forEach((line, index) => {
        if (!/(?<![\w-])bg-accent(?![\w/-])/.test(line)) return;
        for (const [, value] of line.matchAll(/hover:opacity-(\d+)/g)) {
          if (Number(value) < 95) faded.push(`${path.relative(src, file)}:${index + 1}`);
        }
      });
    }
    expect(faded).toEqual([]);
  });
});
