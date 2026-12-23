// Walks through Stockroom like a shop manager and saves the screenshots for the demo page.
// Usage: node shots.mjs <app-url> <out-dir>
import { chromium } from 'playwright';

const [base, out] = process.argv.slice(2);
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 });
const errors = [];
page.on('pageerror', (e) => errors.push(e.message));
const shot = (name) => page.screenshot({ path: `${out}/${name}.png` });
const settle = () => page.waitForTimeout(500);
const go = async (hash, ready) => {
  await page.goto(new URL(hash, base).toString());
  await page.locator(ready).first().waitFor();
  await settle();
};

await go('#/', '.kpi');
await shot('overview');

await go('#/stock', 'tr.click');
await shot('stock');
await page.locator('tr.click', { hasText: 'Ethiopia Guji' }).click();
await page.locator('.drawer svg.chart').waitFor();
await settle();
await shot('product');

await go('#/orders', 'tr.click');
await shot('orders');
await page.locator('tr.click').first().click();
await page.getByRole('button', { name: 'Mark packed' }).waitFor();
await settle();
await shot('order');

await go('#/purchasing', 'tr.click');
await shot('purchasing');
await page.locator('tr.click', { hasText: 'Part received' }).click();
await page.getByRole('button', { name: 'Book in what arrived' }).waitFor();
await settle();
await shot('purchase-order');

await go('#/suppliers', '.supplier-card');
await shot('suppliers');

await go('#/lab', '#rush');
await page.getByRole('button', { name: 'Run the rush' }).click();
await page.locator('#rush-result.ok').waitFor();
await page.getByRole('button', { name: 'Send the same order twice' }).click();
await page.locator('#idem-result .code').waitFor();
await settle();
await shot('lab');

await browser.close();
if (errors.length) {
  console.error(errors.join('\n'));
  process.exit(1);
}
