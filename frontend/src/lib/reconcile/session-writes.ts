/**
 * The work still in flight for each reconciliation session: a selection save,
 * Finish or Discard, and the status read after a failed one. It is kept
 * outside the session view and the page, because leaving either does not stop
 * the request: a session resumed meanwhile would show the selection from
 * before the write with Finish enabled, or have a later edit overwritten.
 */
const inFlight = new Map<number, Set<Promise<unknown>>>();

/** Runs `work`, including its cache updates, as part of the session's in-flight work. */
export function trackSessionWork<T>(sessionID: number, work: () => Promise<T>): Promise<T> {
  const running = work();
  const session = inFlight.get(sessionID) ?? new Set();
  inFlight.set(sessionID, session.add(running));
  const done = () => {
    session.delete(running);
    if (session.size === 0 && inFlight.get(sessionID) === session) inFlight.delete(sessionID);
  };
  running.then(done, done);
  return running;
}

/** Resolves once nothing is in flight for the session, including work that earlier work started. */
export async function sessionWorkSettled(sessionID: number): Promise<void> {
  for (let session = inFlight.get(sessionID); session !== undefined; session = inFlight.get(sessionID)) {
    await Promise.allSettled(session);
  }
}
