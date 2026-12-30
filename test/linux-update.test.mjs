import assert from 'node:assert/strict';
import { createHash, generateKeyPairSync, verify } from 'node:crypto';
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import * as packaging from '../build/release/package.mjs';

test('Linux manifest binds both AppImages to the release and signing key', async t => {
    const dir = await mkdtemp(join(tmpdir(), 'vidbutler-signing-'));
    t.after(() => rm(dir, { recursive: true, force: true }));
    const { publicKey, privateKey } = generateKeyPairSync('ed25519');
    const pinned = Buffer.from(publicKey.export({ format: 'jwk' }).x, 'base64url').toString('base64');
    const secret = privateKey.export({ format: 'der', type: 'pkcs8' }).toString('base64');
    const { version, signedLinuxManifest } = packaging;
    assert.equal(typeof signedLinuxManifest, 'function');
    const generate = () => signedLinuxManifest(dir, pinned, secret);
    const filename = arch => `VidButler-linux-${arch}-${version}.AppImage`;
    await writeFile(join(dir, filename('x64')), 'x64');
    await assert.rejects(generate, /ENOENT/);
    await writeFile(join(dir, filename('arm64')), '');
    await assert.rejects(generate, /size/);
    await writeFile(join(dir, filename('arm64')), 'arm64');
    await assert.rejects(() => signedLinuxManifest(dir, pinned, ''), /PRIVATE_KEY/);
    await assert.rejects(() => signedLinuxManifest(dir, 'wrong', secret), /does not match/);
    const manifest = await generate();
    assert.equal(manifest.version, version);
    assert.equal(manifest.schemaVersion, 1);
    assert.deepEqual(manifest.artifacts.map(a => a.arch), ['amd64', 'arm64']);
    for (const a of manifest.artifacts) {
        const arch = a.arch === 'amd64' ? 'x64' : 'arm64';
        assert.equal(a.platform, 'linux');
        assert.equal(a.filename, filename(arch));
        assert.equal(a.url, `https://github.com/Shawshank01/VidButler-GO/releases/download/v${version}/${filename(arch)}`);
        assert.equal(a.size, arch.length);
        assert.equal(a.digestAlgo, 'sha256');
        assert.equal(a.signatureAlgo, 'ed25519');
        const digest = createHash('sha256').update(arch).digest();
        assert.deepEqual(Buffer.from(a.digest, 'base64'), digest);
        assert.ok(verify(null, digest, publicKey, Buffer.from(a.signature, 'base64')));
    }
});

test('release draft generates and attaches the Linux manifest', async () => {
    const workflow = await readFile(new URL('../.github/workflows/distribute.yml', import.meta.url), 'utf8');
    assert.ok(workflow.includes('node build/release/package.mjs linux-update-manifest release-assets'));
    assert.ok(workflow.includes('assets=(release-assets/vidbutler-update.json)'));
});
