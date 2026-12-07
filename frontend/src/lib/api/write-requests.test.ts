import { describe, expect, it } from 'vitest';
import { isAPIWrite, READ_ONLY_POSTS } from './write-requests';

describe('isAPIWrite', () => {
  it('treats the batched payee lookup as a read', () => {
    expect(isAPIWrite('POST', '/api/v1/payees/suggestions/batch')).toBe(false);
  });

  it('keeps payee writes as writes', () => {
    expect(isAPIWrite('POST', '/api/v1/payees')).toBe(true);
    expect(isAPIWrite('PATCH', '/api/v1/payees/12')).toBe(true);
    expect(isAPIWrite('POST', '/api/v1/payees/12/archive')).toBe(true);
    expect(isAPIWrite('PUT', '/api/v1/payees/suggestions/batch')).toBe(true);
  });

  it('never treats a safe method as a write', () => {
    for (const method of ['GET', 'HEAD', 'OPTIONS']) expect(isAPIWrite(method, '/api/v1/payees')).toBe(false);
  });

  // https://github.com/Rekenraam/rekenraam/issues/113
  it('treats previews and reconciliation-impact checks as reads, with their path parameters filled in', () => {
    expect(isAPIWrite('POST', '/api/v1/recurring/preview')).toBe(false);
    expect(isAPIWrite('POST', '/api/v1/investments/sell/preview')).toBe(false);
    expect(isAPIWrite('POST', '/api/v1/investments/sell/reconciliation-impact')).toBe(false);
    expect(isAPIWrite('POST', '/api/v1/imports/7/preview-commit')).toBe(false);
    expect(isAPIWrite('POST', '/api/v1/imports/7/rows/31/correct-sale/reconciliation-impact')).toBe(false);
    expect(isAPIWrite('POST', '/api/v1/investments/transactions/42/replace-sale/reconciliation-impact')).toBe(false);
  });

  it('keeps the writes beside a preview as writes', () => {
    expect(isAPIWrite('POST', '/api/v1/investments/sell')).toBe(true);
    expect(isAPIWrite('POST', '/api/v1/imports/7/commit')).toBe(true);
    expect(isAPIWrite('POST', '/api/v1/imports/7/rows/31/correct-sale')).toBe(true);
    expect(isAPIWrite('POST', '/api/v1/investments/transactions/42/replace-sale')).toBe(true);
    // Saves the selection and records an audit event despite its name.
    expect(isAPIWrite('POST', '/api/v1/reconciliations/5/preview')).toBe(true);
  });

  it('matches a path parameter as exactly one non-empty segment', () => {
    expect(isAPIWrite('POST', '/api/v1/imports//preview-commit')).toBe(true);
    expect(isAPIWrite('POST', '/api/v1/imports/7/8/preview-commit')).toBe(true);
    expect(isAPIWrite('POST', '/api/v1/recurring/preview/')).toBe(true);
    expect(isAPIWrite('POST', '/api/v1/recurring/previewx')).toBe(true);
  });

  it('lists each read-only operation once, as an OpenAPI template', () => {
    expect(new Set(READ_ONLY_POSTS).size).toBe(READ_ONLY_POSTS.length);
    for (const template of READ_ONLY_POSTS) expect(template).toMatch(/^\/api\/v1\/[a-z0-9{}_\/-]+$/);
  });
});
