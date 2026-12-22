import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import { basename } from 'node:path';
import test from 'node:test';
import { updateToolVersions } from '../build/release/update-tool-versions.mjs';

const pins = JSON.parse(await readFile(new URL('../build/release/tool-versions.json', import.meta.url), 'utf8'));
const checksum = 'a'.repeat(64);
const api = 'https://api.github.com/repos/';
const denoRepo = 'denoland/deno';
const ffmpegRepo = 'FFmpeg-Builds/FFmpeg-Builds';
const version = '20.1.1';

function release(repo, tag_name, names) {
    return {
        tag_name,
        assets: names.map(name => ({
            name, digest: 'sha256:' + checksum,
            browser_download_url: 'https://github.com/' + repo + '/releases/download/' + tag_name + '/' + name,
        })),
    };
}

function fixture(overrides) {
    const appImageTag = new URL(pins.targets['linux-amd64'].appimagetool.url).pathname.split('/').at(-2);
    const responses = new Map([
        [api + 'yt-dlp/yt-dlp/releases/latest', { tag_name: pins['yt-dlp'] }],
        [api + denoRepo + '/releases/latest', { tag_name: 'v' + pins.deno }],
        [api + 'FFmpeg/FFmpeg/tags?per_page=100', [{ name: 'n' + pins.ffmpeg }]],
        [api + ffmpegRepo + '/releases?per_page=10', []],
        [api + 'AppImage/appimagetool/releases?per_page=30', [{ tag_name: 'continuous' }, { tag_name: appImageTag }]],
        ['https://download.videolan.org/pub/videolan/dav1d/last/', new Response('<a href="' + basename(pins.macSources.dav1d.url) + '">dav1d</a>')],
    ]);
    for (const [name, source] of Object.entries(pins.macSources)) {
        if (name === 'ffmpeg' || name === 'dav1d') continue;
        const stable = basename(source.url).match(/(\d+(?:\.\d+)+)\.tar\./)?.[1];
        responses.set('https://formulae.brew.sh/api/formula/' + name + '.json', {
            versions: { stable }, urls: { stable: { url: source.url, revision: source.commit, checksum: source.sha256 } },
        });
    }
    for (const [url, response] of overrides) responses.set(url, response);
    return {
        token: 'test-token',
        log() {},
        async sleep() {},
        async fetchImpl(url, { headers }) {
            assert.equal(headers.Authorization, url.startsWith(api) ? 'Bearer test-token' : undefined);
            assert.ok(responses.has(url), 'Unexpected request: ' + url);
            const response = responses.get(url);
            if (typeof response === 'function') return response();
            return response instanceof Response ? response : Response.json(response);
        },
    };
}

test('a closed GitHub socket retries only the interrupted request, including body reads', async () => {
    const url = api + denoRepo + '/releases/latest';
    const failure = new TypeError('fetch failed', { cause: { code: 'UND_ERR_SOCKET' } });
    let calls = 0;
    const options = fixture([[url, () => {
        calls++;
        if (calls === 1) throw failure;
        if (calls === 2) return new Response(new ReadableStream({
            start(controller) { controller.error(failure); },
        }));
        return Response.json({ tag_name: 'v' + pins.deno });
    }]]);
    const delays = [];
    options.sleep = async ms => delays.push(ms);
    assert.deepEqual(await updateToolVersions(pins, options), pins);
    assert.equal(calls, 3);
    assert.deepEqual(delays, [1000, 2000]);
});

test('persistent upstream failures report the URL and permanent errors fail immediately', async () => {
    const url = api + denoRepo + '/releases/latest';
    for (const [status, attempts] of [[503, 3], [403, 1], [404, 1]]) {
        let calls = 0;
        const options = fixture([[url, () => {
            calls++;
            return new Response(null, { status });
        }]]);
        await assert.rejects(updateToolVersions(pins, options), error =>
            error.message.includes(url) && error.message.includes('HTTP ' + status));
        assert.equal(calls, attempts);
    }
});

test('a Deno update refreshes versions and checksums for every bundled target', async () => {
    const names = Object.values(pins.targets).map(entry => basename(entry.deno.url));
    const latest = release(denoRepo, 'v' + version, names);
    const next = await updateToolVersions(pins, fixture([[api + denoRepo + '/releases/latest', latest]]));
    assert.equal(next.deno, version);
    for (const [target, entry] of Object.entries(next.targets)) {
        const asset = latest.assets.find(asset => asset.name === basename(pins.targets[target].deno.url));
        assert.deepEqual(entry.deno, { url: asset.browser_download_url, sha256: checksum });
    }
});

test('FFmpeg refreshes a changed stable-branch revision and skips a rebuild of the same revision', async () => {
    const names = Object.values(pins.targets).filter(entry => entry.ffmpeg)
        .map(entry => basename(entry.ffmpeg.url));
    const buildsUrl = api + ffmpegRepo + '/releases?per_page=10';
    const pinnedTag = new URL(pins.targets['linux-amd64'].ffmpeg.url).pathname.split('/').at(-2);
    const pinnedUrl = api + ffmpegRepo + '/releases/tags/' + pinnedTag;
    const tag = 'autobuild-2200-01-01-00-00';
    const same = release(ffmpegRepo, tag, names);
    assert.deepEqual(await updateToolVersions(pins, fixture([[buildsUrl, [same]], [pinnedUrl, {}]])), pins);
    const expired = await updateToolVersions(pins, fixture([
        [buildsUrl, [same]], [pinnedUrl, new Response(null, { status: 404 })],
    ]));
    assert.match(expired.targets['linux-amd64'].ffmpeg.url, /\/autobuild-2200-01-01-00-00\//);
    const promoted = release(ffmpegRepo, tag, names.map(name => name.replace(/-\d+-g[0-9a-f]+-/, '-99-g0123456789-')));
    const next = await updateToolVersions(pins, fixture([[buildsUrl, [promoted]]]));
    assert.deepEqual(next.macSources.ffmpeg, pins.macSources.ffmpeg);
    assert.equal(next.ffmpeg, pins.ffmpeg);
    assert.match(next.targets['linux-amd64'].ffmpeg.url, /-99-g0123456789-/);
});

test('a missing architecture stops a binary pin update', async () => {
    const names = [basename(pins.targets['darwin-amd64'].deno.url)];
    await assert.rejects(updateToolVersions(pins, fixture([
        [api + denoRepo + '/releases/latest', release(denoRepo, 'v' + version, names)],
    ])), /is missing deno-/);
});

test('an FFmpeg update requires one versioned build with all four target binaries', async () => {
    const names = [
        'linux64-gpl-20.1.tar.xz', 'linuxarm64-gpl-20.1.tar.xz',
        'win64-gpl-20.1.zip', 'winarm64-gpl-20.1.zip',
    ].map(suffix => 'ffmpeg-n' + version + '-5-gabc-' + suffix);
    const mutable = release(ffmpegRepo, 'latest', names);
    const incomplete = release(ffmpegRepo, 'autobuild-2026-01-02-00-00', names.slice(0, -1));
    const complete = release(ffmpegRepo, 'autobuild-2026-01-01-00-00', names);
    const tagsUrl = api + 'FFmpeg/FFmpeg/tags?per_page=100';
    const buildsUrl = api + ffmpegRepo + '/releases?per_page=10';
    const tags = [{ name: 'n21.0-dev' }, { name: 'n' + version }];
    const deferred = await updateToolVersions(pins, fixture([[tagsUrl, tags], [buildsUrl, [mutable, incomplete]]]));
    assert.deepEqual(deferred, pins);
    const archiveUrl = 'https://ffmpeg.org/releases/ffmpeg-' + version + '.tar.xz';
    const next = await updateToolVersions(pins, fixture([
        [tagsUrl, tags], [buildsUrl, [mutable, incomplete, complete]], [archiveUrl, new Response('source archive fixture')],
    ]));
    assert.equal(next.ffmpeg, version);
    assert.deepEqual(next.macSources.ffmpeg, {
        url: archiveUrl,
        sha256: createHash('sha256').update('source archive fixture').digest('hex'),
    });
    for (const [target, entry] of Object.entries(next.targets)) {
        if (!pins.targets[target].ffmpeg) continue;
        assert.match(entry.ffmpeg.url, /\/autobuild-2026-01-01-00-00\/ffmpeg-n20\.1\.1-/);
        assert.equal(entry.ffmpeg.sha256, checksum);
    }
});
