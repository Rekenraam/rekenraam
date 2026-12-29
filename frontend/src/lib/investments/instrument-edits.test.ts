import { describe, expect, it } from 'vitest';
import { APIClientError } from '#lib/api/client.ts';
import type { Instrument } from '#lib/api/instruments.ts';
import { InstrumentEdits } from './instrument-edits.ts';

function editor() {
  const edits = new InstrumentEdits();
  const sent: Array<{ key: string; earlier: string[] }> = [];
  const save = (failure?: APIClientError) => edits.save(async (key, earlier) => {
    sent.push({ key, earlier });
    if (failure) throw failure;
    return {} as Instrument;
  });
  return { save, sent };
}
const lost = new APIClientError({ status: 0 });

describe('InstrumentEdits', () => {
  it('names every save that got no answer until one is answered', async () => {
    const { save, sent } = editor();
    await expect(save(lost)).rejects.toBe(lost);
    await expect(save(new APIClientError({ status: 500 }))).rejects.toMatchObject({ status: 500 });
    await save();
    await save();
    const [first, second] = sent.map((item) => item.key);
    expect(sent.map((item) => item.earlier)).toEqual([[], [first], [first, second], []]);
    expect(new Set(sent.map((item) => item.key)).size).toBe(4);
  });

  it('keeps an unanswered save through a refusal, which wrote nothing itself', async () => {
    const { save, sent } = editor();
    await expect(save(lost)).rejects.toBe(lost);
    await expect(save(new APIClientError({ status: 400, code: 'VALIDATION_FAILED' }))).rejects.toMatchObject({ status: 400 });
    await save();
    expect(sent[2].earlier).toEqual([sent[0].key]);
  });

  it('names no more saves than the server accepts', async () => {
    const { save, sent } = editor();
    for (let i = 0; i < 22; i++) await expect(save(lost)).rejects.toBe(lost);
    await save();
    expect(sent.at(-1)!.earlier).toEqual(sent.slice(2, 22).map((item) => item.key));
  });
});
