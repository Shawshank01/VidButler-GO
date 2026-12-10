import assert from 'node:assert/strict';
import { createHash, generateKeyPairSync, verify } from 'node:crypto';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { signedMacUpdateNotes, version } from '../build/release/package.mjs';

test('release notes sign the digest of each DMG with the pinned Ed25519 key', async t => {
    const dir = await mkdtemp(join(tmpdir(), 'vidbutler-signing-'));
    t.after(() => rm(dir, { recursive: true, force: true }));
    const { publicKey, privateKey } = generateKeyPairSync('ed25519');
    const pinned = Buffer.from(publicKey.export({ format: 'jwk' }).x, 'base64url').toString('base64');
    const secret = privateKey.export({ format: 'der', type: 'pkcs8' }).toString('base64');
    for (const arch of ['x64', 'arm64']) {
        await writeFile(join(dir, `VidButler-mac-${arch}-${version}.dmg`), arch);
    }

    await assert.rejects(() => signedMacUpdateNotes(dir, pinned, ''), /VIDBUTLER_UPDATE_PRIVATE_KEY/);
    await assert.rejects(() => signedMacUpdateNotes(dir, Buffer.alloc(32).toString('base64'), secret), /does not match/);
    const notes = await signedMacUpdateNotes(dir, pinned, secret);
    const manifest = JSON.parse(notes.match(/^<!-- vidbutler-macos-update: (.+) -->/)[1]);
    assert.equal(manifest.version, version);
    for (const [arch, contents] of [['amd64', 'x64'], ['arm64', 'arm64']]) {
        const { digest, signature, size } = manifest.artifacts[arch];
        const expected = createHash('sha256').update(contents).digest();
        assert.equal(size, contents.length);
        assert.deepEqual(Buffer.from(digest, 'base64'), expected);
        assert.ok(verify(null, expected, publicKey, Buffer.from(signature, 'base64')));
    }
});
