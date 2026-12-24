import assert from 'node:assert/strict';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { verifyTools, writeChecksums } from '../build/release/media-tools.mjs';

for (const [target, library, suffix] of [
    ['windows-arm64', 'libx265.dll', '.exe'],
    ['linux-amd64', 'libx265.so.199', ''],
]) {
    test(target + ' checks the bundled FFmpeg libraries before executing tools', async t => {
        const directory = await mkdtemp(join(tmpdir(), 'vidbutler-library-test-'));
        t.after(() => rm(directory, { recursive: true, force: true }));
        for (const name of ['yt-dlp', 'deno', 'ffmpeg', 'ffprobe']) {
            await writeFile(join(directory, name + suffix), name);
        }
        const file = join(directory, library);
        await writeFile(file, 'original');
        await writeChecksums(directory, target);
        await writeFile(file, 'changed');
        await assert.rejects(verifyTools(directory, target), /SHA-256 mismatch for bundled libx265/);
        await rm(file);
        await assert.rejects(verifyTools(directory, target), /Unexpected tool bundle contents/);
    });
}
