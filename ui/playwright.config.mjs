import { defineConfig } from '@playwright/test';

export default defineConfig({
  testDir: '.',
  testMatch: 'smoke.spec.mjs',
  outputDir: 'results',
  workers: 1, // The in-memory setup fixtures are reset between tests.
  forbidOnly: true,
  retries: 0,
  timeout: 20_000,
  reporter: [['list'], ['json', { outputFile: process.env.ZIBA_SMOKE_REPORT || 'ui/results/report.json' }]],
  use: {
    browserName: 'chromium',
    launchOptions: { executablePath: process.env.ZIBA_CHROMIUM_EXECUTABLE || undefined },
    screenshot: 'only-on-failure',
    trace: 'retain-on-failure',
  },
  projects: [
    { name: 'desktop', use: { viewport: { width: 1280, height: 900 }, colorScheme: 'light' } },
    { name: 'phone', use: { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true, colorScheme: 'dark' } },
    { name: 'phone-no-js', use: { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true, javaScriptEnabled: false } },
  ],
});
