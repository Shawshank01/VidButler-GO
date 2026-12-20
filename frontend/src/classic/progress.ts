import { progressText, renderTransfer } from '../transfer';
import { classicText } from './controls';
import { showConfirmModal } from './confirmations';

let activeProgressTitle = 'downloadProgress';
let activeProgressSuffix = '';

export function setProgressTitle(title: string) {
    activeProgressTitle = title;
    activeProgressSuffix = '';
}

export function formatClassicProgress(progress: string) {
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
        const name = container?.querySelector<HTMLElement>('.classic-progress-name');
        if (name) name.textContent = name.title = file;
        if (statusEl) statusEl.textContent = '';
        if (etaEl) etaEl.textContent = '';
        return classicText('reencodingItemProgress', { current, total, file });
    }
    return progressText(progress);
}

const { isProgressLine, isExtractorOrNoiseLine } = window.LogClassification;

// Function to clean yt-dlp output by removing progress lines and intermediate noise,
// keeping only the final progress line when progress lines are present
export function cleanYtDlpResult(result: string) {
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

// Manage cancel button UI state without cloning DOM nodes
export function showCancelButton(onCancel: (() => void | Promise<void>) | null = null, readOnly = false) {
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

export function hideCancelButton() {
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
export function updateDownloadProgress(text: string, encodingTitle = activeProgressTitle) {
    const container = document.getElementById('classicProgressBarContainer');
    if (!container || !text) return;

    if (renderTransfer(container, text, encodingTitle, activeProgressSuffix)) container.style.display = 'block';
}

export function finishTransfer() {
    const container = document.getElementById('classicProgressBarContainer');
    if (!container || container.style.display === 'none') return;
    container.classList.remove('processing');
    window.UiLanguage.label(document.getElementById('classicProgressTitle')!, 'downloadDone');
    document.getElementById('classicProgressStatus')!.textContent = '';
    document.getElementById('classicProgressEta')!.textContent = '';
    document.getElementById('classicProgressPercent')!.textContent = '100%';
    document.getElementById('classicProgressBarFill')!.style.width = '100%';
}

export function resetDownloadProgress() {
    activeProgressSuffix = '';
    const container = document.getElementById('classicProgressBarContainer');
    if (container) {
        container.style.display = 'none';
        container.classList.remove('processing');
        container.querySelector<HTMLElement>('.classic-progress-name')!.textContent = '';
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
export function renderStatusBanner(status: 'success' | 'error' | 'cancelled', message: string) {
    const outputElement = document.getElementById('output');
    if (!outputElement) return;

    const banner = document.createElement('div');
    banner.className = `completion-hint ${status}`;
    banner.textContent = message;
    outputElement.appendChild(banner);
}

export async function showMediaFailure(browser: string | undefined, fallback?: 'downloadFailed' | 'hardsubFailed') {
    if (!browser || window.vidButler.platform !== 'darwin') {
        if (fallback) renderStatusBanner('error', '❌ ' + classicText(fallback));
        return;
    }
    renderStatusBanner('error', '❌ ' + classicText('cookiePermissionStatus'));
    const confirmed = await showConfirmModal({
        title: classicText('cookiePermission'),
        message: classicText('cookiePermissionDetail', { browser }),
        confirmText: classicText('openSystemSettings'),
        cancelText: classicText('cancel')
    });

    if (confirmed) {
        await window.vidButler.openFilesAndFoldersSettings();
    }
}
