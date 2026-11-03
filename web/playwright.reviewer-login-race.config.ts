import {defineConfig,devices} from '@playwright/test';
export default defineConfig({testDir:'./e2e',testMatch:'reviewer-login-race.spec.ts',workers:1,retries:0,timeout:30000,reporter:[['list']],use:{channel:process.env.PLAYWRIGHT_CHANNEL,trace:'off',screenshot:'off',video:'off'},projects:[{name:'reviewer-cookie-http',use:{...devices['Desktop Chrome']}}]});
