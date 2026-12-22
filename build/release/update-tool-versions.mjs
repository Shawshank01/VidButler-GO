import { createHash } from 'node:crypto';
import { readFile, writeFile } from 'node:fs/promises';
import { basename } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';

const transientCodes = new Set([
    'UND_ERR_SOCKET', 'UND_ERR_CONNECT_TIMEOUT', 'UND_ERR_HEADERS_TIMEOUT', 'UND_ERR_BODY_TIMEOUT',
    'ECONNRESET', 'ETIMEDOUT', 'EAI_AGAIN', 'EPIPE',
]);
const transientStatuses = new Set([408, 500, 502, 503, 504]);

const manifest = new URL('./tool-versions.json', import.meta.url);
const github = 'https://api.github.com';
const stableTag = /^v?(\d+\.\d+(?:\.\d+)?)$/;
const sha256Pattern = /^[0-9a-f]{64}$/i;
const dav1dIndex = 'https://download.videolan.org/pub/videolan/dav1d/';
const macFormulas = ['freetype', 'fribidi', 'harfbuzz', 'libass', 'lame', 'opus', 'x265', 'x264'];
const ffmpegPlatforms = {
    'linux-amd64': ['linux64', 'tar.xz'],
    'linux-arm64': ['linuxarm64', 'tar.xz'],
    'windows-amd64': ['win64', 'zip'],
    'windows-arm64': ['winarm64', 'zip'],
};

function stableVersion(tag) {
    const version = tag?.match(stableTag)?.[1];
    if (!version) throw new Error('Upstream did not return a numeric stable release tag');
    return version;
}

function compareVersions(a, b) {
    const [majorA, minorA, patchA = 0] = a.split('.').map(Number);
    const [majorB, minorB, patchB = 0] = b.split('.').map(Number);
    return majorA - majorB || minorA - minorB || patchA - patchB;
}

function archiveVersion({ url }) {
    return stableVersion(basename(new URL(url).pathname).match(/[-_](\d+\.\d+(?:\.\d+)?)\.tar\.(?:xz|gz|bz2)$/)?.[1]);
}

function archivePin(url, sha256) {
    if (new URL(url).protocol !== 'https:' || !sha256Pattern.test(sha256)) {
        throw new Error('Upstream did not publish an HTTPS archive with a valid SHA-256');
    }
    return { url, sha256: sha256.toLowerCase() };
}

function githubPin(repo, release, asset) {
    const url = 'https://github.com/' + repo + '/releases/download/' + release.tag_name + '/' + asset.name;
    if (asset.browser_download_url !== url) throw new Error('Unexpected GitHub asset URL for ' + asset.name);
    return archivePin(url, asset.digest?.match(/^sha256:([0-9a-f]{64})$/i)?.[1]);
}

function releasePin(repo, release, oldPin) {
    const name = basename(new URL(oldPin.url).pathname);
    const asset = release.assets.find(asset => asset.name === name);
    if (!asset) throw new Error(repo + ' ' + release.tag_name + ' is missing ' + name);
    return githubPin(repo, release, asset);
}

export async function updateToolVersions(pins, { fetchImpl = fetch, token = process.env.GITHUB_TOKEN, log = console.log, sleep = delay } = {}) {
    const next = structuredClone(pins);
    async function get(url, read, { allowNotFound = false } = {}) {
        const headers = { 'User-Agent': 'vidbutler-go-tool-check' };
        if (new URL(url).origin === github) {
            headers.Accept = 'application/vnd.github+json';
            if (token) headers.Authorization = 'Bearer ' + token;
        }
        for (let attempt = 1; ; attempt++) {
            try {
                const response = await fetchImpl(url, { headers, signal: AbortSignal.timeout(90_000) });
                if (!response.ok && !(allowNotFound && response.status === 404)) {
                    await response.body?.cancel();
                    throw Object.assign(new Error('HTTP ' + response.status), { status: response.status });
                }
                // A socket can close after headers arrive. Restart the entire read on retry.
                return await read(response);
            } catch (error) {
                const code = error.cause?.code ?? error.code;
                const transient = transientCodes.has(code) || error.name === 'TimeoutError' ||
                    transientStatuses.has(error.status);
                const message = url + ': ' + (code || error.message);
                if (!transient || attempt >= 3) throw new Error(message, { cause: error });
                const seconds = 2 ** (attempt - 1);
                log(message + '. Retrying in ' + seconds + 's.');
                await sleep(seconds * 1000);
            }
        }
    }
    const json = url => get(url, response => response.json());
    const text = url => get(url, response => response.text());
    const releases = repo => github + '/repos/' + repo + '/releases';

    function updateBinaries(tool, repo, release, current) {
        const version = stableVersion(release.tag_name);
        log(tool + ': ' + current + ' pinned, ' + version + ' upstream');
        if (compareVersions(version, current) <= 0) return;
        for (const [platform, entry] of Object.entries(pins.targets)) {
            if (entry[tool]) next.targets[platform][tool] = releasePin(repo, release, entry[tool]);
        }
        if (tool in next) next[tool] = version;
    }

    async function checkBinaries(tool, repo) {
        updateBinaries(tool, repo, await json(releases(repo) + '/latest'), pins[tool]);
    }

    async function checkAppImageTool() {
        const repo = 'AppImage/appimagetool';
        const stable = (await json(releases(repo) + '?per_page=30'))
            .filter(release => !release.draft && !release.prerelease && stableTag.test(release.tag_name))
            .sort((a, b) => compareVersions(stableVersion(b.tag_name), stableVersion(a.tag_name)))[0];
        if (!stable) throw new Error('No numbered appimagetool release found');
        const { url } = pins.targets['linux-amd64'].appimagetool;
        const pinned = stableVersion(new URL(url).pathname.split('/').at(-2));
        updateBinaries('appimagetool', repo, stable, pinned);
    }

    async function checkFFmpeg() {
        const versions = (await json(github + '/repos/FFmpeg/FFmpeg/tags?per_page=100'))
            .map(tag => tag.name.match(/^n(\d+\.\d+(?:\.\d+)?)$/)?.[1])
            .filter(Boolean)
            .sort(compareVersions);
        const version = stableVersion(versions.at(-1));
        log('FFmpeg and ffprobe: ' + pins.ffmpeg + ' pinned, ' + version + ' upstream');
        const change = compareVersions(version, pins.ffmpeg);
        if (change < 0) return;

        const repo = 'FFmpeg-Builds/FFmpeg-Builds';
        const branch = version.split('.').slice(0, 2).join('.');
        const pinnedBuild = new URL(pins.targets['linux-amd64'].ffmpeg.url).pathname.split('/').at(-2);
        const builds = (await json(releases(repo) + '?per_page=10'))
            .filter(release => !release.draft && /^autobuild-\d{4}-\d{2}-\d{2}-\d{2}-\d{2}$/.test(release.tag_name))
            .sort((a, b) => b.tag_name.localeCompare(a.tag_name));
        for (const release of builds) {
            if (change === 0 && release.tag_name <= pinnedBuild) break;
            const assets = Object.entries(ffmpegPlatforms).map(([platform, [arch, ext]]) => [platform,
                release.assets.find(asset => asset.name.startsWith('ffmpeg-n' + version + '-') &&
                    asset.name.endsWith('-' + arch + '-gpl-' + branch + '.' + ext))]);
            if (assets.some(([, asset]) => !asset)) continue;
            const sameRevision = change === 0 &&
                assets.every(([platform, asset]) => basename(new URL(pins.targets[platform].ffmpeg.url).pathname) === asset.name);
            if (sameRevision) {
                // FFmpeg-Builds prunes old daily releases, even when the branch revision did not change.
                if (builds.some(build => build.tag_name === pinnedBuild)) return;
                const available = await get(releases(repo) + '/tags/' + pinnedBuild, async response => {
                    await response.body?.cancel();
                    return response.ok;
                }, { allowNotFound: true });
                if (available) return;
            }
            if (change > 0) {
                const url = 'https://ffmpeg.org/releases/ffmpeg-' + version + '.tar.xz';
                const sha256 = await get(url, async response => {
                    const hash = createHash('sha256');
                    for await (const chunk of response.body) hash.update(chunk);
                    return hash.digest('hex');
                });
                next.macSources.ffmpeg = archivePin(url, sha256);
            }
            for (const [platform, asset] of assets) next.targets[platform].ffmpeg = githubPin(repo, release, asset);
            next.ffmpeg = version;
            log('FFmpeg Linux and Windows builds: ' + release.tag_name);
            return;
        }
        if (change > 0) log('FFmpeg ' + version + ' is waiting for matching pinned Linux and Windows builds.');
    }

    async function checkDav1d() {
        const listing = await text(dav1dIndex + 'last/');
        const version = stableVersion(listing.match(/href="dav1d-(\d+\.\d+\.\d+)\.tar\.xz"/)?.[1]);
        const current = archiveVersion(pins.macSources.dav1d);
        log('dav1d: ' + current + ' pinned, ' + version + ' upstream');
        if (compareVersions(version, current) <= 0) return;
        const archive = 'dav1d-' + version + '.tar.xz';
        const url = dav1dIndex + version + '/' + archive;
        const [sha256, filename] = (await text(url + '.sha256')).trim().split(/\s+/);
        if (filename?.replace(/^\*/, '') !== archive) throw new Error('VideoLAN checksum did not name ' + archive);
        next.macSources.dav1d = archivePin(url, sha256);
    }

    async function checkMacFormula(name) {
        const formula = await json('https://formulae.brew.sh/api/formula/' + name + '.json');
        const source = formula.urls.stable;
        const current = pins.macSources[name];
        if (current.commit) {
            if (source.url !== current.url || !/^[0-9a-f]{40}$/i.test(source.revision)) {
                throw new Error('Unexpected stable x264 source from Homebrew');
            }
            log('x264: ' + current.commit.slice(0, 12) + ' pinned, ' + source.revision.slice(0, 12) + ' Homebrew stable');
            next.macSources[name] = { url: current.url, commit: source.revision };
            return;
        }
        const version = stableVersion(formula.versions.stable);
        const pinned = archiveVersion(current);
        log(name + ': ' + pinned + ' pinned, ' + version + ' Homebrew stable');
        if (compareVersions(version, pinned) <= 0) return;
        const pin = archivePin(source.url, source.checksum);
        if (compareVersions(archiveVersion(pin), version) !== 0) throw new Error('Unexpected stable source archive for ' + name);
        next.macSources[name] = pin;
    }

    await Promise.all([
        checkBinaries('yt-dlp', 'yt-dlp/yt-dlp'),
        checkBinaries('deno', 'denoland/deno'),
        checkFFmpeg(), checkAppImageTool(), checkDav1d(),
        ...macFormulas.map(checkMacFormula),
    ]);
    return next;
}

if (import.meta.main) {
    const current = await readFile(manifest, 'utf8');
    const next = JSON.stringify(await updateToolVersions(JSON.parse(current)), null, 2) + '\n';
    if (next === current) {
        console.log('Tool pins need no changes.');
    } else if (process.argv.includes('--check')) {
        console.log('New tool pins are available.');
    } else {
        await writeFile(manifest, next);
        console.log('Updated tool-versions.json.');
    }
}
