import { createPrivateKey, createPublicKey, sign } from 'node:crypto';
import { copyFile, cp, mkdir, mkdtemp, readFile, readdir, rename, rm, rmdir, stat, writeFile } from 'node:fs/promises';
import { basename, join, resolve } from 'node:path';
import { appImageTool, hostTarget, root, run, sha256, stage, verifyTools, writeChecksums } from './media-tools.mjs';

const config = await readFile(join(root, 'build/config.yml'), 'utf8');
const configVersion = /^(  version: ")([^"]+)(")/m;
export const version = readReleaseVersion(config);
const manifest = await readFile(join(root, 'build/windows/msix/app_manifest.xml'), 'utf8');
const identity = manifest.match(/<Identity Name="([^"]+)" Publisher="([^"]+)"/);
if (!identity) throw new Error('The MSIX manifest is missing the Store identity');
export const storeIdentity = { name: identity[1], publisher: identity[2] };
export const storePackageVersion = `${version}.0`;
export const windowsPackageName = arch => `VidButler-win-${arch}-${storePackageVersion}.msix`;
const linuxImageName = arch => `VidButler-linux-${releaseArch(arch)}-${version}.AppImage`;

function isReleaseVersion(value) {
    return typeof value === 'string' && /^[1-9]\d*\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/.test(value) &&
        value.split('.').every(part => Number(part) <= 65535);
}

function readReleaseVersion(contents) {
    const value = contents.match(configVersion)?.[2];
    if (!isReleaseVersion(value)) throw new Error('Set a three-part numeric release version in build/config.yml');
    return value;
}

function versionChange(base) {
    if (!/^(?:[a-f0-9]{40}|[a-f0-9]{64})$/.test(base)) throw new Error('Specify the previous commit SHA');
    const previousConfig = run('git', ['show', `${base}:build/config.yml`], {
        cwd: root, encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit'],
    });
    const previous = readReleaseVersion(previousConfig);
    const order = version.localeCompare(previous, 'en', { numeric: true });
    if (order < 0) throw new Error(`Release version ${version} is older than ${previous}`);
    return order === 0 ? 'unchanged' : 'increased';
}

async function bumpVersion(target) {
    const component = ['major', 'minor', 'patch'].indexOf(target);
    let next = target;
    if (component !== -1) {
        const parts = version.split('.').map(Number);
        parts[component]++;
        parts.fill(0, component + 1);
        next = parts.join('.');
    }
    if (!isReleaseVersion(next)) throw new Error('Use major, minor, patch, or a release version such as 6.0.1');

    const windowsVersion = `${next}.0`;
    const plistVersion = /(<key>CFBundle(?:Version|ShortVersionString)<\/key>\s*<string>)[^<]+(<\/string>)/g;
    const files = [
        ['build/darwin/Info.plist', plistVersion, next],
        ['build/darwin/Info.dev.plist', plistVersion, next],
        ['build/linux/nfpm/nfpm.yaml', /^(version: ")[^"]+(")/m, next],
        ['build/windows/info.json', /("(?:file_version|product_version|FileVersion|ProductVersion)": ")[^"]+(")/g, next],
        ['build/windows/wails.exe.manifest', /(<assemblyIdentity type="win32" name="com\.vidbutler\.app" version=")[^"]+(")/, windowsVersion],
        ['build/windows/msix/template.xml', /(<PackageInformation\b[^>]*\sVersion=")[^"]+(")/, windowsVersion],
    ];
    const updates = await Promise.all(files.map(async ([file, pattern, number]) => {
        const path = join(root, file);
        const contents = await readFile(path, 'utf8');
        if (contents.search(pattern) === -1) throw new Error(`Missing version field in ${file}`);
        return [path, contents.replace(pattern, (_, prefix, suffix) => prefix + number + suffix)];
    }));
    for (const [path, contents] of updates) {
        await writeFile(path, contents);
    }
    // Write the source version last so an interrupted bump can be retried.
    const updatedConfig = config.replace(configVersion, (_, prefix, _old, suffix) => prefix + next + suffix)
        .replace(/^(#   version: ")[^"]+(")/m, (_, prefix, suffix) => prefix + next + suffix);
    await writeFile(join(root, 'build/config.yml'), updatedConfig);
    console.log(`VidButler ${next} (Windows MSIX ${windowsVersion})`);
}

function releaseArch(arch) {
    if (arch === 'amd64') return 'x64';
    if (arch === 'arm64') return arch;
    throw new Error(`Unsupported architecture ${arch}`);
}

async function signMacTools(directory, target) {
    const verify = ['--verify', '--strict', '--all-architectures'];
    for (const name of ['yt-dlp', 'ffmpeg', 'ffprobe', 'deno']) {
        const path = join(directory, name);
        if (process.platform !== 'darwin') continue;
        try {
            run('codesign', [...verify, path], { stdio: 'ignore' });
        } catch {
            run('codesign', ['--force', '--sign', '-', '--timestamp=none', path]);
        }
        run('codesign', [...verify, path]);
    }
    await writeChecksums(directory, target);
}

async function packageMac(arch, bin) {
    const artifact = `VidButler-mac-${releaseArch(arch)}-${version}`;
    const app = join(bin, 'VidButler.app');
    const dmg = join(bin, 'VidButler.dmg');
    const out = join(bin, 'release');
    await mkdir(out, { recursive: true });
    run('codesign', ['--verify', '--strict', '--deep', '--all-architectures', app]);
    run('hdiutil', ['verify', dmg]);
    const mount = await mkdtemp(join(bin, 'mac-release-'));
    let mounted = false;
    try {
        run('hdiutil', ['attach', '-readonly', '-nobrowse', '-noautoopen', '-mountpoint', mount, dmg]);
        mounted = true;
        const bundle = join(mount, basename(app));
        run('codesign', ['--verify', '--strict', '--deep', '--all-architectures', bundle]);
        await verifyTools(join(bundle, 'Contents', 'Resources', 'tools'), `darwin-${arch}`);
    } finally {
        if (mounted) run('hdiutil', ['detach', mount]);
        await rmdir(mount).catch(error => {
            if (error.code !== 'ENOENT') throw error;
        });
    }
    await copyFile(dmg, join(out, `${artifact}.dmg`));
}

function updateSigningKey(publicKey, privateKey) {
    if (!publicKey || !privateKey) {
        throw new Error('Set updates.publicKey in build/config.yml and the VIDBUTLER_UPDATE_PRIVATE_KEY GitHub secret before preparing a release');
    }
    let key;
    try {
        key = createPrivateKey({ key: Buffer.from(privateKey, 'base64'), format: 'der', type: 'pkcs8' });
    } catch {
        throw new Error('VIDBUTLER_UPDATE_PRIVATE_KEY must be an Ed25519 PKCS#8 private key encoded as base64');
    }
    const { x } = createPublicKey(key).export({ format: 'jwk' });
    if (key.asymmetricKeyType !== 'ed25519' || Buffer.from(x, 'base64url').toString('base64') !== publicKey) {
        throw new Error('VIDBUTLER_UPDATE_PRIVATE_KEY does not match the Ed25519 key in build/config.yml');
    }
    return key;
}

async function signArtifact(path, key) {
    const { size } = await stat(path);
    if (size <= 0 || size > 2 ** 31) throw new Error(`Invalid update size for ${basename(path)}`);
    const digest = Buffer.from(await sha256(path), 'hex');
    return { size, digest: digest.toString('base64'), signature: sign(null, digest, key).toString('base64') };
}

export async function signedLinuxManifest(directory, publicKey, privateKey) {
    const key = updateSigningKey(publicKey, privateKey);
    const artifacts = [];
    for (const arch of ['amd64', 'arm64']) {
        const filename = linuxImageName(arch);
        artifacts.push({
            platform: 'linux', arch, filename, filetype: 'appimage',
            url: `https://github.com/Shawshank01/VidButler-GO/releases/download/v${version}/${filename}`,
            digestAlgo: 'sha256', signatureAlgo: 'ed25519',
            ...await signArtifact(join(directory, filename), key),
        });
    }
    return { schemaVersion: 1, version, artifacts };
}

export async function signedMacUpdateNotes(directory, publicKey, privateKey) {
    const key = updateSigningKey(publicKey, privateKey);
    const artifacts = {};
    for (const arch of ['amd64', 'arm64']) {
        const path = join(directory, `VidButler-mac-${releaseArch(arch)}-${version}.dmg`);
        artifacts[arch] = await signArtifact(path, key);
    }
    return `<!-- vidbutler-macos-update: ${JSON.stringify({ version, artifacts })} -->\n\n`;
}

async function makeAppx() {
    const sdk = join(process.env['ProgramFiles(x86)'] || 'C:/Program Files (x86)', 'Windows Kits', '10', 'bin');
    const dirs = await readdir(sdk).catch(() => []);
    const versions = dirs.filter(name => /^10\./.test(name)).sort((a, b) => b.localeCompare(a, undefined, { numeric: true }));
    for (const dir of versions) {
        for (const arch of process.arch === 'arm64' ? ['arm64', 'x64'] : ['x64']) {
            const path = join(sdk, dir, arch, 'MakeAppx.exe');
            if (await stat(path).then(file => file.isFile(), () => false)) return path;
        }
    }
    return 'MakeAppx.exe'; // Allows a Windows SDK developer prompt or custom tool location on PATH.
}

async function packageWindows(arch, bin) {
    const target = `windows-${arch}`;
    const msixArch = releaseArch(arch);
    if (process.platform !== 'win32') throw new Error('MSIX packaging requires the Windows SDK on Windows');
    const out = join(bin, 'store');
    await mkdir(out, { recursive: true });
    const scratch = await mkdtemp(join(bin, 'msix-'));
    const payload = join(scratch, 'payload');
    const name = windowsPackageName(msixArch);
    const packagePath = join(scratch, name);
    try {
        await stage(target, join(payload, 'tools'));
        await copyFile(join(bin, 'VidButler.exe'), join(payload, 'VidButler.exe'));
        await copyFile(join(root, 'LICENSE'), join(payload, 'LICENSE.txt'));
        await cp(join(root, 'build/windows/msix/Assets'), join(payload, 'Assets'), { recursive: true });
        const rendered = manifest.replace('@VERSION@', storePackageVersion).replace('@ARCH@', msixArch);
        await writeFile(join(payload, 'AppxManifest.xml'), rendered);
        const sdk = await makeAppx();
        run(sdk, ['pack', '/d', payload, '/p', packagePath]);
        const unpacked = join(scratch, 'unpacked');
        run(sdk, ['unpack', '/p', packagePath, '/d', unpacked]);
        if (await readFile(join(unpacked, 'AppxManifest.xml'), 'utf8') !== rendered) throw new Error('Unexpected packaged Store manifest');
        if (hostTarget === target) await verifyTools(join(unpacked, 'tools'), target);
        await rename(packagePath, join(out, name));
    } finally {
        await rm(scratch, { recursive: true, force: true });
    }
}

async function packageLinux(arch, bin) {
    const target = `linux-${arch}`;
    const tool = await appImageTool(target);
    const imageArch = arch === 'amd64' ? 'x86_64' : 'aarch64';
    const out = join(bin, 'release');
    await mkdir(out, { recursive: true });
    const scratch = await mkdtemp(join(bin, 'appimage-'));
    try {
        const icon = join(scratch, 'VidButler.png');
        await copyFile(join(root, 'build/appicon.png'), icon);
        const desktop = join(scratch, 'VidButler.desktop');
        run('wails3', ['generate', '.desktop', '-name', 'VidButler', '-exec', 'VidButler', '-icon', 'VidButler', '-categories', 'Utility;', '-outputfile', desktop]);
        // Reuse Wails' AppDir so the launcher and relocated WebKit files ship with the tools.
        run('wails3', ['generate', 'appimage', '-binary', join(bin, 'VidButler'), '-icon', icon,
            '-desktopfile', desktop, '-outputdir', scratch, '-builddir', join(scratch, 'build')]);
        const appDir = join(scratch, 'build', `vidbutler-${imageArch}.AppDir`);
        await stage(target, join(appDir, 'usr/bin/tools'));
        const icons = join(appDir, 'usr/share/vidbutler/icons');
        await mkdir(icons, { recursive: true });
        await copyFile(icon, join(icons, 'VidButler.png'));
        await copyFile(join(root, 'LICENSE'), join(appDir, 'LICENSE.txt'));
        const image = join(scratch, linuxImageName(arch));
        run(tool, ['--appimage-extract-and-run', '--no-appstream', '--comp', 'zstd', appDir, image], {
            cwd: scratch, env: { ...process.env, ARCH: imageArch },
        });
        run(image, ['--appimage-extract', 'usr/bin/tools/*'], { cwd: scratch });
        await verifyTools(join(scratch, 'squashfs-root/usr/bin/tools'), target);
        await rename(image, join(out, basename(image)));
    } finally {
        await rm(scratch, { recursive: true, force: true });
    }
}

async function renderCask(repository, tag, artifactDir) {
    if (!/^[\w.-]+\/[\w.-]+$/.test(repository) || tag !== `v${version}`) throw new Error('Invalid cask release repository or tag');
    const [arm, intel] = await Promise.all(['arm64', 'x64'].map(arch => sha256(join(artifactDir, `VidButler-mac-${arch}-${version}.dmg`))));
    const template = await readFile(join(root, 'build/release/vidbutler-go.rb.in'), 'utf8');
    return template.replaceAll('@REPOSITORY@', repository).replace('@VERSION@', version).replace('@ARM_SHA@', arm).replace('@INTEL_SHA@', intel);
}

if (import.meta.main) {
    const [command, arch, bin = 'bin', directory] = process.argv.slice(2);
    switch (command) {
        case 'version': console.log(version); break;
        case 'version-change': console.log(versionChange(arch)); break;
        case 'bump-version': await bumpVersion(arch ?? 'patch'); break;
        case 'check-tag':
            if (arch !== `v${version}`) throw new Error(`Tag ${arch} does not match app version ${version}`);
            break;
        case 'mac-tools': {
            const target = `darwin-${arch}`;
            const dir = resolve(bin);
            await stage(target, dir);
            await signMacTools(dir, target);
            await copyFile(join(root, 'LICENSE'), join(dir, '..', 'LICENSE.txt'));
            if (process.platform === 'darwin') {
                for (const key of ['CFBundleVersion', 'CFBundleShortVersionString']) {
                    run('plutil', ['-replace', key, '-string', version, join(dir, '..', '..', 'Info.plist')]);
                }
            }
            break;
        }
        case 'mac': await packageMac(arch, resolve(bin)); break;
        case 'linux-update-manifest':
        case 'mac-update-notes': {
            const publicKey = config.match(/^updates:\r?\n  publicKey: "([A-Za-z0-9+/=]+)"/m)?.[1];
            const signUpdate = command === 'mac-update-notes' ? signedMacUpdateNotes : signedLinuxManifest;
            const result = await signUpdate(resolve(arch), publicKey, process.env.VIDBUTLER_UPDATE_PRIVATE_KEY);
            process.stdout.write(typeof result === 'string' ? result : JSON.stringify(result, null, 2) + '\n');
            break;
        }
        case 'windows': await packageWindows(arch, resolve(bin)); break;
        case 'windows-info': {
            const info = JSON.parse(await readFile(join(root, 'build/windows/info.json'), 'utf8'));
            Object.assign(info.fixed, { file_version: version, product_version: version });
            Object.assign(info.info['0409'], { FileVersion: version, ProductVersion: version });
            process.stdout.write(JSON.stringify(info));
            break;
        }
        case 'linux': await packageLinux(arch, resolve(bin)); break;
        case 'cask': process.stdout.write(await renderCask(arch, bin, directory)); break;
        default: throw new Error('Unknown release packaging command');
    }
}
