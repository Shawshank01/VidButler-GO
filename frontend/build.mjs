import { mkdir, copyFile } from 'node:fs/promises';
import { buildScripts } from './bundles.mjs';

await mkdir('dist', { recursive: true });
for (const name of ['index.html', 'styles.css']) {
    await copyFile('src/' + name, 'dist/' + name);
}

await buildScripts();
