import { createSubscriber, SvelteMap } from 'svelte/reactivity';
import { APIClientError } from '#lib/api/client.ts';
import { TranslatedFormError } from '#lib/form-errors.ts';
import { m } from '#lib/paraglide/messages.js';

/**
 * How long a save without an answer may be repeated. The server forgets a key
 * seven days after its write (`RequestKeyRetention`), and a repeat after that
 * is a second record. A day is kept in hand.
 */
const repeatableForMs = 6 * 24 * 60 * 60 * 1000;

/** How often an open form looks again whether its unanswered save expired. */
const expiryCheckMs = 60 * 1000;

/** Nothing was sent: the key's unanswered save is too old to repeat safely. */
export class RequestKeyExpiredError extends TranslatedFormError {
  constructor() {
    super(m.request_key_expired());
  }
}

/**
 * A create's request key (#660). One entry keeps one key for every retry, so
 * a save whose response was lost and is clicked again returns the first
 * result instead of recording the entry twice. The key is replaced only once
 * the entry is saved, so a deliberate second entry with the same content is a
 * second record.
 *
 * A retry must also repeat the request byte for byte, or the server refuses
 * it as a different one. A form rebuilds its body on every Save and may build
 * it differently the second time: without the checkpoint override the owner
 * confirmed, or with a payee the lost save created. So the key keeps each
 * save whose outcome is unknown (no answer, or a server failure), identified
 * by the owner's entry rather than the body, and while the entry matches one
 * of them it sends that save again instead of the rebuilt one. Under one key
 * at most one of them committed, and none is forgotten until its own outcome
 * is known or the entry is saved: an edited save that also fails leaves the
 * original confirmed save to replay when the owner restores the entry. A save
 * the server reports as committed without a stored result yet
 * (IDEMPOTENCY_KEY_RESULT_UNAVAILABLE) is kept too: its result is stored
 * moments later, and only the same bytes under the same key can replay it.
 *
 * Inside a New transaction entry the key lives with the activity's working
 * copy (`useRequestKey`), so closing and reopening an activity keeps it.
 *
 * A save in flight has an unknown outcome too: a form reopened meanwhile sees
 * it. An answer counts only for the key it was sent under. One arriving after
 * another attempt was saved, or after `restart`, belongs to a finished entry
 * and changes nothing.
 *
 * The server keeps a key for a limited time. Once an unanswered save is older
 * than that, nothing more is sent under its key, changed entry or not: the
 * owner checks whether it was recorded, and `restart` begins a new entry.
 */
export class RequestKey {
  #value = newRequestKey();
  readonly #unresolved = new SvelteMap<string, UnresolvedSave>();

  /** Copies of the entries whose save is in flight or unanswered, oldest first. Reactive. */
  unresolvedEntries(): unknown[] {
    return [...this.#unresolved.keys()].map((identity) => JSON.parse(identity) as unknown);
  }

  #expiryChanged: (() => void) | undefined;
  /** Time alone expires a save, so whatever shows `expired` looks again. */
  readonly #watchExpiry = createSubscriber((update) => {
    this.#expiryChanged = update;
    const timer = setInterval(update, expiryCheckMs);
    return () => {
      this.#expiryChanged = undefined;
      clearInterval(timer);
    };
  });

  get value(): string {
    return this.#value;
  }

  /** Whether a save of exactly this entry is in flight or has an unknown outcome. Reactive. */
  isUnresolved(entry: unknown): boolean {
    return this.#unresolved.has(entryIdentity(entry));
  }

  /** An unanswered save is too old for the server to recognise its repeat. Reactive, as time passes too. */
  get expired(): boolean {
    this.#watchExpiry();
    return [...this.#unresolved.values()].some(({ sent }) =>
      // The wall clock can be set back; the monotonic one can stop in sleep.
      Math.max(Date.now() - sent.wall, performance.now() - sent.monotonic) >= repeatableForMs);
  }

  /** Forgets the unanswered saves, whose outcome is now known: a new entry begins. */
  restart(): void {
    this.#unresolved.clear();
    this.#value = newRequestKey();
  }

  /**
   * Saves the entry with this key: an earlier save of the same entry whose
   * outcome is unknown is sent again as it was, otherwise `save`. Success
   * starts a new entry. A refusal with a code settles only this entry's save:
   * it wrote nothing, and the other unresolved saves keep theirs. A committed
   * save whose result is not available yet stays unresolved. The key is
   * kept, including on IDEMPOTENCY_KEY_REUSED: the owner changed an entry
   * whose earlier save was recorded, and is told so rather than handed a key
   * that would record it twice.
   *
   * `onRecorded` runs when this answer is the one that ended the entry. It
   * does not run for a success that arrives after another attempt did.
   */
  async send<T>(entry: unknown, save: (requestKey: string) => Promise<T>, onRecorded?: () => void): Promise<T> {
    const identity = entryIdentity(entry);
    return this.#settle(identity, (this.#unresolved.get(identity)?.attempt as ((requestKey: string) => Promise<T>) | undefined) ?? save, onRecorded);
  }

  /**
   * Sends the unresolved save of exactly this entry again, for a form that
   * cannot rebuild it: its preview is gone, or the lost save already moved
   * what it is built from. Only while `isUnresolved(entry)`.
   */
  async resend(entry: unknown, onRecorded?: () => void): Promise<void> {
    const identity = entryIdentity(entry);
    const attempt = this.#unresolved.get(identity)?.attempt;
    if (!attempt) throw new Error('no unresolved save of this entry');
    await this.#settle(identity, attempt, onRecorded);
  }

  async #settle<T>(identity: string, attempt: (requestKey: string) => Promise<T>, onRecorded?: () => void): Promise<T> {
    if (this.expired) {
      this.#expiryChanged?.();
      throw new RequestKeyExpiredError();
    }
    const key = this.#value;
    // Any attempt may be the one that committed, so the first one's time counts.
    const save: UnresolvedSave = this.#unresolved.get(identity)
      ?? { attempt, sent: { wall: Date.now(), monotonic: performance.now() }, inFlight: 0, unanswered: false };
    save.inFlight += 1;
    this.#unresolved.set(identity, save);
    try {
      const result = await attempt(key);
      if (key === this.#value) {
        this.restart();
        onRecorded?.();
      }
      return result;
    } catch (error) {
      save.inFlight -= 1;
      if (key === this.#value) {
        if (saveOutcomeUnknown(error) || resultNotYetStored(error)) save.unanswered = true;
        else if (!refusedBeforeKey(error)) save.unanswered = false;
        if (save.unanswered || save.inFlight > 0) this.#unresolved.set(identity, save);
        else this.#unresolved.delete(identity);
      }
      throw error;
    }
  }
}

type UnresolvedSave = {
  attempt: (requestKey: string) => Promise<unknown>;
  /** When its first attempt was sent. */
  sent: { wall: number; monotonic: number };
  /** Attempts still waiting for an answer. */
  inFlight: number;
  /** An attempt ended without one, and nothing has settled it since. */
  unanswered: boolean;
};

/**
 * A save whose outcome is unknown: no answer arrived, or the server failed
 * after it may have committed. A refusal with a code is known: nothing was
 * written.
 */
export function saveOutcomeUnknown(error: unknown): boolean {
  if (!(error instanceof APIClientError)) return true;
  return error.status === 0 || error.status >= 500;
}

/**
 * The key's write committed but its response is not stored yet: the request
 * that committed it is still finishing, or storing failed. Sending the same
 * bytes again replays the result once it is stored; any other body is refused
 * as IDEMPOTENCY_KEY_REUSED.
 */
function resultNotYetStored(error: unknown): boolean {
  return error instanceof APIClientError && error.code === 'IDEMPOTENCY_KEY_RESULT_UNAVAILABLE';
}

/**
 * Refused before the server looked at the key (signed out, a stale CSRF token,
 * throttled): it says nothing about an earlier attempt of the same save.
 */
function refusedBeforeKey(error: unknown): boolean {
  return error instanceof APIClientError && [401, 403, 429].includes(error.status);
}

function entryIdentity(entry: unknown): string {
  return JSON.stringify(entry) ?? '';
}

/**
 * 128 random bits as hex. crypto.getRandomValues works on plain HTTP too;
 * crypto.randomUUID needs a secure context, and a self-hosted install may be
 * reached over HTTP on a home network.
 */
export function newRequestKey(): string {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('');
}
