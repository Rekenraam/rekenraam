/**
 * Colours of a control that turns from dark-on-light to light-on-dark text when
 * it is selected (bug classes 16 and 55). Class names cannot show a hover fill
 * that wins over the selected one, or a fade, so both checks read what renders.
 */

import { expect, type Locator, type Page } from '@playwright/test';
import { expectNoAccessibilityViolations } from './a11y';
import { MINIMUM_TEXT_CONTRAST } from './rendered-contrast';

/** The attribute that tells assistive technology the control is selected. */
type SelectedState = { attribute: string; value: string };
const PRESSED: SelectedState = { attribute: 'aria-pressed', value: 'true' };
export const CURRENT_PAGE: SelectedState = { attribute: 'aria-current', value: 'page' };

/** WCAG contrast of the element's computed text colour on its computed background. */
async function computedContrast(button: Locator) {
  return button.evaluate((node) => {
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 1;
    const context = canvas.getContext('2d', { willReadFrequently: true })!;
    // The canvas resolves oklch() and friends to sRGB, as the screen shows it.
    const rgba = (color: string) => {
      context.clearRect(0, 0, 1, 1);
      context.fillStyle = color;
      context.fillRect(0, 0, 1, 1);
      return Array.from(context.getImageData(0, 0, 1, 1).data);
    };
    const luminance = ([r, g, b]: number[]) => {
      const [lr, lg, lb] = [r, g, b].map((channel) => {
        const c = channel / 255;
        return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
      });
      return 0.2126 * lr + 0.7152 * lg + 0.0722 * lb;
    };
    const style = getComputedStyle(node);
    const text = rgba(style.color);
    const background = rgba(style.backgroundColor);
    const [high, low] = [luminance(text), luminance(background)].sort((a, b) => b - a);
    return {
      ratio: (high + 0.05) / (low + 0.05),
      text: style.color,
      background: style.backgroundColor,
      // A translucent fill would blend with what is under it; the measurement
      // above is only exact for an opaque one.
      opaqueBackground: background[3] === 255
    };
  });
}

/** Selects `button` with a click and checks its text while the pointer stays on it. */
export async function expectReadableWhileHovered(page: Page, button: Locator, label: string, selected: SelectedState = PRESSED) {
  await button.click();
  await expect(button).toHaveAttribute(selected.attribute, selected.value);
  // The pointer is still over the button after the click; hover it again so
  // the state does not depend on how the click left the mouse.
  await button.hover();
  expect(await button.evaluate((node) => node.matches(':hover')), `${label} is hovered`).toBe(true);
  await expect
    .poll(async () => {
      const contrast = await computedContrast(button);
      expect(contrast.opaqueBackground, `${label} background ${contrast.background}`).toBe(true);
      return contrast.ratio;
    }, { message: `${label}: selected text contrast while hovered` })
    .toBeGreaterThanOrEqual(MINIMUM_TEXT_CONTRAST);
  await expectNoAccessibilityViolations(page, `${label} (hovered)`);
  expect(await button.evaluate((node) => node.matches(':hover')), `${label} still hovered after axe`).toBe(true);
}

/** Selects `button` and checks that its first frame already has its final text and fill colours. */
export async function expectFinalColoursAtOnce(button: Locator, label: string, selected: SelectedState = PRESSED) {
  await expect(button).toBeVisible();
  await expect(button).not.toHaveAttribute(selected.attribute, selected.value);
  const colours = await button.evaluate((node, { attribute, value }) => new Promise<{ before: string; first: string; settled: string }>((resolve) => {
    const read = () => { const style = getComputedStyle(node); return `${style.color} on ${style.backgroundColor}`; };
    const before = read();
    new MutationObserver((_, observer) => {
      if (node.getAttribute(attribute) !== value) return;
      observer.disconnect();
      requestAnimationFrame(() => {
        const first = read();
        setTimeout(() => resolve({ before, first, settled: read() }), 400);
      });
    }).observe(node, { attributes: true, attributeFilter: [attribute] });
    (node as HTMLElement).click();
  }), selected);
  expect(colours.settled, `${label} changes colour when selected`).not.toBe(colours.before);
  expect(colours.first, `${label}: colours in the first frame`).toBe(colours.settled);
}
