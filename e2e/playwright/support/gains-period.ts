import { readFileSync } from 'node:fs';
import { expect, type Page } from '@playwright/test';
import { observePageRequests, waitForPageReady } from './page-readiness';

/**
 * Makes the open Gains page cover everything from `from` (`YYYY-MM-DD`) on.
 *
 * The page opens on the owner's current calendar year, so a fixture dated some
 * days before today is missing from it during the first weeks of January
 * (#402). A spec that reads its own past-dated sale, receipt or income there
 * calls this after every visit: the chosen period is page state and is gone
 * once the page is left.
 *
 * Both period controls are set, in whatever language the page is shown: the one
 * over realized gains and return-of-capital results, and the period
 * statement's. It returns when the figures for that period are on screen, so a
 * check that something is absent cannot pass on the default period's result or
 * while the figures are still loading.
 */
export async function showGainsFrom(page: Page, from: string): Promise<void> {
  const locale = await page.locator('html').getAttribute('lang');
  const catalog = (name: string) => JSON.parse(
    readFileSync(new URL(`../../../frontend/messages/${name}/${locale}.json`, import.meta.url), 'utf8')
  ) as Record<string, string>;
  const messages = { ...catalog('settings'), ...catalog('valuation') };
  observePageRequests(page);

  const realized = page.locator('section').filter({
    has: page.getByRole('heading', { name: messages.investments_gains_realized_title, exact: true })
  });
  await realized.getByLabel(messages.investments_gains_from, { exact: true }).fill(from);
  await realized.getByRole('button', { name: messages.investments_gains_filter_apply, exact: true }).click();

  const statement = page.getByTestId('gains-statement').first();
  await statement.getByLabel(messages.valuation_statement_from, { exact: true }).fill(from);
  await statement.getByRole('button', { name: messages.valuation_statement_apply, exact: true }).click();

  // Choosing the period the page already shows starts no request, and the first
  // ones may have started before this helper was watching; only the loading
  // messages tell that those are still running.
  for (const loading of [messages.investments_gains_loading, messages.valuation_statement_loading]) {
    await expect(page.getByText(loading, { exact: true })).toHaveCount(0, { timeout: 10_000 });
  }
  await waitForPageReady(page);
}
