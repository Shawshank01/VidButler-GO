import { createHash } from 'node:crypto';
import { createReadStream, closeSync, openSync } from 'node:fs';
import { chmod, copyFile, mkdir, mkdtemp, readFile, readdir, rename, rm, writeFile } from 'node:fs/promises';
import { spawnSync } from 'node:child_process';
import { tmpdir } from 'node:os';
import { basename, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

export const root = fileURLToPath(new URL('../..', import.meta.url));
const cache = join(root, 'build-tools');
const pins = JSON.parse(await readFile(new URL('./tool-versions.json', import.meta.url), 'utf8'));
export const hostTarget = `${process.platform === 'win32' ? 'windows' : process.platform}-${process.arch === 'x64' ? 'amd64' : process.arch}`;

const macSources = { ffmpeg: pins.ffmpegSource, ...pins.macSources };

export function run(command, args, options = {}) {
    const result = spawnSync(command, args, { stdio: 'inherit', ...options });
    if (result.error) throw result.error;
    if (result.status !== 0) {
        throw new Error(`${basename(command)} failed (${result.signal ?? result.status})${result.stderr ? `\n${result.stderr}` : ''}`);
    }
    return result.stdout;
}

function tools(target) {
    return ['yt-dlp', 'ffmpeg', 'ffprobe', 'deno'].map(name => name + (target.startsWith('windows-') ? '.exe' : ''));
}

export async function sha256(path) {
    const hash = createHash('sha256');
    for await (const chunk of createReadStream(path)) hash.update(chunk);
    return hash.digest('hex');
}

async function download({ url, sha256: digest }) {
    const archives = join(cache, 'archives');
    const destination = join(archives, `${digest}-${basename(new URL(url).pathname)}`);
    if (await sha256(destination).catch(() => '') === digest) return destination;
    await mkdir(archives, { recursive: true });
    const scratch = await mkdtemp(join(archives, 'download-'));
    const file = join(scratch, basename(destination));
    try {
        run('curl', ['--fail', '--location', '--retry', '4', '--retry-all-errors', '--connect-timeout', '30', '--max-time', '600', '--output', file, url]);
        if (await sha256(file) !== digest) throw new Error(`SHA-256 mismatch for ${url}`);
        await rename(file, destination);
        return destination;
    } finally {
        await rm(scratch, { recursive: true, force: true });
    }
}

async function extract(archive, directory, strip = 0) {
    await mkdir(directory, { recursive: true });
    if (process.platform === 'linux' && archive.endsWith('.zip')) {
        run('unzip', ['-q', archive, '-d', directory]);
    } else {
        // Git Bash can put GNU tar first on PATH. Windows' bsdtar supports ZIP
        // archives and treats drive-letter paths as local files.
        const tar = process.platform === 'win32'
            ? join(process.env.SystemRoot || 'C:/Windows', 'System32', 'tar.exe')
            : 'tar';
        run(tar, ['-xf', archive, '-C', directory, ...(strip ? [`--strip-components=${strip}`] : [])]);
    }
}

async function locate(directory, name) {
    for (const entry of await readdir(directory, { withFileTypes: true })) {
        const path = join(directory, entry.name);
        if (entry.isFile() && entry.name === name) return path;
        if (entry.isDirectory()) {
            const found = await locate(path, name);
            if (found) return found;
        }
    }
}

async function executable(source, destination) {
    await copyFile(source, destination);
    await chmod(destination, 0o755);
}

async function bundleID(target) {
    const hash = createHash('sha256').update(JSON.stringify(pins.targets[target]));
    if (target.startsWith('darwin-')) {
        hash.update(JSON.stringify(macSources)).update(await readFile(join(root, 'build/release/build-macos-ffmpeg.sh')));
    } else {
        hash.update(JSON.stringify(pins.ffmpegSource)).update(await readFile(join(root, 'build/release/build-ffmpeg.sh')));
    }
    return hash.digest('hex');
}

async function bundleFiles(directory, target) {
    const libraries = (await readdir(directory)).filter(name => /(?:\.dll|\.so(?:\.[\d.]+)?)$/i.test(name));
    return [...tools(target), ...libraries.sort()];
}

async function checkBundle(directory, target, id) {
    const expected = (await readFile(join(directory, 'SHA256SUMS'), 'utf8')).trim().split(/\r?\n/);
    if (id && (await readFile(join(directory, 'bundle-id'), 'utf8')).trim() !== id) {
        throw new Error(`Tool bundle for ${target} was made from different versions`);
    }
    const files = await bundleFiles(directory, target);
    if (files.length !== expected.length) throw new Error('Unexpected tool bundle contents');
    for (const name of files) {
        const digest = await sha256(join(directory, name));
        if (!expected.includes(`${digest}  ${name}`)) throw new Error(`SHA-256 mismatch for bundled ${name}`);
    }
}

export async function writeChecksums(directory, target) {
    const lines = await Promise.all((await bundleFiles(directory, target)).map(async name => `${await sha256(join(directory, name))}  ${name}`));
    await writeFile(join(directory, 'SHA256SUMS'), `${lines.join('\n')}\n`);
}

async function prepare(target, { checkOnly = false } = {}) {
    const entry = pins.targets[target];
    if (!entry) throw new Error(`Unsupported tool target ${target}`);
    const directory = join(cache, target);
    const id = await bundleID(target);
    try {
        await checkBundle(directory, target, id);
        return directory;
    } catch (error) {
        if (checkOnly) throw error;
    }
    if (hostTarget !== target) {
        throw new Error(`Build the ${target} tool bundle on a matching host first`);
    }
    await mkdir(cache, { recursive: true });
    const scratch = await mkdtemp(join(cache, `.build-${target}-`));
    const bundle = join(scratch, 'bundle');
    const [ytDlp, , , deno] = tools(target);
    try {
        await mkdir(bundle);
        await executable(await download(entry['yt-dlp']), join(bundle, ytDlp));
        await extract(await download(entry.deno), join(scratch, 'deno'));
        await executable(await locate(join(scratch, 'deno'), deno), join(bundle, deno));
        const mac = target.startsWith('darwin-');
        if (mac) {
            run('bash', [join(root, 'build/release/build-macos-ffmpeg.sh'), target, scratch, bundle], { cwd: root });
        } else {
            const source = join(scratch, 'ffmpeg');
            await extract(await download(pins.ffmpegSource), source, 1);
            run('bash', ['build/release/build-ffmpeg.sh', target, source, bundle], { cwd: root });
        }
        const provenance = { ...entry, ffmpeg: mac ? macSources : pins.ffmpegSource };
        await writeFile(join(bundle, 'TOOL-SOURCES.json'), JSON.stringify(provenance, null, 2) + '\n');
        await writeChecksums(bundle, target);
        await writeFile(join(bundle, 'bundle-id'), `${id}\n`);
        await rm(directory, { recursive: true, force: true });
        await rename(bundle, directory);
    } finally {
        await rm(scratch, { recursive: true, force: true });
    }
    return directory;
}

export async function stage(target, destination) {
    const directory = await prepare(target);
    await mkdir(destination, { recursive: true });
    for (const name of await readdir(directory)) {
        if (name === 'bundle-id') continue;
        await copyFile(join(directory, name), join(destination, name));
        if (tools(target).includes(name)) await chmod(join(destination, name), 0o755);
    }
}

export async function verifyTools(directory, target) {
    await checkBundle(directory, target);
    if (hostTarget !== target) throw new Error(`Tool execution check requires a native ${target} host`);
    const [ytDlp, ffmpeg, ffprobe, deno] = tools(target).map(name => join(directory, name));
    run(ytDlp, ['--version']);
    run(deno, ['--version']);
    const capture = { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] };
    for (const tool of [ffmpeg, ffprobe]) {
        const version = run(tool, ['-version'], capture).split(/\s+/)[2];
        if (version !== pins.ffmpeg) throw new Error(`Expected ${basename(tool)} ${pins.ffmpeg}, got ${version}`);
    }
    for (const [flag, expected] of [['-filters', ['subtitles']], ['-encoders', ['libx264', 'libx265', 'libmp3lame', 'libopus', 'png']]]) {
        const output = run(ffmpeg, ['-hide_banner', flag], capture);
        for (const name of expected) {
            if (!new RegExp(`\\s${name}\\s`).test(output)) throw new Error(`Missing FFmpeg ${name}`);
        }
    }
    const scratch = await mkdtemp(join(tmpdir(), 'vidbutler-tool-check-'));
    try {
        const fixture = join(scratch, 'seekable.mp4');
        run(ffmpeg, ['-v', 'error', '-f', 'lavfi', '-i', 'color=s=32x32', '-t', '0.2', '-c:v', 'libx264', fixture]);
        const fd = openSync(fixture, 'r');
        try {
            const codec = run(ffprobe, ['-v', 'error', '-protocol_whitelist', 'fd', '-i', 'fd:', '-show_entries', 'stream=codec_name', '-of', 'default=nw=1:nk=1'], { ...capture, stdio: [fd, 'pipe', 'pipe'] });
            if (codec.trim() !== 'h264') throw new Error('FFprobe could not inspect seekable fd: input');
        } finally {
            closeSync(fd);
        }
        const input = openSync(fixture, 'r');
        try {
            run(ffmpeg, ['-v', 'error', '-protocol_whitelist', 'fd', '-i', 'fd:', '-f', 'null', '-'], { stdio: [input, 'inherit', 'inherit'] });
        } finally {
            closeSync(input);
        }
    } finally {
        await rm(scratch, { recursive: true, force: true });
    }
}

export async function appImageTool(target) {
    if (target !== hostTarget || !target.startsWith('linux-')) throw new Error(`AppImage requires a native ${target} host`);
    const path = await download(pins.targets[target].appimagetool);
    await chmod(path, 0o755);
    return path;
}

async function sources(directory) {
    for (const [name, source] of Object.entries(macSources)) {
        const destination = join(directory, name);
        if (source.commit) {
            await mkdir(destination, { recursive: true });
            run('git', ['init', destination]);
            run('git', ['-C', destination, 'fetch', '--depth', '1', source.url, source.commit]);
            run('git', ['-C', destination, 'checkout', '--detach', 'FETCH_HEAD']);
        } else {
            await extract(await download(source), destination, 1);
        }
    }
}

if (import.meta.main) {
    const [command, arg = hostTarget] = process.argv.slice(2);
    switch (command) {
        case 'check': await prepare(arg, { checkOnly: true }); break;
        case 'prepare': console.log(await prepare(arg)); break;
        case 'stage': await stage(arg, resolve(process.argv[4])); break;
        case 'verify': await verifyTools(resolve(arg), hostTarget); break;
        case 'mac-sources': await sources(resolve(arg)); break;
        default: throw new Error('Usage: node build/release/media-tools.mjs check [target] | prepare [target] | verify <tools directory>');
    }
}
