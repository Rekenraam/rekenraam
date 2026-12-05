import { describe, expect, it } from 'vitest';
import { keepInView } from './keep-in-view.ts';

// A list showing 100–300px of its content, scrolled by `scrollTop`.
function box(top: number, bottom: number) {
  return { getBoundingClientRect: () => ({ top, bottom }) } as unknown as HTMLElement;
}
function list(scrollTop: number) {
  return { scrollTop, getBoundingClientRect: () => ({ top: 100, bottom: 300 }) } as unknown as HTMLElement;
}

describe('keepInView ([#19](https://github.com/Rekenraam/rekenraam/issues/19))', () => {
  it('scrolls up to an option above the view, such as the first after an edit', () => {
    const scrolled = list(400);
    keepInView(scrolled, box(-300, -256));
    expect(scrolled.scrollTop).toBe(0);
  });

  it('scrolls down just enough to show an option below the view', () => {
    const scrolled = list(0);
    keepInView(scrolled, box(280, 324));
    expect(scrolled.scrollTop).toBe(24);
  });

  it('leaves a visible option, and shows the top of one taller than the view', () => {
    const still = list(50);
    keepInView(still, box(150, 194));
    expect(still.scrollTop).toBe(50);
    const tall = list(0);
    keepInView(tall, box(120, 420));
    expect(tall.scrollTop).toBe(20);
  });
});
