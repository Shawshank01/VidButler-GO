import { build } from 'vite';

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
export async function buildScripts(dev = false) {
    const scripts = new Map();
    for (const [entry, name] of Object.entries(bundles)) {
        const result = await build({
            logLevel: dev ? 'warn' : 'info',
            configFile: false,
            publicDir: false,
            build: {
                write: !dev,
                minify: dev ? false : undefined,
                emptyOutDir: false,
                lib: {
                    name,
                    entry: 'src/' + entry,
                    formats: ['iife'],
                    fileName: () => entry.replace(/\.c?ts$/, '.js')
                }
            }
        });
        if (dev) {
            for (const { output } of [result].flat()) {
                for (const chunk of output) scripts.set('/' + chunk.fileName, chunk.code);
            }
        }
    }
    return scripts;
}
