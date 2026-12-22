import { describe, expect, it } from 'vitest';
import { sessionWorkSettled, trackSessionWork } from './session-writes.ts';

function settledFlag(sessionID: number) {
  const flag = { settled: false };
  const wait = sessionWorkSettled(sessionID).then(() => { flag.settled = true; });
  return { flag, wait };
}
const tick = () => new Promise((resolve) => setTimeout(resolve, 0));

describe('session work in flight', () => {
  it('waits for the session\'s own work only', async () => {
    const write = Promise.withResolvers<string>();
    const tracked = trackSessionWork(1, () => write.promise);
    const own = settledFlag(1);
    await sessionWorkSettled(2);
    await tick();
    expect(own.flag.settled).toBe(false);
    write.resolve('saved');
    await expect(tracked).resolves.toBe('saved');
    await own.wait;
  });

  it('settles after a failed write and leaves the failure to its caller', async () => {
    const tracked = trackSessionWork(1, () => Promise.reject(new Error('lost')));
    await sessionWorkSettled(1);
    await expect(tracked).rejects.toThrow('lost');
  });

  it('waits for a status read that a failed write started', async () => {
    const read = Promise.withResolvers<void>();
    void trackSessionWork(1, async () => {
      await tick();
      void trackSessionWork(1, () => read.promise);
    });
    const own = settledFlag(1);
    await tick();
    await tick();
    expect(own.flag.settled).toBe(false);
    read.resolve();
    await own.wait;
  });
});
