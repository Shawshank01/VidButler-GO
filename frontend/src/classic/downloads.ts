import { classicElement, classicErrorMessage, classicText } from './controls';
import { buildCleanupItems, showCleanupModal } from './cleanup';
import {
    cleanYtDlpResult, hideCancelButton, renderStatusBanner, resetDownloadProgress,
    showCancelButton, showMediaFailure, updateDownloadProgress, formatClassicProgress, setProgressTitle
} from './progress';
import { showConfirmModal } from './confirmations';
import { handleHardsubAction, handleSubtitleDownload } from './subtitles';

interface ClassicRunFields {
    url: string;
    action: string;
    formatCode: string;
    downloadFolder: string;
}

type ClassicRunInputs = { ok: true; values: ClassicRunFields } | { ok: false; error: string };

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
    if (!downloadFolder && action !== 'List Formats') {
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
        values: { url, action, formatCode, downloadFolder }
    };
}

function selectCustomFormat() {
    const action = classicElement<HTMLSelectElement>('action');
    action.value = 'Download (Custom Format)';
    action.dispatchEvent(new Event('change'));
    classicElement('formatCode').focus();
}

// Handle optional re-encode workflow following download
async function handleReEncodePrompt({ commandLine, cleanResult, reencodeFiles }: { commandLine: string; cleanResult: string; reencodeFiles: string[] }): Promise<boolean> {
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
    setProgressTitle('reencodingProgress');
    const titleEl = document.getElementById('classicProgressTitle');
    if (titleEl) window.UiLanguage.label(titleEl, 'reencodingProgress');

    try {
        const res = await window.vidButler.reEncodeFiles(reencodeFiles);
        const messageText = res.message;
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
        hideCancelButton();
    }
    return true;
}

export async function runCommand() {
    const validation = validateRunInputs();
    if (!validation.ok) {
        classicElement('output').textContent = validation.error;
        return;
    }

    const { url, action, formatCode, downloadFolder } = validation.values;

    if (action === 'Download Subtitles') {
        await handleSubtitleDownload(url, downloadFolder);
        return;
    }
    if (action === 'Download & Add Hardsub') {
        await handleHardsubAction(url);
        return;
    }

    const isFormatList = action === 'List Formats';
    const operation = isFormatList ? 'formats' : action === 'Download Thumbnail' ? 'thumbnail' : action === 'Download & Re-encode as high quality MP4 (H.264/AAC)' ? 'download-to-reencode' : 'download';
    const actionLabel = classicElement<HTMLSelectElement>('action').selectedOptions[0]?.textContent?.trim() || action;
    const commandLine = `${classicText('runningCommand')} yt-dlp · ${actionLabel}`;
    const outputElement = classicElement('output');

    setProgressTitle('encodingProgress');
    const unsubscribe = window.vidButler.onProgress((progress) => {
        const status = formatClassicProgress(progress);
        outputElement.textContent = commandLine + '\n' + status;
        updateDownloadProgress(progress);
    });

    outputElement.textContent = commandLine + '\n';

    resetDownloadProgress();
    showCancelButton(isFormatList ? async () => { await window.vidButler.cancelClassicQuery(); } : null, isFormatList);

    try {
        const res = await window.vidButler.runCommand(operation, url, action === 'Download (Custom Format)' ? formatCode : '');
        const resultOutput = res.output;
        const isCancelled = res.cancelled;
        const isError = !res.success && !isCancelled;
        const cleanResult = isFormatList ? resultOutput.trim() : cleanYtDlpResult(resultOutput);
        outputElement.textContent = isCancelled && !cleanResult
            ? `${commandLine}\n${classicText('actionCancelled')}`
            : `${commandLine}\n${cleanResult}`;

        let handledReEncode = false;
        if (isFormatList) {
            if (res.success && !isCancelled) selectCustomFormat();
        } else if (operation === 'download-to-reencode' && res.success && !isCancelled) {
            handledReEncode = await handleReEncodePrompt({ commandLine, cleanResult, reencodeFiles: res.reencodeFiles ?? [] });
        }

        if (isError) {
            await showMediaFailure(res.cookieBrowser, isFormatList ? undefined : 'downloadFailed');
            if (!isFormatList) resetDownloadProgress();
        } else if (!isFormatList && !handledReEncode) {
            if (isCancelled) {
                renderStatusBanner('cancelled', '❌ ' + classicText('downloadCancelled'));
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
        if (!isFormatList) {
            renderStatusBanner('error', '❌ ' + classicText('downloadFailed'));
        }
    } finally {
        unsubscribe();
        hideCancelButton();
    }
}

// Show/hide Format Code field depending on action
export function updateFormatCodeVisibility() {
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
