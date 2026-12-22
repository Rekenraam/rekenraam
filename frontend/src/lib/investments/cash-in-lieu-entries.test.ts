import { describe, expect, it } from 'vitest';
import { APIClientError, type APIErrorCode } from '#lib/api/client.ts';
import { CashInLieuEntries, type CashInLieuValues } from './cash-in-lieu-entries';

const values = (proceeds: string): CashInLieuValues => ({
  disposalOn: '2026-01-02', paymentOn: '2026-01-05', cashAccountID: '4', currencyID: '1',
  quantity: '0.5', proceeds, method: undefined, memo: '', quantities: {}
});
const refuse = (status: number, code?: APIErrorCode) => async () => { throw new APIClientError({ status, code }); };

describe('cash-in-lieu entries (#84)', () => {
  it('keeps the key and the fields of a lost save, whatever is saved after it', async () => {
    const entries = new CashInLieuEntries();
    const entry = entries.of(7);
    await expect(entry.requestKey.send(values('8.00'), refuse(0))).rejects.toBeInstanceOf(APIClientError);
    entry.keep(values('8.00'));
    expect(entries.of(7)).toBe(entry);
    expect(entries.of(7).lost).toEqual(values('8.00'));
    expect(entries.of(8).lost).toBeUndefined();

    // An edited save that is refused leaves the lost one to replay.
    await expect(entry.requestKey.send(values('9.00'), refuse(409, 'IDEMPOTENCY_KEY_REUSED'))).rejects.toBeInstanceOf(APIClientError);
    entry.keep(values('9.00'));
    expect(entry.lost).toEqual(values('8.00'));
  });

  it('forgets a refused save, and never keeps one that was answered', async () => {
    const entry = new CashInLieuEntries().of(7);
    await expect(entry.requestKey.send(values('8.00'), refuse(422, 'VALIDATION_FAILED'))).rejects.toBeInstanceOf(APIClientError);
    entry.keep(values('8.00'));
    expect(entry.lost).toBeUndefined();
  });

  it('opens empty again once the lost save was replayed', async () => {
    const entry = new CashInLieuEntries().of(7);
    let calls = 0;
    const save = async () => { calls += 1; if (calls === 1) throw new APIClientError({ status: 0 }); };
    await expect(entry.requestKey.send(values('8.00'), save)).rejects.toBeInstanceOf(APIClientError);
    entry.keep(values('8.00'));
    await entry.requestKey.resend(values('8.00'));
    expect(calls).toBe(2);
    expect(entry.lost).toBeUndefined();
  });

  // Review of PR #217: an edited save that was lost too hid the first one.
  it('returns to the first lost save once a second lost one is settled', async () => {
    let answer: () => Promise<void> = refuse(0);
    const edited = new CashInLieuEntries().of(8);
    await expect(edited.requestKey.send(values('8.00'), refuse(0))).rejects.toBeInstanceOf(APIClientError);
    edited.keep(values('8.00'));
    await expect(edited.requestKey.send(values('9.00'), () => answer())).rejects.toBeInstanceOf(APIClientError);
    edited.keep(values('9.00'));
    expect(edited.lost).toEqual(values('9.00'));
    answer = refuse(409, 'IDEMPOTENCY_KEY_REUSED');
    await expect(edited.requestKey.resend(values('9.00'))).rejects.toBeInstanceOf(APIClientError);
    expect(edited.lost).toEqual(values('8.00'));
  });

  // Review of PR #217, round 3: payment A's held success arrived after A was
  // replayed and B saved, and closed the form where C was being typed.
  it('closes only the form that still shows the payment an answer recorded', async () => {
    const entry = new CashInLieuEntries().of(7);
    const told: string[] = [];
    const form = (proceeds: string) => ({ values: () => values(proceeds), close: () => {}, superseded: () => { told.push(proceeds); } });
    const answers: Array<() => void> = [];
    const held = () => new Promise<void>((resolve) => { answers.push(resolve); });
    const save = (proceeds: string) => entry.save(values(proceeds), (onRecorded) => entry.requestKey.send(values(proceeds), held, onRecorded));

    const first = save('8.00');
    const reopened = entry.form = form('8.00');
    const replay = save('8.00');
    answers[1]();
    expect(await replay).toBe(reopened);

    const second = entry.form = form('2.00');
    const other = save('2.00');
    answers[2]();
    expect(await other).toBe(second);

    entry.form = form('3.00');
    answers[0]();
    expect(await first).toBeUndefined();
    // C was opened after A was saved: it is nobody's correction.
    expect(told).toEqual([]);

    // A form reopened on the save in flight, then edited, may be correcting it
    // (round 4): it stays open, and is told that the save was recorded.
    const slow = save('4.00');
    entry.form = form('5.00');
    answers[3]();
    expect(await slow).toBeUndefined();
    expect(told).toEqual(['5.00']);
  });
});
