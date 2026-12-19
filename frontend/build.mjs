import { mkdir, readFile, writeFile, copyFile } from 'node:fs/promises';
import ts from 'typescript';

await mkdir('dist/i18n', { recursive: true });
for (const name of ['index.html', 'styles.css']) {
    await copyFile('src/' + name, 'dist/' + name);
}
for (const name of ['markdown', 'ui-language', 'log-classification', 'i18n/catalog']) {
    const shared = name === 'log-classification' || name === 'i18n/catalog';
    const fileName = name + (shared ? '.cts' : '.ts');
    const source = await readFile('src/' + fileName, 'utf8');
    const { outputText } = ts.transpileModule(source, {
        fileName, compilerOptions: { module: ts.ModuleKind.Preserve, target: ts.ScriptTarget.ES2023 }
    });
    await writeFile('dist/' + name + '.js', outputText);
}

// Keep separate scripts so Wails and standalone file previews use the same load order.
const { build } = await import('vite');
const bundles = { bridge: 'VidButlerBindings', renderer: 'VidButlerClassic', 'ai-ui': 'VidButlerAI' };
for (const [entry, name] of Object.entries(bundles)) {
    await build({
        configFile: false,
        publicDir: false,
        build: {
            emptyOutDir: false,
            lib: {
                name,
                entry: 'src/' + entry + '.ts',
                formats: ['iife'],
                fileName: () => entry + '.js'
            }
        }
    });
}
