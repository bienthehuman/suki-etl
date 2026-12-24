// Opens the dashboard in Chromium and prints how many movements its chart shows
// each time that changes, as "time in ms,count". `pipeline:measure` runs it.
// It stops when its input closes.
import { chromium } from 'playwright';

const [url, email, password] = process.argv.slice(2);

const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH || undefined });
process.stdin.resume();
process.stdin.on('end', () => void browser.close().then(() => process.exit(0)));

const page = await browser.newPage();
page.on('pageerror', (error) => console.error(error.message));
await page.exposeFunction('report', (at, count) => console.log(`${at},${count}`));

await page.goto(`${url}/login`);
await page.fill('[name=email]', email);
await page.fill('[name=password]', password);
await page.click('button');
await page.waitForURL('**/dashboard');

await page.evaluate(() => {
    // The table under the chart is always on the page and holds the same numbers.
    const table = document.querySelector('details table');
    let last = -1;
    const read = () => {
        let count = 0;
        for (const cell of table.querySelectorAll('tbody td:not(:first-child)')) {
            count += Number(cell.textContent.replaceAll(',', ''));
        }
        if (count !== last) {
            last = count;
            // Wait for the frame that puts the change on screen...
            requestAnimationFrame(() => setTimeout(() => window.report(Date.now(), count)));
        }
    };
    new MutationObserver(read).observe(table, { subtree: true, childList: true, characterData: true });
    read();
});
