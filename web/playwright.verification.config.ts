import {defineConfig,devices} from '@playwright/test';
export default defineConfig({
 testDir:'./e2e',testMatch:'verification.spec.ts',fullyParallel:true,timeout:30000,
 reporter:[['list']],use:{baseURL:'http://127.0.0.1:34773',channel:process.env.PLAYWRIGHT_CHANNEL,trace:'off',screenshot:'off',video:'off'},
 projects:[{name:'desktop-chromium',use:{...devices['Desktop Chrome']}},{name:'mobile-chromium',use:{browserName:'chromium',viewport:{width:390,height:844}}}],
 webServer:{command:'npm run dev -- --port 34773 --strictPort',url:'http://127.0.0.1:34773',reuseExistingServer:false},
});
