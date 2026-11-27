import { defineConfig, devices } from '@playwright/test';

// Explicitly opt-in: this suite visits the real Login.gov sandbox but never
// enters credentials, automates MFA, or saves authentication artifacts.
export default defineConfig({
  testDir: './e2e', testMatch: ['**/logingov-sandbox.spec.ts', '**/logingov-live-boundaries.spec.ts'],
  outputDir: './test-results/logingov-sandbox',
  fullyParallel: false, workers: 1, retries: 0, timeout: 45_000,
  expect: { timeout: 10_000 }, reporter: [['list']],
  use: {
    baseURL: process.env.CAX_FULLSTACK_URL ?? 'http://cax.localhost:18080',
    channel: process.env.PLAYWRIGHT_CHANNEL,
    trace: 'off', screenshot: 'off', video: 'off',
  },
  projects: [{ name: 'live-logingov-sandbox', use: { ...devices['Desktop Chrome'] } }],
});
