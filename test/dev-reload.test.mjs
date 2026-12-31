import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import { runInNewContext } from 'node:vm';

const script = await readFile(new URL('../frontend/dev-reload.js', import.meta.url), 'utf8');

test('CSS updates in place and page reload waits for Classic and AI work', async () => {
    const classic = Promise.withResolvers();
    const chat = Promise.withResolvers();
    const window = {
        runCommand: () => classic.promise,
        vidButler: { ai: { send: () => chat.promise } }
    };
    const stylesheet = { href: 'styles.css' };
    const version = { page: 1, style: 1 };
    let poll;
    let reloads = 0;
    runInNewContext(script, {
        window,
        document: {
            currentScript: { dataset: { page: '1', style: '1' } },
            querySelector: () => stylesheet
        },
        fetch: async () => ({ json: async () => version }),
        location: { reload() { reloads++; } },
        setTimeout(callback) { poll = callback; }
    });
    version.style++;
    await poll();
    assert.equal(stylesheet.href, '/styles.css?v=2');
    assert.equal(reloads, 0);

    const download = window.runCommand();
    const turn = window.vidButler.ai.send();
    version.page++;
    await poll();
    assert.equal(reloads, 0);
    classic.resolve('saved');
    assert.equal(await download, 'saved');
    await poll();
    assert.equal(reloads, 0);
    chat.reject(new Error('cancelled'));
    await assert.rejects(turn, /cancelled/);
    await poll();
    assert.equal(reloads, 1);
});
