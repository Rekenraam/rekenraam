import { describe, expect, it } from 'vitest';
import { isAPIWrite } from './write-requests';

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
});
