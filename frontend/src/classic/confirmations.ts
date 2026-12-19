import { classicText } from './controls';

export interface ConfirmModalOptions {
    title?: string;
    message?: string;
    confirmText?: string;
    cancelText?: string | null;
}

export function showConfirmModal(options: ConfirmModalOptions & { secondaryText: string }): Promise<boolean | 'secondary'>;
export function showConfirmModal(options?: ConfirmModalOptions): Promise<boolean>;
export function showConfirmModal({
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

export function bindClassicConfirmations() {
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
}
