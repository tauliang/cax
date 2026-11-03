import { defineConfig } from 'vitest/config';
export default defineConfig({ build: { outDir: process.env.CAX_BUILD_OUT_DIR || 'dist', emptyOutDir: true }, test: { environment: 'jsdom', coverage: { provider:'v8', reporter:['text','json-summary'], thresholds:{statements:85,branches:85,functions:85,lines:85} } } });
