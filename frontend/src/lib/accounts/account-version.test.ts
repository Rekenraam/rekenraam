import { describe, expect, it, vi } from 'vitest';
import { APIClientError } from '#lib/api/client.ts';
import type { AccountResponse } from '#lib/api/accounts.ts';
import { accountLifecycleCommands, holdsAccountEdit, saveAccountEdit, type AccountEdit } from './account-version.ts';

const stale = () => new APIClientError({ status: 409, code: 'ACCOUNT_VERSION_STALE' });
const lost = () => new APIClientError({ status: 0, code: 'INTERNAL_ERROR' });

const base = {
  id: 7, version_id: 40, status: 'active', name: 'Everyday', account_class: 'asset', account_kind: 'checking',
  default_commodity_id: 1, allows_postings: true, comment_markdown: '', opened_on: '2026-01-01', effective_from: '2026-01-01'
} as AccountResponse;
const edit: AccountEdit = {
  name: 'Joint', account_class: 'asset', account_kind: 'checking', default_commodity_id: 1, allows_postings: true, opened_on: '2026-01-01'
};
const applied = { ...base, version_id: 41, name: 'Joint' } as AccountResponse;
const references = {
  currencyCode: (id: number) => (id === 5 ? 'CHF' : 'EUR'),
  inheritedCountry: ({ parent_account_id: parent, institution_id: institution }: AccountEdit) => (parent ? 'NL' : institution ? 'DE' : undefined)
};
const holds = (stored: AccountResponse, sent: AccountEdit) => holdsAccountEdit(stored, sent, references);

describe('holdsAccountEdit', () => {
  it('recognises an edit as the server stores it', () => {
    expect(holds(applied, edit)).toBe(true);
    // The institution and country a child takes from its parent.
    expect(holds({ ...applied, parent_account_id: 3, institution_id: 9, country_code: 'NL' }, { ...edit, parent_account_id: 3 })).toBe(true);
    expect(holds({ ...applied, institution_id: 9, country_code: 'DE' }, { ...edit, institution_id: 9 })).toBe(true);
    // A currency added by code is stored as its new id.
    expect(holds({ ...applied, default_commodity_id: 5 }, { ...edit, default_commodity_id: undefined, default_commodity_code: 'CHF' })).toBe(true);
    // An opened date left out keeps the stored one.
    expect(holds(applied, { ...edit, opened_on: undefined })).toBe(true);
  });

  it.each<[string, Partial<AccountResponse>]>([
    ['name', { name: 'Other' }],
    ['code', { code: 'OTHER' }],
    ['kind', { account_kind: 'savings' }],
    ['parent', { parent_account_id: 3 }],
    ['institution', { institution_id: 9 }],
    ['country', { country_code: 'BE' }],
    ['currency', { default_commodity_id: 2 }],
    ['posting behaviour', { allows_postings: false }],
    ['number hint', { number_last4: '1234' }],
    ['notes', { comment_markdown: 'Shared' }],
    ['opened date', { opened_on: '2025-01-01' }]
  ])('sees another %s', (_, change) => {
    expect(holds({ ...applied, ...change } as AccountResponse, edit)).toBe(false);
  });

  it('sees another currency than the one the edit added', () => {
    expect(holds({ ...applied, default_commodity_id: 2 }, { ...edit, default_commodity_id: undefined, default_commodity_code: 'CHF' })).toBe(false);
  });
});

describe('saveAccountEdit', () => {
  it('sends the version the form was read at', async () => {
    const send = vi.fn().mockResolvedValue(applied);
    await saveAccountEdit(base, edit, [], { send, read: vi.fn(), holds });
    expect(send).toHaveBeenCalledExactlyOnceWith({ ...edit, expected_version_id: 40 });
  });

  it('never resends over a change it did not make', async () => {
    const send = vi.fn().mockRejectedValue(stale());
    const read = vi.fn().mockResolvedValue({ ...base, version_id: 41, name: 'Someone else' });
    await expect(saveAccountEdit(base, edit, [], { send, read, holds })).rejects.toMatchObject({ code: 'ACCOUNT_VERSION_STALE' });
    expect(read).not.toHaveBeenCalled();
    // An earlier save with an unknown outcome does not change that.
    await expect(saveAccountEdit(base, edit, [{ ...edit, name: 'First try' }], { send, read, holds })).rejects.toMatchObject({ code: 'ACCOUNT_VERSION_STALE' });
    expect(send).toHaveBeenCalledTimes(2);
  });

  it('takes its own save whose answer was lost as saved', async () => {
    const send = vi.fn().mockRejectedValue(stale());
    await saveAccountEdit(base, edit, [edit], { send, read: async () => applied, holds });
    expect(send).toHaveBeenCalledTimes(1);
  });

  it('goes on from its own earlier save when the form changed since', async () => {
    const send = vi.fn().mockRejectedValueOnce(stale()).mockResolvedValue(applied);
    const later = { ...edit, number_last4: '4321' };
    await saveAccountEdit(base, later, [edit], { send, read: async () => applied, holds });
    expect(send).toHaveBeenLastCalledWith({ ...later, expected_version_id: 41 });
  });

  // PR 315 review: the comparison left the date and the reason out, so a
  // retry that changed only one of them closed as saved with nothing written.
  it.each<[string, Partial<AccountEdit>]>([
    ['date', { effective_from: '2026-03-01' }],
    ['reason', { change_reason: 'Corrected' }]
  ])('writes a retry that changes only the %s', async (_, change) => {
    const send = vi.fn().mockRejectedValueOnce(stale()).mockResolvedValue(applied);
    const later = { ...edit, ...change };
    await saveAccountEdit(base, later, [edit], { send, read: async () => applied, holds });
    expect(send).toHaveBeenLastCalledWith({ ...later, expected_version_id: 41 });
  });

  it('writes a lost dated save again unless the stored version is that one', async () => {
    const dated = { ...edit, effective_from: '2026-03-01' };
    const send = vi.fn().mockRejectedValueOnce(stale()).mockResolvedValue(applied);
    await saveAccountEdit(base, dated, [dated], { send, read: async () => ({ ...applied, effective_from: '2026-12-24' }), holds });
    expect(send).toHaveBeenCalledTimes(2);

    send.mockReset().mockRejectedValue(stale());
    await saveAccountEdit(base, dated, [dated], { send, read: async () => ({ ...applied, effective_from: '2026-03-01' }), holds });
    expect(send).toHaveBeenCalledTimes(1);
  });

  // PR 315 review: the first save never arrived, the second was applied. The
  // stored version cannot say which, so taking the retry as written kept the
  // date or the reason the owner had just removed.
  it.each<[string, Partial<AccountEdit>, Partial<AccountResponse>]>([
    ['date', { effective_from: '2026-03-01' }, { effective_from: '2026-03-01' }],
    ['reason', { change_reason: 'Corrected' }, { change_reason: 'Corrected' }]
  ])('writes a retry that removes the %s of a lost save', async (_, removed, recorded) => {
    const send = vi.fn().mockRejectedValueOnce(stale()).mockResolvedValue(applied);
    await saveAccountEdit(base, edit, [edit, { ...edit, ...removed }], { send, read: async () => ({ ...applied, ...recorded }), holds });
    expect(send).toHaveBeenCalledTimes(2);
    expect(send).toHaveBeenLastCalledWith({ ...edit, expected_version_id: 41 });
  });

  it('reports the same change made by someone else, whatever its date', async () => {
    const send = vi.fn().mockRejectedValue(stale());
    await expect(saveAccountEdit(base, edit, [{ ...edit, name: 'First try' }], { send, read: async () => applied, holds })).rejects.toMatchObject({ code: 'ACCOUNT_VERSION_STALE' });
    expect(send).toHaveBeenCalledTimes(1);
  });

  it('passes any other refusal on without a second request', async () => {
    const send = vi.fn().mockRejectedValue(new APIClientError({ status: 409, code: 'CONFLICT' }));
    const read = vi.fn();
    await expect(saveAccountEdit(base, edit, [edit], { send, read, holds })).rejects.toMatchObject({ code: 'CONFLICT' });
    expect(send).toHaveBeenCalledTimes(1);
    expect(read).not.toHaveBeenCalled();
  });
});

describe('accountLifecycleCommands', () => {
  it('names the version shown and dates a close by its closed day', async () => {
    const send = vi.fn().mockResolvedValue(base);
    const command = accountLifecycleCommands({ send, read: vi.fn() });
    await command(base, 'close', 'csrf', '2026-06-01');
    await command(base, 'archive', 'csrf', '2026-06-01');
    await command(base, 'reopen', 'csrf');
    expect(send.mock.calls.map((call) => call[3])).toEqual([
      { closed_on: '2026-06-01', expected_version_id: 40 },
      { effective_from: '2026-06-01', expected_version_id: 40 },
      { expected_version_id: 40 }
    ]);
  });

  it('reports a change it did not make, even when the account ended up closed', async () => {
    const read = vi.fn().mockResolvedValue({ ...base, status: 'closed' });
    const command = accountLifecycleCommands({ send: vi.fn().mockRejectedValue(stale()), read });
    await expect(command(base, 'close', 'csrf')).rejects.toMatchObject({ code: 'ACCOUNT_VERSION_STALE' });
    expect(read).not.toHaveBeenCalled();
  });

  it('takes its own command whose answer was lost as done, and only once', async () => {
    const send = vi.fn().mockRejectedValueOnce(lost()).mockRejectedValue(stale());
    const command = accountLifecycleCommands({ send, read: async () => ({ ...base, version_id: 41, status: 'closed', closed_on: '2026-06-01' }) });
    await expect(command(base, 'close', 'csrf', '2026-06-01')).rejects.toMatchObject({ status: 0 });
    await command(base, 'close', 'csrf', '2026-06-01');
    await expect(command(base, 'close', 'csrf', '2026-06-01')).rejects.toMatchObject({ code: 'ACCOUNT_VERSION_STALE' });
  });

  it('reports a stale refusal when the lost command was not applied', async () => {
    const send = vi.fn().mockRejectedValueOnce(lost()).mockRejectedValue(stale());
    const command = accountLifecycleCommands({ send, read: async () => ({ ...base, version_id: 41, name: 'Renamed' }) });
    await expect(command(base, 'close', 'csrf')).rejects.toMatchObject({ status: 0 });
    await expect(command(base, 'close', 'csrf')).rejects.toMatchObject({ code: 'ACCOUNT_VERSION_STALE' });
  });
});
