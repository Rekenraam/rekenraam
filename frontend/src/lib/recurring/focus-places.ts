// Keyboard focus on a page whose buttons act on their own row
// (https://github.com/Rekenraam/rekenraam/issues/311). An action
// disables the pressed button while it runs, which drops focus on <body>, and
// often removes the button's row. ModalDialog can only return focus to a
// button that is still there and enabled.

const row = 'article, li';

/**
 * Where focus may go once the control that has it now is disabled or removed,
 * best first: that control, its row, the rows after it, the rows before it,
 * then the same for the row around that one. Empty when nothing has focus (a
 * browser that does not focus a clicked button): then there is none to return.
 */
export function focusPlaces(): Element[] {
  const pressed = document.activeElement;
  if (!pressed || pressed === document.body) return [];
  const places = [pressed];
  for (let current = pressed.closest(row); current?.parentElement; current = current.parentElement.closest(row)) {
    const rows = [...current.parentElement.children];
    const at = rows.indexOf(current);
    places.push(current, ...rows.slice(at + 1), ...rows.slice(0, at).reverse());
  }
  return places;
}

/** Focuses the first place that still has an enabled button, unless focus is somewhere already. */
export function recoverFocus(places: Element[], fallback: () => HTMLElement | null | undefined) {
  if (!places.length || (document.activeElement && document.activeElement !== document.body)) return;
  for (const place of places) {
    if (!place.isConnected) continue;
    const button = place.matches('button') ? place : place.querySelector('button:enabled');
    if (button instanceof HTMLButtonElement && !button.disabled) { button.focus(); return; }
  }
  fallback()?.focus();
}
