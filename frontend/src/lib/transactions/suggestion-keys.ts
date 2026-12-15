/**
 * Keyboard for the editor's suggestion lists (payee, category): the combobox
 * pattern search already follows (#457). Options are never Tab stops — a list
 * that closes on blur would drop focus out of a dialog (#477) — so arrows
 * move an active option, Enter chooses it and Escape closes the list without
 * dismissing the dialog or panel around the editor.
 *
 * A list can refresh while it is open. When the highlighted option left it
 * (lost), Enter only clears the highlight: the owner meant to pick an option,
 * not to submit the form without one (#182 review). A held Enter repeats its
 * keydown, so a repeat does nothing: one press must not choose an option, or
 * clear a lost one, and then submit the form (#182 review, round 3).
 */
export type SuggestionKeyResult =
  | { kind: 'move'; active: number }
  | { kind: 'choose'; index: number }
  | { kind: 'close' }
  | { kind: 'clear' }
  | { kind: 'ignore' }
  | { kind: 'none' };

export interface SuggestionKeyState {
  /** The highlighted option is no longer in the list. */
  lost?: boolean;
  /** The keydown is an auto-repeat of a key held down. */
  repeat?: boolean;
}

export function suggestionKey(
  key: string, open: boolean, count: number, active: number, { lost = false, repeat = false }: SuggestionKeyState = {}
): SuggestionKeyResult {
  if (key === 'Enter' && repeat) return { kind: 'ignore' };
  if ((key === 'ArrowDown' || key === 'ArrowUp') && count > 0) {
    const step = key === 'ArrowDown' ? 1 : -1;
    if (!open || active < 0 || active >= count) return { kind: 'move', active: step > 0 ? 0 : count - 1 };
    return { kind: 'move', active: (active + step + count) % count };
  }
  if (key === 'Enter' && open && active >= 0 && active < count) return { kind: 'choose', index: active };
  if (key === 'Enter' && open && lost) return { kind: 'clear' };
  if (key === 'Escape' && open && count > 0) return { kind: 'close' };
  return { kind: 'none' };
}
