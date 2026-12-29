import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { describe, expect, it } from 'vitest';

const faces = (css: string) => (css.match(/@font-face\s*\{[^}]*\}/g) ?? [])
  .map((face) => face.replaceAll('@fontsource-variable/inter/files/', './files/'));

const ours = faces(readFileSync(new URL('../inter-font.css', import.meta.url), 'utf8'));
const shipped = faces(readFileSync(createRequire(import.meta.url).resolve('@fontsource-variable/inter/index.css'), 'utf8'));

describe('Inter font faces', () => {
  it('are the installed package\'s, except the large symbols file', () => {
    expect(shipped.filter((face) => face.includes('inter-extra-'))).toHaveLength(1);
    expect(ours).toEqual(shipped.filter((face) => !face.includes('inter-extra-')));
  });
});
