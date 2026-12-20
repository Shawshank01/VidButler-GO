import { mkdir, copyFile } from 'node:fs/promises';
import { build } from 'vite';

await mkdir('dist', { recursive: true });
for (const name of ['index.html', 'styles.css']) {
    await copyFile('src/' + name, 'dist/' + name);
}

// Keep separate scripts so Wails and standalone file previews use the same load order.
const bundles = {
    'bridge.ts': 'VidButlerBindings',
    'log-classification.cts': 'VidButlerLogClassification',
    'i18n/catalog.cts': 'VidButlerCatalog',
    'ui-language.ts': 'VidButlerLanguage',
    'renderer.ts': 'VidButlerClassic',
    'markdown.ts': 'VidButlerMarkdown',
    'ai-ui.ts': 'VidButlerAI'
};
for (const [entry, name] of Object.entries(bundles)) {
    await build({
        configFile: false,
        publicDir: false,
        build: {
            emptyOutDir: false,
            lib: {
                name,
                entry: 'src/' + entry,
                formats: ['iife'],
                fileName: () => entry.replace(/\.c?ts$/, '.js')
            }
        }
    });
}
