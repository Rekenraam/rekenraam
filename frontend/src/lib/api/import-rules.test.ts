import { describe, expect, it } from 'vitest';
import { changesImportRuleTargets } from './import-rules';

// PR 118 review: a tag or category archived from its own page left a cached
// Rules view showing the target as active, because only payee writes
// refreshed the rules.
describe('changesImportRuleTargets', () => {
  it('refreshes rules after writes to the records a rule can target', () => {
    for (const path of [
      '/api/v1/payees/7/archive',
      '/api/v1/payees/7',
      '/api/v1/tags/9/archive',
      '/api/v1/tags/9/restore',
      '/api/v1/tags/9',
      '/api/v1/categories/3/disable',
      '/api/v1/categories/3/restore',
      '/api/v1/categories/3'
    ]) {
      expect(changesImportRuleTargets(path), path).toBe(true);
    }
  });

  it('leaves rules alone for unrelated writes', () => {
    for (const path of ['/api/v1/transactions', '/api/v1/accounts/4/archive', '/api/v1/imports/2', '/api/v1/tagsets']) {
      expect(changesImportRuleTargets(path), path).toBe(false);
    }
  });
});
