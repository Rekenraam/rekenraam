/**
 * Scrolls `list` (and nothing around it) just enough to show all of
 * `option`, so a listbox's active option is never out of sight.
 */
export function keepInView(list: HTMLElement, option: HTMLElement): void {
  const outer = list.getBoundingClientRect();
  const inner = option.getBoundingClientRect();
  if (inner.top < outer.top) list.scrollTop -= outer.top - inner.top;
  else if (inner.bottom > outer.bottom) list.scrollTop += Math.min(inner.bottom - outer.bottom, inner.top - outer.top);
}
