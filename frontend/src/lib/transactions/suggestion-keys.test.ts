import { describe, expect, it } from 'vitest';
import { suggestionKey } from './suggestion-keys.ts';

describe('suggestionKey', () => {
  it('opens on the first or last option and wraps while moving', () => {
    expect(suggestionKey('ArrowDown', false, 3, -1)).toEqual({ kind: 'move', active: 0 });
    expect(suggestionKey('ArrowUp', false, 3, -1)).toEqual({ kind: 'move', active: 2 });
    expect(suggestionKey('ArrowDown', true, 3, 2)).toEqual({ kind: 'move', active: 0 });
    expect(suggestionKey('ArrowUp', true, 3, 0)).toEqual({ kind: 'move', active: 2 });
    // A list that shrank under the active option starts again.
    expect(suggestionKey('ArrowDown', true, 2, 5)).toEqual({ kind: 'move', active: 0 });
  });

  it('chooses only an active option, so Enter otherwise submits the form', () => {
    expect(suggestionKey('Enter', true, 3, 1)).toEqual({ kind: 'choose', index: 1 });
    expect(suggestionKey('Enter', true, 3, -1)).toEqual({ kind: 'none' });
    expect(suggestionKey('Enter', false, 3, 1)).toEqual({ kind: 'none' });
  });

  it('keeps Enter from submitting when a refresh removed the highlighted option', () => {
    expect(suggestionKey('Enter', true, 2, -1, { lost: true })).toEqual({ kind: 'clear' });
    expect(suggestionKey('Enter', true, 0, -1, { lost: true })).toEqual({ kind: 'clear' });
    // A closed list has nothing highlighted to lose.
    expect(suggestionKey('Enter', false, 2, -1, { lost: true })).toEqual({ kind: 'none' });
    expect(suggestionKey('ArrowDown', true, 2, -1, { lost: true })).toEqual({ kind: 'move', active: 0 });
  });

  it('ignores a held Enter, so choosing or clearing never runs on into a submit', () => {
    for (const [open, active, lost] of [[true, 1, false], [true, -1, true], [true, -1, false], [false, -1, false]] as const) {
      expect(suggestionKey('Enter', open, 3, active, { lost, repeat: true }), `${open} ${active} ${lost}`).toEqual({ kind: 'ignore' });
    }
    // Held arrows keep moving.
    expect(suggestionKey('ArrowDown', true, 3, 0, { repeat: true })).toEqual({ kind: 'move', active: 1 });
  });

  it('closes an open list on Escape and leaves Escape to the dialog otherwise', () => {
    expect(suggestionKey('Escape', true, 3, -1)).toEqual({ kind: 'close' });
    expect(suggestionKey('Escape', false, 3, -1)).toEqual({ kind: 'none' });
    expect(suggestionKey('Escape', true, 0, -1)).toEqual({ kind: 'none' });
    expect(suggestionKey('ArrowDown', true, 0, -1)).toEqual({ kind: 'none' });
  });
});
