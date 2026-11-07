import { readdir, readFile, writeFile } from 'node:fs/promises';
import { resolve, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { gzipSync } from 'node:zlib';

const assets = join(process.env.CAX_BUILD_OUT_DIR ? resolve(process.env.CAX_BUILD_OUT_DIR) : fileURLToPath(new URL('../dist/', import.meta.url)), 'assets');

// Precompute deterministic gzip variants once, rather than spending request CPU.
for (const entry of await readdir(assets, { withFileTypes: true })) {
  if (entry.isFile() && /\.(js|css)$/.test(entry.name)) {
    const path = join(assets, entry.name);
    await writeFile(path + '.gz', gzipSync(await readFile(path), { level: 9 }));
  }
}
