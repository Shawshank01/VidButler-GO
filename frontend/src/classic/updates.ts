import { renderMarkdown } from '../render-markdown';
import type { ConfirmModalOptions } from './confirmations';
import { classicErrorMessage, classicText } from './controls';

type AppUpdateCheck = import('../types/ipc.ts').InvokeResult<'check-app-update'>;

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

let updateFlowActive = false;

export async function checkForAppUpdate(onLaunch = false) {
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

export function showUpdateModal({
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
                renderMarkdown(notesContent, notes.trim());
                notesContent.scrollTop = 0;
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
