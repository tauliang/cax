import { readdir, readFile, writeFile } from 'node:fs/promises';
import { gzipSync } from 'node:zlib';

// Precompute deterministic gzip variants once, rather than spending request CPU.
for (const entry of await readdir(new URL('../dist/assets/', import.meta.url), { withFileTypes: true })) {
  if (entry.isFile() && /\.(js|css)$/.test(entry.name)) {
    const path = new URL('../dist/assets/' + entry.name, import.meta.url);
    await writeFile(new URL(path.href + '.gz'), gzipSync(await readFile(path), { level: 9 }));
  }
}
