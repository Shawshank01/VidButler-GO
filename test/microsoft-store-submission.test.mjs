import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { promisify } from 'node:util';
import { submitMicrosoftStore } from '../build/release/submit-microsoft-store.mts';

const execFileAsync = promisify(execFile);
import { storeIdentity, storePackageVersion, windowsPackageName } from '../build/release/package.mjs';

const names = ['x64', 'arm64'].map(windowsPackageName);
const appUrl = 'https://manage.devcenter.microsoft.com/v1.0/my/applications/9N9B5B4KJXK6';
const submissionUrl = `${appUrl}/submissions/2`;
const uploadUrl = 'https://example.blob.core.windows.net/ingestion/2?sv=2014-02-14&sig=private';
const env = { MSSTORE_TENANT_ID: 'tenant', MSSTORE_CLIENT_ID: 'client', MSSTORE_CLIENT_SECRET: 'secret' };
const app = {
    packageIdentityName: storeIdentity.name,
    publisherName: storeIdentity.publisher,
    lastPublishedApplicationSubmission: { id: '1' },
};
const published = {
    pricing: { priceId: 'Free' },
    listings: { 'en-us': { baseListing: { title: 'VidButler' } } },
    targetPublishMode: 'Immediate',
    applicationPackages: ['X64', 'Arm64', 'X86'].map((architecture) => ({
        architecture,
        fileName: `old-${architecture}.appx`,
        fileStatus: 'Uploaded',
        version: '5.4.1.0',
        minimumDirectXVersion: 'None',
        minimumSystemRam: 'None',
    })),
};

async function fixture(t, files, replies) {
    const dir = await mkdtemp(join(tmpdir(), 'vidbutler-store-test-'));
    t.after(() => rm(dir, { recursive: true, force: true }));
    await Promise.all(files.map((file) => writeFile(join(dir, file), file)));
    const requests = [];
    const warnings = [];
    const run = () => submitMicrosoftStore(dir, {
        env, log() {}, async wait() {},
        warn(message) { warnings.push(message); },
        async fetchImpl(url, options) {
            const request = { url: String(url), ...options };
            requests.push(request);
            if (request.body?.pipe) {
                const chunks = [];
                for await (const chunk of request.body) chunks.push(chunk);
                request.body = Buffer.concat(chunks);
            }
            const reply = replies[requests.length - 1];
            return reply instanceof Response ? reply : Response.json(reply);
        },
    });
    return { dir, requests, run, warnings };
}

test('Store submissions upload both architectures in one ZIP before committing', { skip: process.platform === 'win32' }, async (t) => {
    const draft = { ...published, id: '2', fileUploadUrl: uploadUrl };
    const { dir, requests, run } = await fixture(t, names, [
        { access_token: 'token' }, app, published, draft, draft, new Response(null, { status: 201 }),
        { status: 'CommitStarted' }, { status: 'CommitStarted' }, { status: 'PreProcessing' },
    ]);
    await run();
    assert.deepEqual(requests.map(({ method = 'GET', url }) => [method, url]), [
        ['POST', 'https://login.microsoftonline.com/tenant/oauth2/token'],
        ['GET', appUrl],
        ['GET', `${appUrl}/submissions/1`],
        ['POST', `${appUrl}/submissions`],
        ['PUT', submissionUrl],
        ['PUT', `${uploadUrl}&api-version=2019-12-12`],
        ['POST', `${submissionUrl}/commit`],
        ['GET', `${submissionUrl}/status`],
        ['GET', `${submissionUrl}/status`],
    ]);
    assert.equal(requests[0].body.get('resource'), 'https://manage.devcenter.microsoft.com');
    const updated = JSON.parse(requests[4].body);
    assert.deepEqual(updated, {
        ...draft,
        applicationPackages: [
            ...published.applicationPackages.map((item) => item.architecture === 'X86' ? item : { ...item, fileStatus: 'PendingDelete' }),
            ...names.map((fileName) => ({ fileName, fileStatus: 'PendingUpload', minimumDirectXVersion: 'None', minimumSystemRam: 'None' })),
        ],
    });
    const upload = requests[5];
    assert.equal(upload.headers['Content-Length'], String(upload.body.length));
    assert.equal(upload.headers.Authorization, undefined);
    const archive = join(dir, 'uploaded.zip');
    await writeFile(archive, upload.body);
    const { stdout } = await execFileAsync('unzip', ['-Z1', archive]);
    assert.deepEqual(stdout.trim().split('\n'), names);
});

for (const status of ['CommitStarted', 'PendingCommit']) {
    test(`a successful commit with a lingering ${status} status finishes with a warning`, { skip: process.platform === 'win32' }, async (t) => {
        const draft = { ...published, id: '2', fileUploadUrl: uploadUrl };
        const { requests, run, warnings } = await fixture(t, names, [
            { access_token: 'token' }, app, published, draft, draft, new Response(null, { status: 201 }),
            { status: 'CommitStarted' }, ...Array.from({ length: 18 }, () => ({ status })),
        ]);
        await run();
        assert.equal(requests.filter(({ url }) => url === `${submissionUrl}/commit`).length, 1);
        assert.equal(requests.filter(({ url }) => url === `${submissionUrl}/status`).length, 18);
        assert.equal(warnings.length, 1);
        assert.match(warnings[0], new RegExp(`submission 2.*${status}.*before retrying`));
    });
}

test('a failed Store commit status fails the workflow', { skip: process.platform === 'win32' }, async (t) => {
    const draft = { ...published, id: '2', fileUploadUrl: uploadUrl };
    const { run, warnings } = await fixture(t, names, [
        { access_token: 'token' }, app, published, draft, draft, new Response(null, { status: 201 }),
        { status: 'CommitStarted' }, { status: 'CommitFailed' },
    ]);
    await assert.rejects(run, /Microsoft could not process submission 2/);
    assert.deepEqual(warnings, []);
});

test('a missing architecture fails before signing in to Microsoft', async (t) => {
    const { requests, run } = await fixture(t, [names[0]], []);
    await assert.rejects(run, /Missing verified Store package .*arm64/);
    assert.equal(requests.length, 0);
});

test('an existing Store draft prevents the workflow from creating another submission', async (t) => {
    const { requests, run } = await fixture(t, names, [
        { access_token: 'token' }, { ...app, pendingApplicationSubmission: { id: '2' } },
    ]);
    await assert.rejects(run, /already has a pending Store submission/);
    assert.equal(requests.length, 2);
});

test('an already-published version fails before creating a draft', async (t) => {
    const applicationPackages = published.applicationPackages.map((item) => ({ ...item, version: storePackageVersion }));
    const { requests, run } = await fixture(t, names, [{ access_token: 'token' }, app, { ...published, applicationPackages }]);
    await assert.rejects(run, /must exceed the published package version/);
    assert.equal(requests.length, 3);
});

test('a package upload failure stops certification and keeps the SAS URL out of the error', { skip: process.platform === 'win32' }, async (t) => {
    const draft = { ...published, id: '2', fileUploadUrl: uploadUrl };
    const { requests, run } = await fixture(t, names, [
        { access_token: 'token' }, app, published, draft, draft, new Response(uploadUrl, { status: 403 }),
    ]);
    await assert.rejects(run, { message: 'Upload Store package ZIP returned HTTP 403.' });
    assert.equal(requests.length, 6);
});
