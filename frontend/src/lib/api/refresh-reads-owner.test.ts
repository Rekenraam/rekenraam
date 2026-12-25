import { readFileSync, readdirSync, statSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

/**
 * A refresh after a write goes through `refreshReads` (bug class 95,
 * https://github.com/Rekenraam/rekenraam/issues/321). A bare
 * `invalidateQueries` joins a first load that began before the write, and the
 * page then keeps the state from before it.
 *
 * Flagged: every call of `invalidateQueries`, `refetchQueries` or
 * `resetQueries` outside the helper. A Retry button follows no write, so it
 * may call one, and is listed below. `query.refetch()` is not flagged: it has
 * the same weakness, but most uses are Retry buttons and this check cannot
 * tell them apart.
 */

const src = fileURLToPath(new URL('../..', import.meta.url));
const owner = 'lib/api/refresh-reads.ts';
const bareCall = /\b(?:invalidateQueries|refetchQueries|resetQueries)\s*\(/;

// file → line fragment that may match, with its reason. A fragment that no
// longer matches anything fails the test, so the list cannot rot.
const pickerRetry = {
  fragment: "onRetry={() => queryClient.invalidateQueries({ queryKey: ['api', 'accounts', 'investment-entry'] })}",
  reason: 'the Retry button of the account pickers; no write came before it'
};
const allowed: Record<string, { fragment: string; reason: string }> = {
  'lib/imports/dividend-review.svelte': {
    fragment: 'onclick={() => client.invalidateQueries()}', reason: 'the Retry button of the failed list; no write came before it'
  },
  'lib/investments/buy-form.svelte': pickerRetry,
  'lib/investments/dividend-form.svelte': pickerRetry,
  'lib/investments/sell-form.svelte': pickerRetry,
  'lib/investments/short-trade-form.svelte': pickerRetry
};

function sourceFiles(dir: string): string[] {
  return readdirSync(dir).flatMap((entry) => {
    const full = path.join(dir, entry);
    if (statSync(full).isDirectory()) return entry === 'paraglide' ? [] : sourceFiles(full);
    return /\.(ts|svelte)$/.test(entry) && !entry.endsWith('.test.ts') && !entry.endsWith('.d.ts') ? [full] : [];
  });
}

function bareCalls(text: string): { line: number; text: string }[] {
  return text.split('\n').flatMap((line, index) => (bareCall.test(line) ? [{ line: index + 1, text: line.trim() }] : []));
}

describe('a refresh after a write has one owner', () => {
  it('finds no bare refresh outside refresh-reads.ts', () => {
    const offenders: string[] = [];
    const used = new Set<string>();
    for (const full of sourceFiles(src)) {
      const file = path.relative(src, full).split(path.sep).join('/');
      if (file === owner) continue;
      for (const hit of bareCalls(readFileSync(full, 'utf8'))) {
        if (allowed[file] && hit.text.includes(allowed[file].fragment)) used.add(file);
        else offenders.push(`${file}:${hit.line}: ${hit.text}`);
      }
    }
    expect(offenders).toEqual([]);
    expect(Object.keys(allowed).filter((file) => !used.has(file))).toEqual([]);
  });

  it('flags the spellings the sweep removed and passes the helper', () => {
    for (const line of [
      'await queryClient.invalidateQueries({ queryKey: payeesQueryKey });',
      'this.queryClient.invalidateQueries({ queryKey: transactionsQueryKey }),',
      '].map(queryKey => client.invalidateQueries({ queryKey })));',
      'void queryClient.refetchQueries({ queryKey: homeQueryKey });'
    ]) {
      expect(bareCalls(line), line).toHaveLength(1);
    }
    for (const line of [
      'await refreshReads(queryClient, payeesQueryKey);',
      "queryClient: Pick<QueryClient, 'cancelQueries' | 'invalidateQueries'>,",
      ' * `invalidateQueries` alone is not enough.'
    ]) {
      expect(bareCalls(line), line).toEqual([]);
    }
  });
});
