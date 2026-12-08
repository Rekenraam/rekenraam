import { readFileSync, readdirSync, statSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

/**
 * Every account or category offered in a list is named through
 * `accountOptionLabel` or `categoryOptionLabel`, which tell same-named
 * objects apart (bug class 97 sweep). Account names need not be unique, and a
 * category's only among its siblings, so two *Savings* accounts or two
 * *Fees* categories under different parents read the same in a list labelled
 * by name alone, and picking one is a guess.
 *
 * Flagged, per line: a native `<option>` whose text is a single-object
 * account or category label (`accountDisplayName`, `categoryDisplayName`,
 * `accountLabelWithStatus`, `accountLabelByID`, `layoutAccountLabel`, the
 * transaction editor's `postingAccountLabel` and `heldAccountLabel`, a system
 * account's `systemRoleLabel`) or a
 * bare `.name` of an account- or category-like value; and the same label
 * drawn within a few lines after `role="option"` or a checkbox or radio
 * input, which offer a choice from a list the same way; a file-local alias of
 * one of those labels (`const accountName = (id) => accountLabelByID(…)`)
 * counts as the label itself. Also flagged, in `.ts` and `.svelte` files: an
 * option built as an object, `{ id, name: accountDisplayName(…) }`, whose
 * name a select later shows (the corporate-action destination picker).
 *
 * Instruments too: display names need not be unique (two share classes, two
 * listings), so an instrument option whose text is its `display_name` alone,
 * or an option built as `{ id, name: instrument.display_name }`, is flagged;
 * `instrumentOptionLabel` names it ([#129](https://github.com/Rekenraam/rekenraam/issues/129)).
 * Nor is a symbol: two listings of one fund share name and ticker, so an
 * option whose text is its `display_name` with its `symbol` (or the code when
 * there is none) is flagged as well; `instrumentTickerOptionLabel` keeps the
 * ticker and tells such a pair apart ([#140](https://github.com/Rekenraam/rekenraam/issues/140)).
 * So is an option labelled by a file-local function or arrow that builds
 * that text itself, from `display_name` and `symbol`, rather than through an
 * owner (the Returns benchmark's former `instrumentLabel`).
 * Everything else needs an entry below with its reason. Lists of other
 * objects (payees, institutions) are not covered: their names are their own
 * rules.
 */

const src = fileURLToPath(new URL('../..', import.meta.url));

const singleLabels = ['accountDisplayName', 'categoryDisplayName', 'accountLabelWithStatus', 'accountLabelByID', 'layoutAccountLabel', 'postingAccountLabel', 'heldAccountLabel', 'systemRoleLabel'];
const labelCall = (names: readonly string[]) => new RegExp(`(?:\\{|\\?|:)\\s*(?:${names.join('|')})\\(`);
const aliasDefinition = new RegExp(`(?:const|let)\\s+(\\w+)\\s*=\\s*\\([^)]*\\)[^=\\n]*=>\\s*(?:${singleLabels.join('|')})\\(`, 'g');
const builtOption = new RegExp(`\\bid:\\s*[^,{}]+,\\s*(?:name|label):\\s*(?:${singleLabels.join('|')})\\(`);
const bareName = /\{\s*(?:a|acc|\w*[aA]ccount|\w*[cC]ategory|cat|parent)\??\.name\s*\}/;
const builtInstrumentOption = /\bid:\s*[^,{}]+,\s*(?:name|label):\s*[\w$]+\??\.display_name\b/;

/**
 * The markup's text as a reader sees it, line for line: every tag (with its
 * attributes, even when it spans lines) and every comment, script or style
 * block blanked out, so an attribute such as `value={…}` on the line after
 * `<option` is never taken for the option's text. Quoted text, in an
 * attribute or inside an expression (`title={'{'}`), is read as text, so a
 * brace or `>` in it opens or closes nothing.
 */
export function shownText(text: string): string[] {
  const blank = (part: string) => part.replace(/[^\n]/g, ' ');
  // Comments, scripts and styles in one pass, in the order they open: an
  // apostrophe in a comment is prose, not a quoted value, and a '<!--' in a
  // script string starts no comment.
  const markup = text.replace(/<!--[\s\S]*?-->|<(script|style)\b[\s\S]*?<\/\1>/g, blank);
  // What the scanner is inside, innermost last: a tag, an attribute's quoted
  // value, an expression, or a string literal within an expression.
  type Context = 'tag' | 'value"' | "value'" | 'expression' | 'string"' | "string'" | 'string`';
  const stack: Context[] = [];
  let shown = '';
  for (let index = 0; index < markup.length; index++) {
    const char = markup[index];
    const hiddenBefore = stack.includes('tag');
    switch (stack.at(-1)) {
      case undefined:
        if (char === '<' && /[A-Za-z/!]/.test(markup[index + 1] ?? '')) stack.push('tag');
        else if (char === '{') stack.push('expression');
        break;
      case 'tag':
        if (char === '{') stack.push('expression');
        else if (char === '"' || char === "'") stack.push(`value${char}`);
        else if (char === '>') stack.pop();
        break;
      case 'value"':
      case "value'":
        if (char === stack.at(-1)!.slice(-1)) stack.pop();
        else if (char === '{') stack.push('expression');
        break;
      case 'expression':
        if (char === '{') stack.push('expression');
        else if (char === '}') stack.pop();
        else if (char === '"' || char === "'" || char === '`') stack.push(`string${char}`);
        break;
      default: {
        // A string literal: an escape skips the next character, and a
        // template literal's `${` opens an expression of its own.
        const quote = stack.at(-1)!.slice(-1);
        if (char === '\\') {
          shown += hiddenBefore ? ' ' : char;
          index++;
          if (index < markup.length) shown += markup[index] === '\n' ? '\n' : hiddenBefore ? ' ' : markup[index];
          continue;
        }
        if (char === quote) stack.pop();
        else if (quote === '`' && char === '$' && markup[index + 1] === '{') {
          shown += hiddenBefore ? '  ' : '${';
          index++;
          stack.push('expression');
          continue;
        }
      }
    }
    shown += char === '\n' ? '\n' : hiddenBefore || stack.includes('tag') ? ' ' : char;
  }
  return shown.split('\n');
}

const displayName = /^[\w$]+\??\.display_name$/;
const symbolOrCode = /^[\w$]+\??\.symbol(?:\s*(?:\?\?|\|\|)\s*[\w$]+\??\.commodity_code)?$/;

/**
 * Shown text that is an object's `display_name`, alone or with its `symbol`
 * (or the code standing in for a missing symbol), and nothing else (block
 * markers set aside).
 */
function displayNameAlone(shown: string): boolean {
  const expressions = [...shown.matchAll(/\{([^{}]*)\}/g)].map((match) => match[1].trim())
    .filter((expression) => !/^[#/:@]/.test(expression));
  return expressions.some((expression) => displayName.test(expression))
    && expressions.every((expression) => displayName.test(expression) || symbolOrCode.test(expression));
}
const optionLookahead = 12;

/**
 * Walks code from `start`, tracking bracket depth, and returns the first
 * index where `stop` holds for a code character (given the depth after it),
 * or the text's length. Quoted strings and a template's text are read as
 * text, so a bracket, `;` or line break in a label is no delimiter; a
 * template's `${…}` is code again.
 */
function walkCode(text: string, start: number, stop: (char: string, depth: number) => boolean): number {
  let depth = 0;
  // The depth at which each open template's current `${` began.
  const templates: number[] = [];
  const templateText = (from: number) => {
    let index = from;
    for (; index < text.length; index++) {
      if (text[index] === '\\') index++;
      else if (text[index] === '`') return index;
      else if (text[index] === '$' && text[index + 1] === '{') {
        templates.push(depth);
        return index + 1;
      }
    }
    return index;
  };
  for (let index = start; index < text.length; index++) {
    const char = text[index];
    if (char === '"' || char === "'") {
      for (index++; index < text.length && text[index] !== char && text[index] !== '\n'; index++) {
        if (text[index] === '\\') index++;
      }
    } else if (char === '`') {
      index = templateText(index + 1);
    } else if (char === '}' && templates.length && templates.at(-1) === depth) {
      templates.pop();
      index = templateText(index + 1);
    } else {
      if ('([{'.includes(char)) depth++;
      else if (')]}'.includes(char)) depth--;
      if (stop(char, depth)) return index;
    }
  }
  return text.length;
}

/** The index just past the bracket that closes the one at `open`. */
function closing(text: string, open: number): number {
  return Math.min(walkCode(text, open, (char, depth) => ')]}'.includes(char) && depth === 0) + 1, text.length);
}

/**
 * The index where an expression body starting at `start` ends: its first `;`
 * or line break outside brackets and literals, or a bracket that closes one
 * it did not open. A grouped part, `(a || b) + c`, does not end it.
 */
function expressionEnd(text: string, start: number): number {
  return walkCode(text, start, (char, depth) => depth < 0 || (depth === 0 && (char === ';' || char === '\n')));
}

/**
 * File-local functions and arrows whose body builds an instrument's label
 * from its `display_name` and `symbol` without an owner: a call to one
 * labels an option the way the replaced markup did.
 */
export function instrumentLabelWrappers(text: string): string[] {
  // A function, or an arrow with parenthesized parameters or one bare parameter.
  const definitions = /\bfunction\s+(\w+)\s*\(|\b(?:const|let)\s+(\w+)\s*=\s*(?:\(|(?=[\w$]+\s*=>))/g;
  return [...text.matchAll(definitions)].flatMap((match) => {
    const after = match.index + match[0].length;
    const params = match[0].endsWith('(') ? closing(text, after - 1) : after + /^[\w$]+/.exec(text.slice(after))![0].length;
    const head = (match[1] ? /^[^{;]*?\{/ : /^\s*(?::[^=]*?)?=>\s*/).exec(text.slice(params));
    if (!head) return [];
    let start = params + head[0].length;
    if (match[1]) start--;
    // A block runs to its closing brace; an expression to its end, over the
    // lines its brackets span.
    const body = text.slice(start, text[start] === '{' ? closing(text, start) : expressionEnd(text, start));
    const ownLabel = /\.display_name\b/.test(body) && /\bsymbol\b/.test(body) && !/\binstrument(?:Ticker)?OptionLabel\(/.test(body);
    return ownLabel ? [match[1] ?? match[2]] : [];
  });
}

// file → line fragments that may match, each with its reason. A fragment
// that no longer matches anything fails the test, so the list cannot rot.
const searchResult = { fragment: '{inst.display_name}', reason: 'An instrument search result shows its symbol beside the name; the shared combobox of [#69](https://github.com/Rekenraam/rekenraam/issues/69) labels its results through instrumentOptionLabel.' };
const allowed: Record<string, { fragment: string; reason: string }[]> = {
  'lib/investments/buy-form.svelte': [searchResult],
  'lib/investments/sell-form.svelte': [searchResult],
  'lib/investments/dividend-form.svelte': [searchResult],
  'lib/investments/short-trade-form.svelte': [searchResult]
};

function sourceFiles(dir: string): string[] {
  return readdirSync(dir).flatMap((entry) => {
    const full = path.join(dir, entry);
    if (statSync(full).isDirectory()) return entry === 'paraglide' ? [] : sourceFiles(full);
    return entry.endsWith('.svelte') || (entry.endsWith('.ts') && !entry.endsWith('.test.ts') && !entry.endsWith('.d.ts')) ? [full] : [];
  });
}

/** Option text is markup, so a `.ts` file (`markup` false) is checked only for built options. */
export function singleObjectOptionLabels(text: string, markup = true): { line: number; text: string }[] {
  const lines = text.split('\n');
  const singleLabel = labelCall([...singleLabels, ...[...text.matchAll(aliasDefinition)].map((match) => match[1]), ...instrumentLabelWrappers(text)]);
  const shown = markup ? shownText(text) : [];
  let listOptionUntil = -1;
  let optionOpen = false;
  return lines.flatMap((line, index) => {
    if (builtOption.test(line) || builtInstrumentOption.test(line)) return [{ line: index + 1, text: line.trim() }];
    if (!markup) return [];
    if (/role="option"|type="(?:checkbox|radio)"/.test(line)) listOptionUntil = index + optionLookahead;
    // An <option> whose text sits on the lines after its tag is still an option.
    const opens = /<option\b/.test(line);
    const inOption = opens || optionOpen || index <= listOptionUntil;
    const lastOpen = line.lastIndexOf('<option'), lastClose = line.lastIndexOf('</option>');
    if (opens || lastClose >= 0) optionOpen = lastOpen > lastClose;
    const labelled = singleLabel.test(line) || bareName.test(line) || displayNameAlone(shown[index]);
    return labelled && inOption ? [{ line: index + 1, text: line.trim() }] : [];
  });
}

describe('account, category and instrument options are told apart', () => {
  const files = sourceFiles(src).map((full) => path.relative(src, full).split(path.sep).join('/'));

  it('finds no option labelled by its own name alone', () => {
    const offenders: string[] = [];
    const used = new Set<string>();
    for (const file of files) {
      for (const hit of singleObjectOptionLabels(readFileSync(path.join(src, file), 'utf8'), file.endsWith('.svelte'))) {
        const entry = allowed[file]?.find((candidate) => hit.text.includes(candidate.fragment));
        if (entry) used.add(`${file}::${entry.fragment}`);
        else offenders.push(`${file}:${hit.line}: ${hit.text}`);
      }
    }
    expect(offenders).toEqual([]);
    const stale = Object.entries(allowed).flatMap(([file, entries]) =>
      entries.filter((entry) => !used.has(`${file}::${entry.fragment}`)).map((entry) => `${file}: ${entry.fragment}`));
    expect(stale).toEqual([]);
  });

  it('flags each spelling the sweep replaced', () => {
    for (const text of [
      '<option value={account.id}>{accountDisplayName(account)}</option>',
      '{#each cash as account (account.id)}<option value={account.id}>{accountDisplayName(account)}</option>{/each}',
      '<option value={a.id}>{postingAccountLabel(a)}</option>',
      '<option value={String(parent.id)}>{categoryDisplayName(parent)}</option>',
      '<option value={category.id}>{category.name}</option>',
      '<option value={account.id}>{layoutAccountLabel(account)}</option>',
      'role="option"\n  aria-selected={index === categoryActive}\n>\n  <span class="min-w-0 truncate">{categoryDisplayName(cat)}</span>',
      'const accountName = (id: number) => accountLabelByID(accounts, id) ?? `#${id}`;\n<option value={String(id)}>{accountName(id)}</option>',
      '.map((account) => ({ id: account.id, name: accountDisplayName(account), source: false }))',
      '<option value={holding.key}>\n  {accountLabelByID(accounts, holding.accountID) ?? `#${holding.accountID}`} · {instrumentLabel(holding.commodityID)}\n</option>',
      '<option value={String(instrument.commodity_id)}>{instrument.display_name}</option>',
      '{#each instruments as instrument (instrument.commodity_id)}<option value={instrument.commodity_id}>{instrument?.display_name}</option>{/each}',
      '<option value={String(instrument.commodity_id)}>\n  {instrument.display_name}\n</option>',
      '<option\n  value={String(instrument.commodity_id)}>{instrument.display_name}</option>',
      '<option\n  value={String(instrument.commodity_id)}\n  disabled={count > 1}>{instrument.display_name}</option>',
      "<option value={id} title={'{'}>{instrument.display_name}</option>",
      "<!-- The owner's options -->\n<option value={id}>{instrument.display_name}</option>",
      "<!-- a <b> 'tag' {\n  over lines -->\n<option value={id}>\n  {instrument.display_name}\n</option>",
      "<script lang=\"ts\">\n  const marker = '<!--';\n</script>\n<select><option value={id}>{instrument.display_name}</option></select>\n<!-- a real comment -->",
      '<option value={id} title="a > b">{instrument.display_name}</option>',
      '<option value={id} title={`${"}"}`}>\n  {instrument.display_name}\n</option>',
      'role="option"\n  aria-selected={selected}\n>\n  <span class="ml-2 text-muted">{inst.display_name}</span>',
      '.map((instrument) => ({ id: instrument.commodity_id, name: instrument.display_name }))',
      // The ticker selects #140 replaced: a symbol is not unique either.
      '<option value={String(instrument.commodity_id)}>{instrument.symbol ?? instrument.commodity_code} · {instrument.display_name}</option>',
      '<option value={String(instrument.commodity_id)}>{instrument.display_name} ({instrument.symbol || instrument.commodity_code})</option>',
      '<option value={String(instrument.commodity_id)}>\n  {instrument.display_name} ({instrument.symbol})\n</option>',
      // The Returns benchmark's formatter before #140, exactly as it was.
      [
        'function instrumentLabel(instrument: InvestmentInstrumentResponse): string {',
        '    const symbol = instrument.symbol || instrument.commodity_code;',
        '    return instrument.display_name && instrument.display_name !== symbol ? `${symbol} · ${instrument.display_name}` : symbol;',
        '  }',
        '<option value={String(instrument.commodity_id)}>{instrumentLabel(instrument)}</option>'
      ].join('\n'),
      // Arrows with a bare parameter, and typed with a body over several lines.
      'const tickerName = item => `${item.symbol} · ${item.display_name}`;\n<option value={id}>{tickerName(item)}</option>',
      [
        'const tickerName = (item: Instrument): string => (',
        '  `${item.symbol || item.commodity_code}`',
        '    + ` · ${item.display_name}`',
        ');',
        '<option value={id}>{tickerName(item)}</option>'
      ].join('\n'),
      // A grouped first operand does not end the body.
      "const tickerName = (item: Instrument) => (item.symbol || item.commodity_code) + ' · ' + item.display_name;\n<option value={id}>{tickerName(item)}</option>",
      // Delimiters inside label text are text: a semicolon, a brace, a line break.
      'const tickerName = (item: Instrument) => `${item.symbol}; ${item.display_name}`;\n<option value={id}>{tickerName(item)}</option>',
      "const tickerName = (item: Instrument) => item.symbol + ') ' + item.display_name;\n<option value={id}>{tickerName(item)}</option>",
      "function tickerName(item: Instrument) {\n  const close = '}';\n  return `${item.symbol}${close}\n${item.display_name}`;\n}\n<option value={id}>{tickerName(item)}</option>",
      'const tickerName = (item: Instrument) => `${item.symbol ?? item.commodity_code} · ${item.display_name}`;\n<option value={id}>{tickerName(item)}</option>'
    ]) {
      expect(singleObjectOptionLabels(text), text).toHaveLength(1);
    }
  });

  it('passes the owners and labels outside lists', () => {
    for (const text of [
      '<option value={account.id}>{accountOptionLabel(account, accounts)}</option>',
      '<option value={String(parent.id)}>{categoryOptionLabel(parent, parentOptions)}</option>',
      '<option value={source.id}>{source.name}</option>',
      '<h2>{accountDisplayName(account)}</h2>',
      '<option value={commodity.id}>{commodity.code}</option>',
      '<option value="">{m.pick()}</option>\n<p>{accountDisplayName(account)}</p>',
      'const accountName = (id: number) => accountLabelByID(accounts, id);\n<p>{accountName(id)}</p>',
      'm.categories_action_edit({ name: categoryDisplayName(category) })',
      '.map((age) => ({ accountID: age.account_id, label: accountDisplayName(account), age }))',
      '<option value={String(instrument.commodity_id)}>{instrumentOptionLabel(instrument, newInstruments)}</option>',
      '<option value={String(instrument.commodity_id)}>{instrument.commodity_code} · {instrument.display_name}</option>',
      '<h2>{instrument.display_name}</h2>',
      '<option\n  value={instrument.display_name}>{instrumentOptionLabel(instrument, list)}</option>',
      '<script lang="ts">\n  const late = a <b && c > d;\n</script>\n<option value={id}>{instrumentOptionLabel(instrument, list)}</option>',
      "<option value={id} title={'}'}>{instrumentOptionLabel(instrument, list)}</option>\n<p>{instrument.display_name}</p>",
      "<option value={String(instrument.commodity_id)}>{instrumentTickerOptionLabel(instrument, instruments, 'name-first')}</option>",
      '<h2>{instrument.display_name} ({instrument.symbol || instrument.commodity_code})</h2>',
      `function instrumentLabel(instrument: InvestmentInstrumentResponse): string {
    return instrumentTickerOptionLabel(instrument, benchmarkInstruments, 'ticker-first-other-name');
  }
<option value={String(instrument.commodity_id)}>{instrumentLabel(instrument)}</option>`,
      'function instrumentName(id: number) {\n  const instrument = find(id);\n  return `${instrument.display_name} (${instrument.symbol})`;\n}\n<td>{instrumentName(row.id)}</td>'
    ]) {
      expect(singleObjectOptionLabels(text), text).toEqual([]);
    }
  });
});
