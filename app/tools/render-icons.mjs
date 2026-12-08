// Renders the SVG sources in assets/src to PNG with headless Chromium.
// Usage: node tools/render-icons.mjs   (from the app folder)
import { execSync } from 'node:child_process';
import { createRequire } from 'node:module';
import fs from 'node:fs';
import path from 'node:path';

const require = createRequire(import.meta.url);
let playwright;
try { playwright = require('playwright'); }
catch { playwright = require(path.join(execSync('npm root -g').toString().trim(), 'playwright')); }

const src = 'assets/src';
const out = 'assets/png';
fs.mkdirSync(out, { recursive: true });
const jobs = [
  ['logo.svg', [16, 32, 48, 64, 128, 180, 192, 256, 512, 1024]],
  ['tray-idle.svg', [22, 44]],
  ['tray-awake.svg', [22, 44]],
  ['tray-idle-color.svg', [16, 20, 24, 32, 48, 64]],
  ['tray-awake-color.svg', [16, 20, 24, 32, 48, 64]],
];
const browser = await playwright.chromium.launch({ executablePath: process.env.CHROME_PATH || undefined });
const page = await browser.newPage();
for (const [file, sizes] of jobs) {
  const svg = fs.readFileSync(path.join(src, file), 'utf8');
  for (const s of sizes) {
    await page.setViewportSize({ width: s, height: s });
    await page.setContent(`<html><body style="margin:0;background:transparent">${svg.replace(/width="\d+" height="\d+"/, `width="${s}" height="${s}"`)}</body></html>`);
    await page.screenshot({ path: path.join(out, file.replace('.svg', `-${s}.png`)), omitBackground: true });
  }
}
await browser.close();
console.log('rendered to', out);
