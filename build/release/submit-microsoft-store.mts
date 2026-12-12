import { execFile } from 'node:child_process';
import { createReadStream } from 'node:fs';
import { mkdtemp, rm, stat } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { pathToFileURL } from 'node:url';
import { promisify } from 'node:util';

const execFileAsync = promisify(execFile);
// Based on the Electron release submission flow (cdcfa93).
import { storeIdentity, storePackageVersion as packageVersion, windowsPackageName } from './package.mjs';
const productId = '9N9B5B4KJXK6';
const storeOrigin = 'https://manage.devcenter.microsoft.com';
const appUrl = `${storeOrigin}/v1.0/my/applications/${productId}`;
const architectures = ['x64', 'arm64'];
const packageNames = architectures.map(windowsPackageName);

interface StorePackage {
    architecture: string;
    version: string;
}

interface StoreSubmission {
    id: string;
    fileUploadUrl: string;
    pricing?: { priceId?: string };
    applicationPackages: StorePackage[];
}

interface StoreProduct {
    packageIdentityName: string;
    publisherName: string;
    pendingApplicationSubmission?: { id: string };
    lastPublishedApplicationSubmission?: { id: string };
}

type StoreRequestOptions = Omit<RequestInit, 'body'> & {
    body?: RequestInit['body'] | NodeJS.ReadableStream;
    duplex?: 'half';
};

function versionParts(value: unknown) {
    if (typeof value !== 'string' || !/^\d+\.\d+\.\d+\.\d+$/.test(value)) {
        throw new Error('Expected a four-part numeric Microsoft Store package version.');
    }
    return value.split('.').map(Number);
}

function checkPublishedSubmission(submission: StoreSubmission) {
    const newParts = versionParts(packageVersion);
    if (!/^(?:Free|NotAvailable|Tier\d+)$/.test(submission.pricing?.priceId ?? '')) {
        throw new Error('Partner Center did not return a supported price tier. Use Partner Center to preserve the listing price.');
    }
    for (const previous of submission.applicationPackages) {
        if (!architectures.includes(previous.architecture?.toLowerCase())) continue;
        const oldParts = versionParts(previous.version);
        const firstDifference = newParts.findIndex((part, index) => part !== oldParts[index]);
        if (firstDifference === -1 || newParts[firstDifference] < oldParts[firstDifference]) {
            throw new Error(`Version ${packageVersion} must exceed the published package version ${previous.version}.`);
        }
    }
}

export async function submitMicrosoftStore(packageDir: string, {
    env = process.env,
    fetchImpl = fetch,
    wait = delay,
    log = console.log,
    warn = console.warn,
} = {}) {
    const { MSSTORE_TENANT_ID: tenant, MSSTORE_CLIENT_ID: client, MSSTORE_CLIENT_SECRET: secret } = env;
    if (!tenant || !client || !secret) {
        throw new Error('Set MSSTORE_TENANT_ID, MSSTORE_CLIENT_ID, and MSSTORE_CLIENT_SECRET in the microsoft-store environment.');
    }
    for (const name of packageNames) {
        const file = await stat(join(packageDir, name)).catch(() => null);
        if (!file?.isFile() || !file.size) throw new Error(`Missing verified Store package ${name}.`);
    }

    async function request<T = void>(label: string, url: string | URL, options: StoreRequestOptions = {}, json = true, timeout = 30_000): Promise<T> {
        // Request URLs and response bodies can contain credentials. Only report the operation and status.
        const response = await fetchImpl(url, {
            ...options,
            redirect: 'error',
            signal: AbortSignal.timeout(timeout),
        } as RequestInit).catch(() => { throw new Error(`${label} did not receive an HTTP response.`); });
        if (!response.ok) {
            await response.body?.cancel();
            throw new Error(`${label} returned HTTP ${response.status}.`);
        }
        if (!json) {
            await response.body?.cancel();
            return undefined as T;
        }
        return response.json().catch(() => { throw new Error(`${label} returned invalid JSON.`); });
    }

    const { access_token: token } = await request<{ access_token?: string }>('Microsoft Entra sign-in',
        `https://login.microsoftonline.com/${encodeURIComponent(tenant)}/oauth2/token`, {
        method: 'POST',
        body: new URLSearchParams({
            grant_type: 'client_credentials', client_id: client, client_secret: secret, resource: storeOrigin,
        }),
    });
    if (!token) throw new Error('Microsoft Entra did not return an access token.');
    const authorization = { Authorization: `Bearer ${token}` };
    const app = await request<StoreProduct>('Read Store product', appUrl, { headers: authorization });
    if (app.packageIdentityName !== storeIdentity.name || app.publisherName !== storeIdentity.publisher) {
        throw new Error(`Store product ${productId} does not match VidButler’s package identity.`);
    }
    const pending = app.pendingApplicationSubmission?.id;
    if (pending && pending !== '0') {
        throw new Error('VidButler already has a pending Store submission. Check Partner Center before retrying.');
    }
    const published = app.lastPublishedApplicationSubmission?.id;
    if (!published || published === '0') throw new Error('VidButler needs a published Store submission before this workflow can update it.');
    const submissions = `${appUrl}/submissions`;
    checkPublishedSubmission(await request<StoreSubmission>('Read published submission', `${submissions}/${encodeURIComponent(published)}`,
        { headers: authorization }));

    const scratch = await mkdtemp(join(tmpdir(), 'vidbutler-store-'));
    try {
        const archive = join(scratch, 'packages.zip');
        await execFileAsync('zip', ['-0', '-j', archive, ...packageNames.map((name) => resolve(packageDir, name))]);
        const { size } = await stat(archive);

        const draft = await request<StoreSubmission>('Create Store submission', submissions, { method: 'POST', headers: authorization });
        const { id, fileUploadUrl, applicationPackages } = draft;
        if (!/^\d+$/.test(id)) throw new Error('Partner Center did not return a valid submission ID.');
        log(`Created Microsoft Store submission ${id} for VidButler ${packageVersion}.`);
        const submissionUrl = `${submissions}/${id}`;
        const uploadUrl = URL.parse(fileUploadUrl);
        if (uploadUrl?.protocol !== 'https:' || !uploadUrl.hostname.endsWith('.blob.core.windows.net') ||
            uploadUrl.username || uploadUrl.password || !uploadUrl.searchParams.has('sig')) {
            throw new Error('Partner Center did not return a valid Azure package upload URL.');
        }
        checkPublishedSubmission(draft);
        // api-version selects the upload protocol, independently of the SAS signing version.
        uploadUrl.searchParams.set('api-version', '2019-12-12');
        const priorPackages = applicationPackages.map((item) => architectures.includes(item.architecture?.toLowerCase())
            ? { ...item, fileStatus: 'PendingDelete' } : item);
        const newPackages = packageNames.map((fileName) => ({
            fileName, fileStatus: 'PendingUpload', minimumDirectXVersion: 'None', minimumSystemRam: 'None',
        }));
        await request('Update Store submission packages', submissionUrl, {
            method: 'PUT',
            headers: { ...authorization, 'Content-Type': 'application/json' },
            body: JSON.stringify({ ...draft, applicationPackages: [...priorPackages, ...newPackages] }),
        }, false);

        const body = createReadStream(archive);
        try {
            await request('Upload Store package ZIP', uploadUrl, {
                method: 'PUT',
                headers: { 'x-ms-blob-type': 'BlockBlob', 'Content-Type': 'application/zip', 'Content-Length': String(size) },
                body,
                duplex: 'half',
            }, false, 20 * 60_000);
        } finally {
            body.destroy();
        }
        await request('Commit Store submission', `${submissionUrl}/commit`, { method: 'POST', headers: authorization }, false);

        const accepted = ['PreProcessing', 'Certification', 'Release', 'PendingPublication', 'Publishing', 'Published'];
        for (let remaining = 18; remaining > 0; remaining--) {
            const { status } = await request<{ status: string }>('Check Store submission status', `${submissionUrl}/status`, { headers: authorization });
            if (accepted.includes(status)) {
                log(`Microsoft accepted submission ${id} (${status}). Track certification and publishing in Partner Center.`);
                return;
            }
            if (status !== 'CommitStarted' && status !== 'PendingCommit') {
                throw new Error(`Microsoft could not process submission ${id}. See its status in Partner Center.`);
            }
            if (remaining === 1) {
                warn(`Microsoft acknowledged the commit request for submission ${id}. The last reported status is ${status}. Check Partner Center for progress before retrying.`);
                return;
            }
            await wait(5_000);
        }
    } finally {
        await rm(scratch, { recursive: true, force: true });
    }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
    try {
        if (!process.argv[2]) throw new Error('Usage: node build/release/submit-microsoft-store.mts <package-directory>');
        await submitMicrosoftStore(process.argv[2], {
            warn: (message: string) => console.warn(process.env.GITHUB_ACTIONS === 'true' ? `::warning::${message}` : message),
        });
    } catch (error) {
        console.error(error instanceof Error ? error.message : String(error));
        process.exitCode = 1;
    }
}
