import { mkdir, readFile, writeFile, copyFile } from 'node:fs/promises';
import ts from 'typescript';

await mkdir('dist/i18n', { recursive: true });
for (const name of ['index.html', 'styles.css']) {
    await copyFile('src/' + name, 'dist/' + name);
}
for (const name of ['renderer', 'ai-ui', 'markdown', 'shared-context', 'ui-language', 'log-classification', 'i18n/catalog']) {
    const shared = name === 'log-classification' || name === 'i18n/catalog';
    const fileName = name + (shared ? '.cts' : '.ts');
    const source = await readFile('src/' + fileName, 'utf8');
    const { outputText } = ts.transpileModule(source, {
        fileName, compilerOptions: { module: ts.ModuleKind.Preserve, target: ts.ScriptTarget.ES2023 }
    });
    await writeFile('dist/' + name + '.js', outputText);
}

// Bundle the generated interface bindings and runtime ahead of the classic renderer scripts.
const { build } = await import('vite');
await build({ configFile:false, publicDir:false, build:{
    emptyOutDir:false, lib:{entry:'src/bridge.ts',name:'VidButlerBindings',formats:['iife'],fileName:()=>'bridge.js'}
} });
