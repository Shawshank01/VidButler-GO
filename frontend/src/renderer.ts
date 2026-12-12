const classicText = window.UiLanguage.text;

type RunCommandReply = import('./types/ipc.ts').InvokeResult<'run-command'>;
type AppUpdateCheck = import('./types/ipc.ts').InvokeResult<'check-app-update'>;
type ClassicSubtitle = import('./types/ipc.ts').InvokeResult<'list-subtitles'>['subtitles'][number];
type LegacyCommandReply = RunCommandReply | string | null | undefined;

interface ClassicRunFields {
    url: string;
    action: string;
    formatCode: string;
    browser: string;
    downloadFolder: string;
}

type ClassicRunInputs = { ok: true; values: ClassicRunFields } | { ok: false; error: string };

interface ConversionDisplay {
    success: boolean;
    cancelled?: boolean;
    message?: string;
    text?: string;
    tmpFiles?: string[];
    existingFiles?: string[];
    error?: string;
}

interface CleanupItem {
    value: string;
    label: string;
    checked: boolean;
    existing: boolean;
}

interface ConfirmModalOptions {
    title?: string;
    message?: string;
    confirmText?: string;
    cancelText?: string | null;
}

interface UpdateModalOptions extends ConfirmModalOptions {
    version?: string;
    sectionTitle?: string;
    status?: string;
    currentVersion?: string;
    latestVersion?: string;
    notes?: string;
    secondaryText?: string | null;
    duringDownload?: Promise<unknown>;
}

type UpdateModalResult = boolean | 'confirm' | 'secondary' | 'cancel';

function classicElement<T extends HTMLElement = HTMLElement>(id: string): T {
    const element = document.getElementById(id);
    if (!element) throw new Error(`Missing Classic control: ${id}`);
    return element as T;
}

function classicErrorMessage(error: unknown): string {
    if (error && typeof error === 'object' && 'message' in error && typeof error.message === 'string' && error.message) {
        return error.message;
    }
    return String(error);
}

console.log('renderer.js loaded! window.vidButler:', window.vidButler);

let progressHandler: (() => void) | null = null;
let activeProgressTitle = 'downloadProgress';
let activeProgressSuffix = '';

function formatClassicProgress(progress: string) {
    if (progress === 'detectingFormat') {
        return classicText('detectingFormat');
    }
    if (progress.startsWith('reencodingItem\t')) {
        const [, current = '', total = '', ...rest] = progress.split('\t');
        const file = rest.join('\t');
        activeProgressSuffix = current && total ? ` (${current}/${total})` : '';
        const container = document.getElementById('classicProgressBarContainer');
        const titleEl = document.getElementById('classicProgressTitle');
        const fill = document.getElementById('classicProgressBarFill');
        const percentEl = document.getElementById('classicProgressPercent');
        const statusEl = document.getElementById('classicProgressStatus');
        const etaEl = document.getElementById('classicProgressEta');
        if (container) container.style.display = 'block';
        if (titleEl) {
            window.UiLanguage.label(titleEl, activeProgressTitle);
            if (activeProgressSuffix) titleEl.textContent += activeProgressSuffix;
        }
        if (fill) fill.style.width = '0%';
        if (percentEl) percentEl.textContent = '0%';
        if (statusEl) statusEl.textContent = file;
        if (etaEl) etaEl.textContent = '';
        return classicText('reencodingItemProgress', { current, total, file });
    }
    return progress;
}

// Cache the format list output from "List Formats" to detect audio-only formats
const { isProgressLine, isExtractorOrNoiseLine } = window.LogClassification;

// Function to clean yt-dlp output by removing progress lines and intermediate noise,
// keeping only the final progress line when progress lines are present
function cleanYtDlpResult(result: string) {
    if (!result) return result;

    const lines = result.split(/[\r\n]+/);
    const filteredLines = [];
    let lastProgressLine = null;

    for (const line of lines) {
        const trimmed = line.trim();
        if (!trimmed) continue;

        if (isExtractorOrNoiseLine(trimmed)) {
            continue;
        }

        if (isProgressLine(trimmed)) {
            lastProgressLine = trimmed;
            continue;
        }

        if (lastProgressLine) {
            filteredLines.push(lastProgressLine);
            lastProgressLine = null;
        }
        filteredLines.push(trimmed);
    }

    if (lastProgressLine) {
        filteredLines.push(lastProgressLine);
    }

    return filteredLines.length > 0 ? filteredLines.join('\n') : result.trim();
}

window.chooseFolder = async function () {
    if (!window.vidButler) return;
    try {
        const folder = await window.vidButler.chooseFolder();
        if (folder) classicElement<HTMLInputElement>('downloadFolder').value = folder;
    } catch (error) {
        window.alert(classicText('errorDetail', { detail: classicErrorMessage(error) }));
    }
};

async function setupInitialDownloadFolder(path: unknown) {
    if (typeof path !== 'string' || !path || !window.vidButler) return;
    const choice = await showConfirmModal({
        title: classicText('welcome'),
        message: classicText('initialFolder', { path }),
        confirmText: classicText('createDefaultFolder'),
        secondaryText: classicText('selectExistingFolder')
    });
    const api = window.vidButler;
    try {
        const folder = await api.setupDownloadFolder(choice === true ? 'create' : choice === 'secondary' ? 'choose' : 'cancel');
        if (folder) classicElement<HTMLInputElement>('downloadFolder').value = folder;
    } catch (error) {
        window.alert(classicText('errorDetail', { detail: classicErrorMessage(error) }));
    }
}

let updateFlowActive = false;

window.checkUpdate = () => checkForAppUpdate();

async function checkForAppUpdate(onLaunch = false) {
    const api = window.vidButler;
    if (!api || updateFlowActive) return;
    updateFlowActive = true;
    const button = document.querySelector<HTMLButtonElement>('#checkUpdateBtn');
    let update: AppUpdateCheck | undefined;
    try {
        if (button && !onLaunch) {
            button.disabled = true;
            window.UiLanguage.label(button, 'checking');
        }
        update = await api.checkAppUpdate(onLaunch);
        if (onLaunch && !update.hasUpdate) return;
        if (update.error) throw new Error(update.message);
        if (!update.supported) return;

        const versions = { currentVersion: update.currentVersion, latestVersion: update.version };
        if (!update.hasUpdate) {
            await showUpdateModal({ ...versions, status: classicText('upToDate') });
            return;
        }

        if (!update.downloaded) {
            const choice = await showUpdateModal({
                ...versions,
                status: classicText('updateAvailable'),
                notes: update.releaseNotes,
                message: update.installSupported ? classicText('downloadUpdateQuestion') : '',
                confirmText: classicText(update.installSupported ? 'downloadUpdate' : 'openReleases'),
                secondaryText: update.installSupported ? classicText('openReleases') : null,
                cancelText: classicText('later')
            });
            if (choice === 'secondary' || (choice === true && !update.installSupported)) {
                await api.openExternal(update.releaseUrl);
                return;
            }
            if (choice !== 'confirm' || !update.version) return;

            const unsubscribe = api.onUpdateProgress(({ written, total }) => {
                if (total <= 0) return;
                const percent = Math.min(100, Math.floor(100 * written / total));
                const progress = document.querySelector<HTMLProgressElement>('#updateModalProgress');
                if (progress) progress.value = percent;
                const status = document.getElementById('updateModalStatus');
                if (status) status.textContent = classicText('updateProgress', { percent });
            });
            const download = api.downloadAppUpdate(update.version);
            try {
                await showUpdateModal({
                    ...versions, status: classicText('updateProgress', { percent: 0 }), duringDownload: download
                });
                await download;
            } finally {
                unsubscribe();
            }
        }

        const restart = await showUpdateModal({
            ...versions, status: classicText('updateDownloaded'), message: classicText('updateRestartQuestion'),
            confirmText: classicText('restartNow'), cancelText: classicText('later')
        });
        if (restart && update.version) await api.installAppUpdate(update.version);
    } catch (error) {
        if (onLaunch && !update?.hasUpdate) return;
        const open = await showUpdateModal({
            currentVersion: update?.currentVersion,
            status: classicText(update?.hasUpdate ? 'updateFailed' : 'updateCheckFailed'),
            message: update?.hasUpdate
                ? classicText('errorDetail', { detail: classicErrorMessage(error) })
                : classicText('updateCheckError', { detail: classicErrorMessage(error) }),
            confirmText: classicText(update?.releaseUrl ? 'openReleases' : 'close'),
            cancelText: update?.releaseUrl ? classicText('close') : null
        });
        if (open && update?.releaseUrl) await api.openExternal(update.releaseUrl);
    } finally {
        if (button && !onLaunch) {
            button.disabled = false;
            window.UiLanguage.label(button, 'checkUpdates');
        }
        updateFlowActive = false;
    }
}

// Validate form inputs before running any action
function validateRunInputs(): ClassicRunInputs {
    const url = classicElement<HTMLInputElement>('url').value.trim();
    const action = classicElement<HTMLSelectElement>('action').value;
    const formatCode = classicElement<HTMLInputElement>('formatCode').value.trim();
    const browser = classicElement<HTMLSelectElement>('browser').value.trim();
    const downloadFolder = classicElement<HTMLInputElement>('downloadFolder').value.trim();

    if (!url) {
        return { ok: false, error: classicText('missingVideoUrl') };
    }
    if (!['', 'brave', 'chrome', 'firefox', 'safari'].includes(browser)) {
        return { ok: false, error: classicText('invalidBrowser') };
    }
    if (!downloadFolder && action !== 'List Formats' && action !== 'Download Subtitles') {
        return { ok: false, error: classicText('missingFolder') };
    }
    if (action === 'Download (Custom Format)' && !formatCode) {
        return {
            ok: false,
            error: classicText('missingFormat')
        };
    }

    return {
        ok: true,
        values: { url, action, formatCode, browser, downloadFolder }
    };
}

// Manage cancel button UI state without cloning DOM nodes
function showCancelButton(onCancel: (() => void | Promise<void>) | null = null, readOnly = false) {
    const cancelActionControls = document.getElementById('cancelActionControls');
    const cancelActionBtn = document.getElementById('cancelActionBtn') as HTMLButtonElement | null;
    if (!cancelActionControls || !cancelActionBtn) return;

    cancelActionControls.style.display = 'block';
    cancelActionControls.dataset.readOnly = String(readOnly);
    cancelActionBtn.disabled = false;
    window.UiLanguage.label(cancelActionBtn, 'cancelAction');

    cancelActionBtn.onclick = async () => {
        cancelActionBtn.disabled = true;
        window.UiLanguage.label(cancelActionBtn, 'cancelling');
        if (onCancel) {
            await onCancel();
        } else {
            await window.vidButler.cancelCommand();
        }
    };
}

function hideCancelButton() {
    const cancelActionControls = document.getElementById('cancelActionControls');
    const cancelActionBtn = document.getElementById('cancelActionBtn') as HTMLButtonElement | null;
    if (cancelActionControls) cancelActionControls.style.display = 'none';
    if (cancelActionBtn) {
        cancelActionBtn.onclick = null;
        cancelActionBtn.disabled = false;
        window.UiLanguage.label(cancelActionBtn, 'cancelAction');
    }
}

// Classic mode progress bar from yt-dlp or ffmpeg stdout/stderr lines
function updateDownloadProgress(text: string, encodingTitle = activeProgressTitle) {
    const container = document.getElementById('classicProgressBarContainer');
    if (!container || !text) return;

    // Matches both yt-dlp download progress format and ffmpeg progress format:
    // e.g.: [download]  45.2% of ~145.2MiB at 32.4MiB/s ETA 00:03
    // e.g.: [ffmpeg] 45.2% of ~03:45 (01:42) at 2.4x (26KiB) ETA 00:32
    const match = text.match(/\[(download|ffmpeg)\]\s+([\d.]+)%(?:\s+of\s+([^\s]+))?(?:\s+\(([^)]+)\))?(?:\s+at\s+([^\s]+))?(?:\s+\(([^)]+)\))?(?:\s+ETA\s+([^\s\r\n]+))?/i);
    if (match) {
        container.style.display = 'block';
        const type = (match[1] || 'download').toLowerCase();
        const pct = parseFloat(match[2]);
        const sizeOrDur = match[3] || '';
        const processedTime = match[4] || '';
        const speed = match[5] || '';
        const sizeFallback = match[6] || '';
        const eta = match[7] || '';

        const titleEl = document.getElementById('classicProgressTitle');
        const fill = document.getElementById('classicProgressBarFill');
        const percentEl = document.getElementById('classicProgressPercent');
        const statusEl = document.getElementById('classicProgressStatus');
        const etaEl = document.getElementById('classicProgressEta');

        if (titleEl) {
            window.UiLanguage.label(titleEl, type === 'ffmpeg' ? encodingTitle : 'downloadProgress');
            if (type === 'ffmpeg' && activeProgressSuffix) {
                titleEl.textContent += activeProgressSuffix;
            }
        }

        if (fill) fill.style.width = Math.min(100, Math.max(0, pct)) + '%';
        if (percentEl) percentEl.textContent = pct.toFixed(1) + '%';
        if (statusEl) {
            let statusText = '';
            if (processedTime && sizeOrDur) {
                statusText = `${processedTime} / ${sizeOrDur.replace(/^~/, '')}`;
            } else if (sizeOrDur) {
                statusText = sizeOrDur;
            }
            if (sizeFallback && !statusText.includes(sizeFallback)) {
                statusText += (statusText ? ' • ' : '') + sizeFallback;
            }
            if (speed) {
                statusText += (statusText ? ' • ' : '') + speed;
            }
            statusEl.textContent = statusText;
        }
        if (etaEl) {
            etaEl.textContent = eta ? classicText('eta', { time: eta }) : '';
        }
    }
}

function resetDownloadProgress() {
    activeProgressSuffix = '';
    const container = document.getElementById('classicProgressBarContainer');
    if (container) {
        container.style.display = 'none';
        const fill = document.getElementById('classicProgressBarFill');
        if (fill) fill.style.width = '0%';
        const percentEl = document.getElementById('classicProgressPercent');
        if (percentEl) percentEl.textContent = '0%';
        const statusEl = document.getElementById('classicProgressStatus');
        if (statusEl) statusEl.textContent = '';
        const etaEl = document.getElementById('classicProgressEta');
        if (etaEl) etaEl.textContent = '';
        const titleEl = document.getElementById('classicProgressTitle');
        if (titleEl) window.UiLanguage.label(titleEl, 'downloadProgress');
    }
}

// Render status banner with CSS classes
function renderStatusBanner(status: 'success' | 'error' | 'cancelled', message: string) {
    const outputElement = document.getElementById('output');
    if (!outputElement) return;

    const banner = document.createElement('div');
    banner.className = `completion-hint ${status}`;
    banner.textContent = message;
    outputElement.appendChild(banner);
}

// Extract video ID from URL supporting YouTube, TikTok, Twitter/X, Instagram, Bilibili, Reddit, and generic platforms
// Handle format list result and automatically transition UI
function handleFormatListSelection(result: string, isCancelled: boolean, isError: boolean) {

    if (!isCancelled && !isError) {
        const actionSelect = document.getElementById('action') as HTMLSelectElement | null;
        if (actionSelect) {
            actionSelect.value = 'Download (Custom Format)';
            updateFormatCodeVisibility();
            actionSelect.dispatchEvent(new Event('change'));
            const formatCodeInput = document.getElementById('formatCode') as HTMLInputElement | null;
            if (formatCodeInput) {
                formatCodeInput.focus();
            }
        }
    }
}

// URLs for macOS Files & Folders privacy settings pane
const MAC_PRIVACY_FILES_AND_FOLDERS_URL =
    'x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_FilesAndFolders';
const MAC_PRIVACY_FILES_AND_FOLDERS_LEGACY_URL =
    'x-apple.systempreferences:com.apple.preference.security?Privacy_FilesAndFolders';

// Check if running on macOS
function isMacOS() {
    return (
        window.vidButler?.platform === 'darwin' ||
        (typeof navigator !== 'undefined' && /Mac/i.test(navigator.platform || navigator.userAgent))
    );
}

// Check if an error message/output represents a macOS cookie permission failure
function isCookiePermissionError(errorMessage?: unknown, outputText?: unknown) {
    const text = `${errorMessage || ''}\n${outputText || ''}`;
    return (
        /could not find [a-z0-9_-]+ cookies database/i.test(text) ||
        (/cookies/i.test(text) && (/operation not permitted/i.test(text) || /permission denied/i.test(text)))
    );
}

// Open macOS Files & Folders settings via shell.openExternal
async function openFilesAndFoldersSettings() {
    if (window.vidButler?.openFilesAndFoldersSettings) {
        await window.vidButler.openFilesAndFoldersSettings();
    } else if (window.vidButler?.openExternal) {
        const opened = await window.vidButler.openExternal(MAC_PRIVACY_FILES_AND_FOLDERS_URL);
        if (!opened) {
            await window.vidButler.openExternal(MAC_PRIVACY_FILES_AND_FOLDERS_LEGACY_URL);
        }
    }
}

// Handle cookie permission error on macOS by displaying an in-app confirmation dialog
async function handleCookiePermissionError(browserName: string) {
    if (!isMacOS()) return false;

    const browserLabel = browserName
        ? browserName.charAt(0).toUpperCase() + browserName.slice(1)
        : 'browser';

    const confirmed = await showConfirmModal({
        title: classicText('cookiePermission'),
        message: classicText('cookiePermissionDetail', { browser: browserLabel }),
        confirmText: classicText('openSystemSettings'),
        cancelText: classicText('cancel')
    });

    if (confirmed) {
        await openFilesAndFoldersSettings();
    }
    return true;
}

// Handle optional re-encode workflow following download
async function handleReEncodePrompt({ downloadFolder, commandLine, cleanResult, reencodeFiles }: { downloadFolder: string; commandLine: string; cleanResult: string; reencodeFiles: string[] }): Promise<boolean> {
    if (reencodeFiles.length === 0) {
        return false;
    }
    const isPlaylist = reencodeFiles.length > 1;
    const shouldReEncode = await showConfirmModal({
        title: isPlaylist
            ? classicText('reencodePlaylistTitle', { count: reencodeFiles.length })
            : classicText('reencodeTitle'),
        message: isPlaylist
            ? classicText('reencodePlaylistDetail', { count: reencodeFiles.length })
            : classicText('reencodeDetail'),
        confirmText: isPlaylist
            ? classicText('reencodeAll', { count: reencodeFiles.length })
            : classicText('reencode'),
        cancelText: classicText('skip')
    });

    if (!shouldReEncode) {
        classicElement('output').textContent +=
            '\n\n' + classicText(isPlaylist ? 'reencodePlaylistSkipped' : 'reencodeSkipped');
        return false;
    }

    classicElement('output').textContent +=
        '\n\n' + classicText('reencoding') + '\n';

    showCancelButton();
    resetDownloadProgress();
    activeProgressTitle = 'reencodingProgress';
    const titleEl = document.getElementById('classicProgressTitle');
    if (titleEl) window.UiLanguage.label(titleEl, 'reencodingProgress');

    try {
        const reEncodeResult = (isPlaylist
            ? await window.vidButler.reEncodeFiles(downloadFolder, reencodeFiles)
            : await window.vidButler.reEncodeToMp4(downloadFolder, reencodeFiles[0])) as ConversionDisplay | string;
        const res: ConversionDisplay = typeof reEncodeResult === 'string'
            ? (() => { try { return JSON.parse(reEncodeResult); } catch { return { success: false, message: reEncodeResult, tmpFiles: [] }; } })()
            : reEncodeResult;

        const messageText = res.message || res.text || '';
        if (res.cancelled) {
            classicElement('output').textContent = messageText
                ? `${commandLine}\n${cleanResult}\n${messageText}\n\n${classicText('actionCancelled')}`
                : `${commandLine}\n${cleanResult}\n\n${classicText('actionCancelled')}`;
        } else {
            classicElement('output').textContent = `${commandLine}\n${cleanResult}\n${messageText}`;
        }

        const cleanupItems = buildCleanupItems(res.tmpFiles, res.existingFiles);
        if (cleanupItems.length > 0) {
            const filesToDelete = await showCleanupModal(
                classicText('cleanupEncode'),
                cleanupItems
            );
            if (filesToDelete.length > 0) {
                await window.vidButler.deleteTemporaryFiles(filesToDelete);
                classicElement('output').textContent += '\n\n' + classicText('temporaryFilesDeleted');
            }
        }

        if (res.cancelled) {
            renderStatusBanner('cancelled', '❌ ' + classicText('encodeCancelled'));
            resetDownloadProgress();
        } else if (res.success) {
            renderStatusBanner('success', '✅ ' + classicText('encodeDone'));
            const fill = document.getElementById('classicProgressBarFill');
            if (fill) fill.style.width = '100%';
            const percentEl = document.getElementById('classicProgressPercent');
            if (percentEl) percentEl.textContent = '100%';
        } else {
            renderStatusBanner('error', '❌ ' + classicText('encodeFailed'));
            resetDownloadProgress();
        }
    } catch (reEncodeError) {
        classicElement('output').textContent +=
            '\n' + classicText('encodeError', { detail: classicErrorMessage(reEncodeError) });
        renderStatusBanner('error', '❌ ' + classicText('encodeFailed'));
        resetDownloadProgress();
    } finally {
        activeProgressSuffix = '';
        hideCancelButton();
    }
    return true;
}

window.runCommand = async function () {
    const validation = validateRunInputs();
    if (!validation.ok) {
        classicElement('output').textContent = validation.error;
        return;
    }

    const { url, action, formatCode, browser, downloadFolder } = validation.values;

    if (action === 'Download Subtitles') {
        await handleSubtitleDownload(url, browser, downloadFolder);
        return;
    }
    if (action === 'Download & Add Hardsub') {
        await handleHardsubAction(url, browser, downloadFolder);
        return;
    }

    if (progressHandler) {
        progressHandler();
    }

    const isFormatList = action === 'List Formats';
    const operation = isFormatList ? 'formats' : action === 'Download Thumbnail' ? 'thumbnail' : action === 'Download & Re-encode as high quality MP4 (H.264/AAC)' ? 'download-to-reencode' : 'download';
    const actionLabel = classicElement<HTMLSelectElement>('action').selectedOptions[0]?.textContent?.trim() || action;
    const commandLine = `${classicText('runningCommand')} yt-dlp · ${actionLabel}`;
    const outputElement = classicElement('output');

    activeProgressTitle = 'encodingProgress';
    activeProgressSuffix = '';
    progressHandler = window.vidButler.onProgress((progress) => {
        const status = formatClassicProgress(progress);
        outputElement.textContent = commandLine + '\n' + status;
        updateDownloadProgress(progress);
    });

    outputElement.textContent = commandLine + '\n';


    resetDownloadProgress();
    showCancelButton(isFormatList ? async () => { await window.vidButler.cancelClassicQuery(); } : null, isFormatList);

    try {
        const rawResult = await window.vidButler.runCommand(operation, url, action === 'Download (Custom Format)' ? formatCode : '') as LegacyCommandReply;
        const res = typeof rawResult === 'object' && rawResult !== null
            ? rawResult
            : {
                success: !(rawResult || '').includes('Process exited with code') &&
                    !(rawResult || '').includes('ERROR:') &&
                    !(rawResult || '').startsWith('Error:'),
                cancelled: (rawResult || '').includes('cancelled by user'),
                output: rawResult || '',
                error: (rawResult || '').includes('ERROR:') ? rawResult : ''
            };

        const resultOutput = res.output || '';
        const isCancelled = res.cancelled;
        const isError = !res.success && !isCancelled;
        const cleanResult = isFormatList ? resultOutput.trim() : cleanYtDlpResult(resultOutput);
        outputElement.textContent = isCancelled && !cleanResult
            ? `${commandLine}\n${classicText('actionCancelled')}`
            : `${commandLine}\n${cleanResult}`;

        let handledReEncode = false;
        if (isFormatList) {
            handleFormatListSelection(resultOutput, isCancelled, isError);
        } else if (
            action === 'Download & Re-encode as high quality MP4 (H.264/AAC)' &&
            downloadFolder &&
            !isCancelled &&
            !isError
        ) {
            const reencodeFiles = typeof rawResult === 'object' && rawResult
                ? (Array.isArray(rawResult.reencodeFiles) && rawResult.reencodeFiles.length > 0
                    ? rawResult.reencodeFiles
                    : (rawResult.reencodeFile ? [rawResult.reencodeFile] : []))
                : (cleanResult.trim() ? [cleanResult.trim()] : []);
            handledReEncode = await handleReEncodePrompt({ downloadFolder, commandLine, cleanResult, reencodeFiles });
        }

        if (isError && isCookiePermissionError(res.error, res.output)) {
            renderStatusBanner('error', '❌ ' + classicText('cookiePermissionStatus'));
            await handleCookiePermissionError(browser);
        } else if (!isFormatList && !handledReEncode) {
            if (isCancelled) {
                renderStatusBanner('cancelled', '❌ ' + classicText('downloadCancelled'));
                resetDownloadProgress();
            } else if (isError) {
                renderStatusBanner('error', '❌ ' + classicText('downloadFailed'));
                resetDownloadProgress();
            } else {
                renderStatusBanner('success', '✅ ' + classicText('downloadDone'));
                const fill = document.getElementById('classicProgressBarFill');
                if (fill && fill.style.width !== '0%') {
                    fill.style.width = '100%';
                    const percentEl = document.getElementById('classicProgressPercent');
                    if (percentEl) percentEl.textContent = '100%';
                }
            }
        }
    } catch (e) {
        outputElement.textContent += '\n' + classicText('errorDetail', { detail: classicErrorMessage(e) });
        resetDownloadProgress();
        if (isCookiePermissionError(classicErrorMessage(e), '')) {
            renderStatusBanner('error', '❌ ' + classicText('cookiePermissionStatus'));
            await handleCookiePermissionError(browser);
        } else if (!isFormatList) {
            renderStatusBanner('error', '❌ ' + classicText('downloadFailed'));
        }
    } finally {
        hideCancelButton();
    }
};

// Show/hide Format Code field depending on action
function updateFormatCodeVisibility() {
    const action = classicElement<HTMLSelectElement>('action').value;
    const formatGroup = document.getElementById('formatCodeGroup');
    const codecGroup = document.getElementById('codecGroup');
    const subtitlePositionGroup = document.getElementById('subtitlePositionGroup');

    if (formatGroup) {
        formatGroup.style.display = action === 'Download (Custom Format)' ? '' : 'none';
    }
    const isHardsub = action === 'Download & Add Hardsub';
    if (codecGroup) {
        codecGroup.style.display = isHardsub ? '' : 'none';
    }
    if (subtitlePositionGroup) {
        subtitlePositionGroup.style.display = isHardsub ? '' : 'none';
    }
}

// Handle subtitle download workflow
async function handleSubtitleDownload(url: string, browser: string, downloadFolder: string) {
    const output = classicElement('output');

    if (!downloadFolder) {
        output.textContent = classicText('missingFolder');
        return;
    }

    output.textContent = classicText('fetchingSubtitles');

    try {
        const proxyUrl = window.SharedContext.getProxyUrl();
        const result = await window.vidButler.listSubtitles(url, browser, proxyUrl);

        if (result.error) {
            output.textContent = classicText('listSubtitlesError', { detail: result.message });
            if (isCookiePermissionError(result.message)) {
                renderStatusBanner('error', '❌ ' + classicText('cookiePermissionStatus'));
                await handleCookiePermissionError(browser);
            }
            return;
        }

        if (!result.subtitles || result.subtitles.length === 0) {
            output.textContent = classicText('noSubtitles');
            return;
        }

        const selectedSubtitle = await showSubtitleModal(result.subtitles, result.isAutoGenerated);
        if (!selectedSubtitle) {
            output.textContent = classicText('subtitleDownloadCancelled');
            return;
        }

        output.textContent = classicText('downloadingSubtitle', { name: selectedSubtitle.name, code: selectedSubtitle.code });

        const commandLine = classicText('downloadingSubtitle', { name: selectedSubtitle.name, code: selectedSubtitle.code });
        output.textContent = commandLine + '\n';

        if (progressHandler) {
            progressHandler();
        }

        progressHandler = window.vidButler.onProgress((progress) => {
            output.textContent = commandLine + '\n' + progress;
        });

        showCancelButton();

        try {
            const res = await window.vidButler.downloadSubtitle(url, selectedSubtitle.code, selectedSubtitle.type);

            const cleanResult = cleanYtDlpResult(res.output);

            if (res.cancelled) {
                output.textContent = classicText('subtitleDownloadCancelled');
                renderStatusBanner('cancelled', '❌ ' + classicText('downloadCancelled'));
            } else if (res.errorKind === 'subtitle_unavailable') {
                output.textContent = classicText('noSubtitles');
            } else if (!res.success) {
                output.textContent = `${commandLine}\n${res.error || res.output || classicText('subtitleDownloadFailed')}`;
                if (isCookiePermissionError(res.error, res.output)) {
                    renderStatusBanner('error', '❌ ' + classicText('cookiePermissionStatus'));
                    await handleCookiePermissionError(browser);
                } else {
                    renderStatusBanner('error', '❌ ' + classicText('downloadFailed'));
                }
            } else {
                output.textContent = cleanResult
                    ? `${commandLine}\n${cleanResult}`
                    : `${commandLine}\nLanguage: ${selectedSubtitle.name} (${selectedSubtitle.code})\nFolder: ${downloadFolder}`;
                renderStatusBanner('success', '✅ ' + classicText('subtitleDownloaded', { name: selectedSubtitle.name, code: selectedSubtitle.code }));
            }
        } finally {
            hideCancelButton();
        }
    } catch (error) {
        output.textContent = classicText('errorDetail', { detail: classicErrorMessage(error) });
        if (isCookiePermissionError(classicErrorMessage(error))) {
            renderStatusBanner('error', '❌ ' + classicText('cookiePermissionStatus'));
            await handleCookiePermissionError(browser);
        } else {
            renderStatusBanner('error', '❌ ' + classicText('downloadFailed'));
        }
    }
}

// Handle hardsub action workflow
async function handleHardsubAction(url: string, browser: string, downloadFolder: string) {
    const output = classicElement('output');
    const codec = classicElement<HTMLSelectElement>('codec').value;
    const subtitlePosition = (document.getElementById('subtitlePosition') as HTMLSelectElement | null)?.value || 'bottom';

    if (!downloadFolder) {
        output.textContent = classicText('missingFolder');
        return;
    }

    if (progressHandler) {
        progressHandler();
    }

    progressHandler = window.vidButler.onProgress((progress) => {
        output.textContent = progress;
        updateDownloadProgress(progress, 'hardsubProgress');
    });

    output.textContent = classicText('fetchingSubtitles');

    try {
        const proxyUrl = window.SharedContext.getProxyUrl();
        const result = await window.vidButler.listSubtitles(url, browser, proxyUrl);

        if (result.error) {
            output.textContent = classicText('listSubtitlesError', { detail: result.message });
            if (isCookiePermissionError(result.message)) {
                renderStatusBanner('error', '❌ ' + classicText('cookiePermissionStatus'));
                await handleCookiePermissionError(browser);
            }
            return;
        }

        if (!result.subtitles || result.subtitles.length === 0) {
            output.textContent = classicText('noSubtitles');
            return;
        }

        const selectedSubtitle = await showSubtitleModal(result.subtitles, result.isAutoGenerated);
        if (!selectedSubtitle) {
            output.textContent = classicText('subtitleSelectionCancelled');
            return;
        }

        output.textContent = classicText('subtitleSelected', { name: selectedSubtitle.name, code: selectedSubtitle.code });
        showCancelButton();
        resetDownloadProgress();

        try {
            const rawHardsubResult = await window.vidButler.downloadWithHardsub({
                url,
                browser,
                downloadFolder,
                subtitleLang: selectedSubtitle.code,
                subtitleType: selectedSubtitle.type,
                codec,
                subtitlePosition,
                proxy: proxyUrl
            }) as ConversionDisplay | string;

            const res: ConversionDisplay = typeof rawHardsubResult === 'object' && rawHardsubResult !== null
                ? rawHardsubResult
                : (() => {
                    try {
                        return JSON.parse(rawHardsubResult);
                    } catch {
                        return {
                            success: (rawHardsubResult || '').includes('completed') || (rawHardsubResult || '').includes('Saved as'),
                            cancelled: (rawHardsubResult || '').includes('cancelled by user'),
                            message: rawHardsubResult || '',
                            tmpFiles: []
                        };
                    }
                })();

            const messageText = res.message || res.text || '';
            output.textContent = res.cancelled && !messageText ? classicText('actionCancelled') : messageText;

            const cleanupItems = buildCleanupItems(res.tmpFiles, res.existingFiles);
            if (cleanupItems.length > 0) {
                const filesToDelete = await showCleanupModal(
                    classicText('cleanupHardsub'),
                    cleanupItems
                );
                if (filesToDelete.length > 0) {
                    await window.vidButler.deleteTemporaryFiles(filesToDelete);
                }
            }

            if (res.cancelled) {
                renderStatusBanner('cancelled', '❌ ' + classicText('hardsubCancelled'));
                resetDownloadProgress();
            } else if (res.success) {
                renderStatusBanner('success', '✅ ' + classicText('hardsubDone'));
                const fill = document.getElementById('classicProgressBarFill');
                if (fill) fill.style.width = '100%';
                const percentEl = document.getElementById('classicProgressPercent');
                if (percentEl) percentEl.textContent = '100%';
            } else {
                if (isCookiePermissionError(res.message, res.error)) {
                    renderStatusBanner('error', '❌ ' + classicText('cookiePermissionStatus'));
                    await handleCookiePermissionError(browser);
                } else {
                    renderStatusBanner('error', '❌ ' + classicText('hardsubFailed'));
                }
                resetDownloadProgress();
            }
        } finally {
            hideCancelButton();
        }
    } catch (error) {
        const message = classicErrorMessage(error);
        if ((error && typeof error === 'object' && 'cancelled' in error && error.cancelled) || message.includes('cancelled by user')) {
            output.textContent = classicText('actionCancelled');
            renderStatusBanner('cancelled', '❌ ' + classicText('hardsubCancelled'));
        } else {
            output.textContent = classicText('errorDetail', { detail: classicErrorMessage(error) });
            if (isCookiePermissionError(classicErrorMessage(error))) {
                renderStatusBanner('error', '❌ ' + classicText('cookiePermissionStatus'));
                await handleCookiePermissionError(browser);
            } else {
                renderStatusBanner('error', '❌ ' + classicText('hardsubFailed'));
            }
        }
        resetDownloadProgress();
    }
}

// Show subtitle selection modal and return selected subtitle
function showSubtitleModal(subtitles: ClassicSubtitle[], isAutoGenerated = false) {
    return new Promise<ClassicSubtitle | null>((resolve) => {
        const modal = classicElement('subtitleModal');
        const subtitleList = classicElement('subtitleList');
        const cancelBtn = classicElement('cancelSubtitleBtn');

        // Clear previous list
        subtitleList.replaceChildren();

        // Add warning banner if auto-translated
        if (isAutoGenerated) {
            const warning = document.createElement('div');
            warning.style.padding = '10px';
            warning.style.marginBottom = '10px';
            warning.style.backgroundColor = '#fff3cd';
            warning.style.border = '1px solid #ffc107';
            warning.style.borderRadius = '4px';
            warning.style.color = '#856404';
            const title = document.createElement('strong');
            title.textContent = classicText('autoSubtitles');
            warning.append('ℹ️ ', title, document.createElement('br'), classicText('autoSubtitlesDetail'));
            subtitleList.appendChild(warning);
        }

        // Populate subtitle list
        subtitles.forEach((sub) => {
            const item = document.createElement('div');
            item.className = 'subtitle-item';
            item.textContent = `${sub.name} (${sub.code})`;
            item.addEventListener('click', () => {
                modal.style.display = 'none';
                resolve(sub);
            });
            subtitleList.appendChild(item);
        });

        // Handle cancel
        const handleCancel = () => {
            modal.style.display = 'none';
            resolve(null);
        };

        cancelBtn.onclick = handleCancel;

        // Show modal
        modal.style.display = 'flex';
    });
}

// Initialise and bind change handler
document.addEventListener('DOMContentLoaded', async () => {
    const chooseFolderBtn = document.getElementById('chooseFolderBtn');
    if (chooseFolderBtn) chooseFolderBtn.addEventListener('click', () => window.chooseFolder());

    const runCommandBtn = document.getElementById('runCommandBtn');
    if (runCommandBtn) runCommandBtn.addEventListener('click', () => window.runCommand());

    const checkUpdateBtn = document.getElementById('checkUpdateBtn');
    if (checkUpdateBtn) checkUpdateBtn.addEventListener('click', () => window.checkUpdate());

    const actionSelect = document.getElementById('action') as HTMLSelectElement | null;
    if (actionSelect) {
        actionSelect.addEventListener('change', updateFormatCodeVisibility);
        updateFormatCodeVisibility();
    }

    const proxyToggle = document.getElementById('proxyEnabled') as HTMLInputElement | null;
    const proxyType = document.getElementById('proxyType') as HTMLSelectElement | null;
    const proxyInput = document.getElementById('proxyAddress') as HTMLTextAreaElement | null;
    const browserEl = document.getElementById('browser') as HTMLSelectElement | null;
    if (window.vidButler?.platform !== 'darwin') {
        browserEl?.querySelector('option[value="safari"]')?.remove();
    }

    // Restore persisted user settings
    let saved: Record<string, unknown> = {};
    if (window.vidButler?.getSettings) {
        try {
            saved = await window.vidButler.getSettings();

            // Browser for Cookies
            if (browserEl && typeof saved.browser === 'string'
                && Array.from(browserEl.options).some((option) => option.value === saved.browser)) {
                browserEl.value = saved.browser;
            }

            // Download folder
            const folderEl = document.getElementById('downloadFolder') as HTMLInputElement | null;
            if (folderEl && typeof saved.downloadFolder === 'string' && saved.downloadFolder) {
                folderEl.value = saved.downloadFolder;
            }

            if (proxyToggle && typeof saved.proxyEnabled === 'boolean') {
                proxyToggle.checked = saved.proxyEnabled;
            }
            if (proxyType) proxyType.value = saved.proxyType === 'http' ? 'http' : 'socks5';
            if (proxyInput && typeof saved.proxyAddress === 'string') {
                proxyInput.value = saved.proxyAddress.replace(/[\r\n]/g, '');
            }

            // Subtitle Position
            const subtitlePosSaved = document.getElementById('subtitlePosition') as HTMLSelectElement | null;
            if (subtitlePosSaved && typeof saved.subtitlePosition === 'string') {
                subtitlePosSaved.value = saved.subtitlePosition;
            }
        } catch (e) {
            console.warn('Could not load saved settings:', e);
        }
    }

    window.UiLanguage.restore(saved);
    const initialFolderSetup = setupInitialDownloadFolder(saved.initialDownloadFolder);
    window.vidButler?.onClassicConfirm?.(async (req) => {
        try {
            if (req.kind === 'playlist') {
                const countText = req.knownTotal === false ? `${req.count}+` : String(req.count);
                const header = req.title ? `${req.title}\n\n` : '';
                const isFormats = req.action === 'formats';
                const isThumbnail = req.action === 'thumbnail';
                const title = classicText(
                    isFormats ? 'playlistFormatsTitle' : isThumbnail ? 'playlistThumbnailTitle' : 'playlistDownloadTitle'
                );
                const detailKey = isFormats
                    ? 'playlistFormatsDetail'
                    : isThumbnail
                        ? 'playlistThumbnailDetail'
                        : 'playlistDownloadDetail';
                const confirmKey = isFormats ? 'playlistListAll' : 'playlistDownloadAll';
                const choice = await showConfirmModal({
                    title,
                    message: header + classicText(detailKey, { count: countText }),
                    confirmText: classicText(confirmKey, { count: countText }),
                    secondaryText: classicText('playlistFirstOnly'),
                    cancelText: classicText('cancel')
                });
                const reply = choice === true ? 'all' : choice === 'secondary' ? 'first' : 'cancel';
                await window.vidButler?.confirmClassicChoice(req.requestId, reply);
                return;
            }
            const approved = await showConfirmModal({
                title: classicText('replaceTitle'),
                message: classicText('replaceDetail', { file: req.file }),
                confirmText: classicText('replace'),
                cancelText: classicText('cancel')
            });
            await window.vidButler?.confirmClassic(req.requestId, approved);
        } catch (error) {
            console.error(error);
            try {
                if (req.kind === 'playlist') {
                    await window.vidButler?.confirmClassicChoice(req.requestId, 'cancel');
                } else {
                    await window.vidButler?.confirmClassic(req.requestId, false);
                }
            } catch {
            }
        }
    });

    // Persist settings on change
    if (browserEl) {
        browserEl.addEventListener('change', () => {
            window.vidButler?.setSettings({ browser: browserEl.value }).catch(console.error);
        });
    }

    // Subtitle Position persistence
    const subtitlePosEl = document.getElementById('subtitlePosition') as HTMLSelectElement | null;
    if (subtitlePosEl) {
        subtitlePosEl.addEventListener('change', () => {
            window.vidButler?.setSettings({ subtitlePosition: subtitlePosEl.value }).catch(console.error);
        });
    }

    if (proxyToggle && proxyType && proxyInput) {
        const updateProxyFields = () => {
            proxyType.disabled = !proxyToggle.checked;
            proxyInput.disabled = !proxyToggle.checked;
        };
        updateProxyFields();
        proxyToggle.addEventListener('change', () => {
            updateProxyFields();
            window.vidButler?.setSettings({ proxyEnabled: proxyToggle.checked }).catch(console.error);
        });
        proxyType.addEventListener('change', () => {
            window.vidButler?.setSettings({ proxyType: proxyType.value }).catch(console.error);
        });
        // Wrap the display without allowing line breaks in the endpoint itself.
        proxyInput.addEventListener('beforeinput', (event) => {
            if (event.inputType === 'insertLineBreak') event.preventDefault();
        });
        proxyInput.addEventListener('input', () => {
            if (proxyInput.value.includes('\n')) {
                proxyInput.value = proxyInput.value.replace(/\n/g, '');
            }
        });
        proxyInput.addEventListener('change', () => {
            window.vidButler?.setSettings({ proxyAddress: proxyInput.value.trim() }).catch(console.error);
        });
    }

    // App Info / About modal setup
    const appInfoBtn = document.getElementById('appInfoBtn');
    const appInfoModal = document.getElementById('appInfoModal');
    const appInfoCloseBtn = document.getElementById('appInfoCloseBtn');
    const appInfoDoneBtn = document.getElementById('appInfoDoneBtn');
    const checkDependenciesBtn = document.getElementById('checkDependenciesBtn') as HTMLButtonElement | null;
    const deleteLocalDataBtn = document.getElementById('deleteLocalDataBtn') as HTMLButtonElement | null;
    const depCheckResult = document.getElementById('depCheckResult');
    const appInfoDeveloperLink = document.querySelector<HTMLAnchorElement>('#appInfoDeveloper');
    const appInfoGithubLink = document.querySelector<HTMLAnchorElement>('#appInfoGithubLink');

    for (const link of [appInfoDeveloperLink, appInfoGithubLink]) {
        link?.addEventListener('click', (e) => {
            e.preventDefault();
            if (link.href && window.vidButler?.openExternal) {
                void window.vidButler.openExternal(link.href);
            }
        });
    }

    deleteLocalDataBtn?.addEventListener('click', async () => {
        if (!depCheckResult) return;
        deleteLocalDataBtn.disabled = true;
        try {
            const result = await window.vidButler.deleteLocalData();
            if (result.ok || result.cancelled) return;
            depCheckResult.textContent = result.error ?? '';
        } catch {
            depCheckResult.textContent = classicText('deleteLocalDataFailed');
        } finally {
            deleteLocalDataBtn.disabled = false;
        }
        depCheckResult.style.display = 'block';
    });

    async function loadAppInfo() {
        if (!window.vidButler?.getAppInfo) return;
        try {
            const info = await window.vidButler.getAppInfo();
            if (info) {
                const titleEl = document.getElementById('appInfoTitle');
                if (titleEl && info.name) titleEl.textContent = info.name;
                const versionBadge = document.getElementById('appInfoVersion');
                if (versionBadge && info.version) versionBadge.textContent = `v${info.version}`;
                const updateVerBadge = document.getElementById('updateModalVersion');
                if (updateVerBadge && info.version) updateVerBadge.textContent = `v${info.version}`;
                if (appInfoDeveloperLink) {
                    appInfoDeveloperLink.href = 'https://michifumi.de/';
                    appInfoDeveloperLink.textContent = info.developer;
                }
                if (appInfoGithubLink) {
                    appInfoGithubLink.href = info.repository;
                    appInfoGithubLink.textContent = new URL(info.repository).pathname.slice(1);
                }
                const bundledTools = info.bundledTools ?? {};
                const tools = [['yt-dlp', 'toolVerYtdlp'], ['ffmpeg', 'toolVerFfmpeg'], ['deno', 'toolVerDeno']];
                let hasBundledTools = false;
                for (const [tool, id] of tools) {
                    const value = document.getElementById(id);
                    const version = bundledTools[tool];
                    if (value) value.textContent = version ?? '';
                    const row = value?.closest<HTMLElement>('.app-info-row');
                    if (row) row.style.display = version ? '' : 'none';
                    if (version) hasBundledTools = true;
                }
                const section = document.getElementById('bundledToolsSection');
                if (section) section.style.display = hasBundledTools ? '' : 'none';
                if (checkDependenciesBtn) {
                    checkDependenciesBtn.style.display = info.isPackaged ? 'none' : '';
                }
                if (checkUpdateBtn) checkUpdateBtn.style.display = info.isStoreBuild ? 'none' : '';
            }
        } catch (err) {
            console.error('Failed to load app info:', err);
        }
    }

    if (appInfoBtn && appInfoModal) {
        appInfoBtn.addEventListener('click', async () => {
            await loadAppInfo();
            appInfoModal.style.display = 'flex';
            appInfoCloseBtn?.focus();
        });

        const closeInfoModal = () => {
            appInfoModal.style.display = 'none';
            appInfoBtn.focus();
        };

        if (appInfoCloseBtn) appInfoCloseBtn.addEventListener('click', closeInfoModal);
        if (appInfoDoneBtn) appInfoDoneBtn.addEventListener('click', closeInfoModal);

        appInfoModal.addEventListener('click', (e) => {
            if (e.target === appInfoModal) closeInfoModal();
        });

        document.addEventListener('keydown', (e) => {
            if (e.key === 'Escape' && appInfoModal.style.display === 'flex') {
                const updateModal = document.getElementById('updateModal');
                if (updateModal && updateModal.style.display === 'flex') return;
                closeInfoModal();
            }
        });
    }

    if (checkDependenciesBtn && depCheckResult) {
        checkDependenciesBtn.addEventListener('click', async () => {
            checkDependenciesBtn.disabled = true;
            window.UiLanguage.label(checkDependenciesBtn, 'checking');
            depCheckResult.style.display = 'block';
            depCheckResult.textContent = classicText('checkingDependencies');

            try {
                const res = await window.vidButler.checkDependencies();
                if (!res || !res.success) {
                    depCheckResult.textContent = `❌ ${res?.message || classicText('dependencyCheckFailed')}`;
                } else {
                    const lines = [];
                    for (const dep of res.dependencies || []) {
                        if (dep.installed) {
                            lines.push(`✅ ${dep.name}: ${dep.version}`);
                            if (dep.name === 'ffmpeg' && dep.hasSubtitlesFilter === false) {
                                lines.push('   ⚠️ ' + classicText('missingLibass'));
                            }
                        } else {
                            lines.push('❌ ' + classicText('missingDependency', { name: dep.name }));
                        }
                    }
                    for (const manager of Object.values(res.packageManagers || {})) {
                        if (manager?.installed) lines.push(`✅ ${manager.name}${manager.version ? `: ${manager.version}` : ''}`);
                    }
                    if (res.allInstalled) {
                        lines.push('\n🎉 ' + classicText('dependenciesOk'));
                    } else if (res.missing && res.missing.length > 0) {
                        lines.push('\n⚠️ ' + classicText('missingDependencies', { names: res.missing.join(', ') }));
                    }
                    depCheckResult.textContent = lines.join('\n');
                }
            } catch (err) {
                depCheckResult.textContent = '❌ ' + classicText('errorDetail', { detail: classicErrorMessage(err) });
            } finally {
                checkDependenciesBtn.disabled = false;
                window.UiLanguage.label(checkDependenciesBtn, 'checkDependencies');
            }
        });
    }
    void initialFolderSetup.then(() => checkForAppUpdate(true));
});

function showConfirmModal(options: ConfirmModalOptions & { secondaryText: string }): Promise<boolean | 'secondary'>;
function showConfirmModal(options?: ConfirmModalOptions): Promise<boolean>;
function showConfirmModal({
    title = classicText('confirmAction'), message = '', confirmText = classicText('confirm'),
    cancelText = classicText('cancel'), secondaryText
}: ConfirmModalOptions & { secondaryText?: string } = {}) {
    return new Promise<boolean | 'secondary'>((resolve) => {
        const modal = document.getElementById('confirmModal');
        const titleEl = document.getElementById('confirmTitle');
        const messageEl = document.getElementById('confirmMessage');
        const cancelBtn = document.getElementById('confirmCancelBtn');
        const secondaryBtn = document.getElementById('confirmSecondaryBtn');
        const acceptBtn = document.getElementById('confirmAcceptBtn');

        if (!modal || !cancelBtn || !secondaryBtn || !acceptBtn) {
            resolve(false);
            return;
        }

        if (titleEl) titleEl.textContent = title;
        if (messageEl) messageEl.textContent = message;
        acceptBtn.textContent = confirmText;
        secondaryBtn.textContent = secondaryText || '';
        secondaryBtn.hidden = !secondaryText;
        if (cancelText) {
            cancelBtn.textContent = cancelText;
            cancelBtn.style.display = '';
        } else {
            cancelBtn.style.display = 'none';
        }

        const cleanup = () => {
            modal.style.display = 'none';
            cancelBtn.style.display = '';
            acceptBtn.removeEventListener('click', handleAccept);
            cancelBtn.removeEventListener('click', handleCancel);
            secondaryBtn.removeEventListener('click', handleSecondary);
            document.removeEventListener('keydown', handleKeydown);
        };

        const handleAccept = () => {
            cleanup();
            resolve(true);
        };

        const handleCancel = () => {
            cleanup();
            resolve(false);
        };

        const handleSecondary = () => {
            cleanup();
            resolve('secondary');
        };

        const handleKeydown = (e: KeyboardEvent) => {
            if (e.key === 'Escape') {
                handleCancel();
            }
        };

        acceptBtn.addEventListener('click', handleAccept);
        cancelBtn.addEventListener('click', handleCancel);
        secondaryBtn.addEventListener('click', handleSecondary);
        document.addEventListener('keydown', handleKeydown);

        modal.style.display = 'flex';
        acceptBtn.focus();
    });
}

// Show asynchronous update prompt modal and return boolean without freezing UI thread
function showUpdateModal({
    title = 'VidButler',
    version = '',
    sectionTitle = classicText('updateStatus'),
    status = '',
    currentVersion = '',
    latestVersion = '',
    notes = '',
    message = '',
    confirmText = classicText('ok'),
    cancelText = null,
    secondaryText = null,
    duringDownload
}: UpdateModalOptions = {}) {
    return new Promise<UpdateModalResult>((resolve) => {
        const modal = document.getElementById('updateModal');
        const titleEl = document.getElementById('updateModalTitle');
        const versionEl = document.getElementById('updateModalVersion');
        const closeBtn = document.getElementById('updateModalCloseBtn');
        const sectionTitleEl = document.getElementById('updateModalSectionTitle');
        const statusEl = document.getElementById('updateModalStatus');
        const currentRow = document.getElementById('updateModalCurrentRow');
        const currentVal = document.getElementById('updateModalCurrentVersion');
        const latestRow = document.getElementById('updateModalLatestRow');
        const latestVal = document.getElementById('updateModalLatestVersion');
        const notesSection = document.getElementById('updateModalNotesSection');
        const notesContent = document.getElementById('updateModalNotes');
        const messageEl = document.getElementById('updateModalMessage');
        const cancelBtn = document.getElementById('updateModalCancelBtn');
        const secondaryBtn = document.getElementById('updateModalSecondaryBtn');
        const actionBtn = document.getElementById('updateModalActionBtn');
        const progressBar = document.querySelector<HTMLProgressElement>('#updateModalProgress');

        if (!modal || !actionBtn || !cancelBtn) {
            resolve(false);
            return;
        }

        if (titleEl) titleEl.textContent = title;
        const ver = (version || currentVersion || '').replace(/^v/, '');
        if (versionEl) {
            if (ver) {
                versionEl.textContent = `v${ver}`;
                versionEl.style.display = '';
            } else {
                versionEl.style.display = 'none';
            }
        }

        if (sectionTitleEl) sectionTitleEl.textContent = sectionTitle;
        if (statusEl) statusEl.textContent = status || '-';

        if (currentRow && currentVal) {
            if (currentVersion) {
                currentRow.style.display = 'flex';
                currentVal.textContent = currentVersion.replace(/^v/, '');
            } else {
                currentRow.style.display = 'none';
            }
        }

        if (latestRow && latestVal) {
            if (latestVersion) {
                latestRow.style.display = 'flex';
                latestVal.textContent = latestVersion.replace(/^v/, '');
            } else {
                latestRow.style.display = 'none';
            }
        }

        if (notesSection && notesContent) {
            if (notes && notes.trim()) {
                notesSection.style.display = 'block';
                notesContent.textContent = notes.trim();
            } else {
                notesSection.style.display = 'none';
                notesContent.textContent = '';
            }
        }

        if (messageEl) {
            if (message && message.trim()) {
                messageEl.style.display = 'block';
                messageEl.textContent = message.trim();
            } else {
                messageEl.style.display = 'none';
                messageEl.textContent = '';
            }
        }

        actionBtn.textContent = confirmText;
        actionBtn.hidden = Boolean(duringDownload);
        if (closeBtn) closeBtn.hidden = Boolean(duringDownload);
        if (progressBar) {
            progressBar.hidden = !duringDownload;
            progressBar.removeAttribute('value');
        }

        if (cancelText) {
            cancelBtn.textContent = cancelText;
            cancelBtn.style.display = '';
        } else {
            cancelBtn.style.display = 'none';
        }
        if (secondaryText && secondaryBtn) {
            secondaryBtn.textContent = secondaryText;
            secondaryBtn.style.display = '';
        } else if (secondaryBtn) {
            secondaryBtn.style.display = 'none';
        }

        const hasSecondaryAction = Boolean(secondaryText && secondaryBtn);

        const cleanup = () => {

            modal.style.display = 'none';
            cancelBtn.style.display = '';
            if (secondaryBtn) secondaryBtn.style.display = 'none';
            actionBtn.removeEventListener('click', handleAction);
            if (cancelBtn) cancelBtn.removeEventListener('click', handleDismiss);
            if (secondaryBtn) secondaryBtn.removeEventListener('click', handleSecondary);
            if (closeBtn) closeBtn.removeEventListener('click', handleDismiss);
            modal.removeEventListener('click', handleBackdrop);
            document.removeEventListener('keydown', handleKeydown, true);
        };

        const handleAction = () => {
            cleanup();
            resolve(hasSecondaryAction ? 'confirm' : true);
        };

        const handleSecondary = () => {
            cleanup();
            resolve('secondary');
        };

        const handleDismiss = () => {
            cleanup();
            resolve(hasSecondaryAction ? 'cancel' : false);
        };

        const handleBackdrop = (e: MouseEvent) => {
            if (!duringDownload && e.target === modal) {
                handleDismiss();
            }
        };

        const handleKeydown = (e: KeyboardEvent) => {
            if (e.key === 'Escape' || (duringDownload && e.key === 'Tab')) {
                e.preventDefault();
                e.stopImmediatePropagation();
                if (!duringDownload) handleDismiss();
            }
        };

        actionBtn.addEventListener('click', handleAction);
        if (cancelBtn) cancelBtn.addEventListener('click', handleDismiss);
        if (secondaryBtn) secondaryBtn.addEventListener('click', handleSecondary);
        if (closeBtn) closeBtn.addEventListener('click', handleDismiss);
        modal.addEventListener('click', handleBackdrop);
        document.addEventListener('keydown', handleKeydown, true);

        modal.style.display = 'flex';
        if (duringDownload) {
            modal.focus();
            void duringDownload.then(handleDismiss, handleDismiss);
        } else {
            actionBtn.focus();
        }
    });
}
window.showUpdateModal = showUpdateModal;

function cleanupFileName(target: string) {
    const parts = target.split(/[\\/]/);
    return parts[parts.length - 1] || target;
}

function buildCleanupItems(tmpFiles?: string[], existingFiles?: string[]): CleanupItem[] {
    const seen = new Set<string>();
    const items: CleanupItem[] = [];
    for (const [list, isNew] of [[tmpFiles || [], true], [existingFiles || [], false]] as const) {
        for (const raw of list) {
            if (!raw || seen.has(raw)) continue;
            seen.add(raw);
            items.push({
                value: raw,
                label: cleanupFileName(raw),
                checked: isNew,
                existing: !isNew
            });
        }
    }
    return items;
}

// Show cleanup modal with per-file checkboxes and return the selected paths to delete
function showCleanupModal(message: string, items: CleanupItem[]) {
    return new Promise<string[]>((resolve) => {
        const modal = classicElement<HTMLDialogElement>('cleanupModal');
        const messageEl = classicElement('cleanupMessage');
        const fileList = classicElement('cleanupFileList');
        const keepBtn = classicElement<HTMLButtonElement>('keepFilesBtn');
        const deleteBtn = classicElement<HTMLButtonElement>('deleteFilesBtn');

        if (message) {
            messageEl.textContent = message;
        }

        const checkboxes: { value: string; input: HTMLInputElement }[] = [];
        const updateDeleteState = () => {
            deleteBtn.disabled = !checkboxes.some(({ input }) => input.checked);
        };

        fileList.replaceChildren();
        for (const item of items) {
            const row = document.createElement('label');
            row.className = 'cleanup-file-item';

            const checkbox = document.createElement('input');
            checkbox.type = 'checkbox';
            checkbox.className = 'cleanup-file-checkbox';
            checkbox.checked = item.checked;
            checkbox.addEventListener('change', updateDeleteState);

            const details = document.createElement('span');
            details.className = 'cleanup-file-details';

            const name = document.createElement('span');
            name.className = 'cleanup-file-name';
            name.textContent = item.label;
            details.appendChild(name);

            if (item.existing) {
                const note = document.createElement('span');
                note.className = 'cleanup-file-note';
                note.textContent = classicText('cleanupExistingNote');
                details.appendChild(note);
            }

            row.append(checkbox, details);
            fileList.appendChild(row);
            checkboxes.push({ value: item.value, input: checkbox });
        }
        updateDeleteState();

        let settled = false;
        const finish = (selected: string[]) => {
            if (settled) return;
            settled = true;
            cleanupListeners();
            if (modal.open) {
                modal.close();
            }
            modal.returnValue = '';
            resolve(selected);
        };

        const handleKeep = () => finish([]);
        const handleDelete = () => finish(
            checkboxes.filter(({ input }) => input.checked).map(({ value }) => value)
        );
        const handleClose = () => finish([]);

        const cleanupListeners = () => {
            keepBtn.removeEventListener('click', handleKeep);
            deleteBtn.removeEventListener('click', handleDelete);
            modal.removeEventListener('close', handleClose);
        };

        keepBtn.addEventListener('click', handleKeep);
        deleteBtn.addEventListener('click', handleDelete);
        modal.addEventListener('close', handleClose);

        modal.returnValue = '';
        modal.showModal();
    });
}
