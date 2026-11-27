import { defineConfig, devices } from '@playwright/test';

// Services and dedicated agency databases are provisioned externally.
export default defineConfig({
  testDir: './e2e', testMatch: '**/fullstack.spec.ts',
  outputDir: './test-results/fullstack',
  fullyParallel: false, workers: 1, retries: 0, timeout: 120_000,
  expect: { timeout: 10_000 }, reporter: [['list']],
  use: {
    baseURL: process.env.CAX_FULLSTACK_URL ?? 'http://cax.localhost:8080',
    channel: process.env.PLAYWRIGHT_CHANNEL, trace: 'off', screenshot: 'off', video: 'off',
  },
  projects: [{ name: 'local-fullstack-chrome', use: { ...devices['Desktop Chrome'] } }],
});
