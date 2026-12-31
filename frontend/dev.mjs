import { execFile } from 'node:child_process';
import { watch } from 'node:fs';
import { readFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { parseArgs, promisify } from 'node:util';
import { buildScripts } from './bundles.mjs';

const { values } = parseArgs({ options: { port: { type: 'string', default: '9245' } } });
const reload = await readFile('dev-reload.js', 'utf8');
let assets = new Map();
let page = Date.now();
let style = page;

// Publish each successful build as a unit. A syntax error leaves the previous
// page running, and the next save retries all outstanding changes.
async function rebuild(changes) {
    const next = new Map(assets);
    if (changes.has('scripts')) {
        await promisify(execFile)(process.execPath, ['node_modules/typescript/bin/tsc', '-p', 'tsconfig.json']);
        for (const [path, code] of await buildScripts(true)) next.set(path, code);
    }
    if (changes.has('html')) next.set('/index.html', await readFile('src/index.html', 'utf8'));
    if (changes.has('css')) next.set('/styles.css', await readFile('src/styles.css', 'utf8'));
    if (next.get('/styles.css') !== assets.get('/styles.css')) style++;
    if ([...next].some(([path, value]) => path !== '/styles.css' && value !== assets.get(path))) page++;
    assets = next;
}

let pending = new Set(['scripts', 'html', 'css']);
let timer;
let building = false;
async function flush() {
    if (building) {
        timer = setTimeout(flush, 150);
        return;
    }
    building = true;
    const changes = pending;
    pending = new Set();
    try {
        await rebuild(changes);
    } catch (error) {
        console.error(error.stdout || error);
        for (const change of changes) pending.add(change);
        if (!assets.size) throw error;
    } finally {
        building = false;
    }
}

function changed(_, file) {
    if (file?.endsWith('.css')) pending.add('css');
    else if (file?.endsWith('.html')) pending.add('html');
    else pending.add('scripts');
    clearTimeout(timer);
    timer = setTimeout(flush, 150);
}

await flush();
for (const dir of ['src', 'bindings']) watch(dir, { recursive: true }, changed);

// Only expose built assets on loopback. The reload script uses the same
// origin through Wails' proxy, so the production CSP remains unchanged.
createServer((req, res) => {
    const path = req.url.split('?')[0];
    let body = assets.get(path);
    let type = 'text/javascript';
    if (path === '/' || path === '/index.html') {
        type = 'text/html';
        body = assets.get('/index.html').replace('</body>',
            `<script src="/dev-reload.js" data-page="${page}" data-style="${style}"></script></body>`);
    } else if (path === '/styles.css') {
        type = 'text/css';
    } else if (path === '/dev-reload.js') {
        body = reload;
    } else if (path === '/dev-version') {
        type = 'application/json';
        body = JSON.stringify({ page, style });
    }
    res.writeHead(body === undefined ? 404 : 200, {
        'Content-Type': type + '; charset=utf-8', 'Cache-Control': 'no-store'
    });
    res.end(body);
}).listen(Number(values.port), '127.0.0.1', () => console.log(`Dev frontend on 127.0.0.1:${values.port}`));
