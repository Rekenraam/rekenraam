// Keyboard focus on a page whose buttons act on their own row
// (https://github.com/Rekenraam/rekenraam/issues/311). An action
// disables the pressed button while it runs, which drops focus on <body>, and
// often removes the button's row. ModalDialog can only return focus to a
// button that is still there and enabled.

const row = 'article, li';

export type FocusPlaces = {
  places: Element[];
  /** The keyboard put focus there, so its user needs to see where it goes. */
  scroll: boolean;
};

/**
 * Where focus may go once the control that has it now is disabled or removed,
 * best first: that control, its row, the rows after it, the rows before it,
 * then the same for the row around that one. Empty when nothing has focus (a
 * browser that does not focus a clicked button): then there is none to return.
 */
export function focusPlaces(): FocusPlaces {
  const pressed = document.activeElement;
  if (!pressed || pressed === document.body) return { places: [], scroll: false };
  const places = [pressed];
  for (let current = pressed.closest(row); current?.parentElement; current = current.parentElement.closest(row)) {
    const rows = [...current.parentElement.children];
    const at = rows.indexOf(current);
    places.push(current, ...rows.slice(at + 1), ...rows.slice(0, at).reverse());
  }
  return { places, scroll: pressed.matches(':focus-visible') };
}

/** Nothing usable has focus. Not every browser moves it off a button that becomes disabled. */
export function focusLost(): boolean {
  const active = document.activeElement;
  return !active || active === document.body || active.matches(':disabled');
}

/**
 * Focuses the first place that still has an enabled button, unless focus is
 * somewhere already. After a mouse click the page does not scroll there: its
 * user may have scrolled on while the action ran.
 */
export function recoverFocus({ places, scroll }: FocusPlaces, fallback: () => HTMLElement | null | undefined) {
  if (!places.length || !focusLost()) return;
  const options = { preventScroll: !scroll };
  for (const place of places) {
    if (!place.isConnected) continue;
    const button = place.matches('button') ? place : place.querySelector('button:enabled');
    if (button instanceof HTMLButtonElement && !button.disabled) { button.focus(options); return; }
  }
  fallback()?.focus(options);
}
