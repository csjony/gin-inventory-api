// Drives the web app and saves the screenshots.
// Usage: node shots.mjs <app-url> <out-dir>
import { chromium } from 'playwright';

const [base, out] = process.argv.slice(2);
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1280, height: 960 }, deviceScaleFactor: 2 });
const errors = [];
page.on('pageerror', (e) => errors.push(e.message));

await page.goto(base);
await page.locator('#products tbody tr').nth(7).waitFor();
await page.locator('#orders tbody tr').first().waitFor();
await page.screenshot({ path: `${out}/shop.png` });

// Ask for more than is left: refused with what is available, nothing taken.
await page.locator('#o-product').selectOption({ index: 5 });
await page.getByLabel('Quantity').fill('8');
await page.getByRole('button', { name: 'Place order' }).click();
await page.locator('#o-result.bad').waitFor();
await page.screenshot({ path: `${out}/not-enough.png` });

await page.getByRole('button', { name: 'Run the rush' }).click();
await page.locator('#rush-result.ok').waitFor();
await page.screenshot({ path: `${out}/rush.png`, fullPage: true });

await browser.close();
if (errors.length) {
  console.error(errors.join('\n'));
  process.exit(1);
}
