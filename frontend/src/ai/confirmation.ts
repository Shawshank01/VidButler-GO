import type { AiControls, AiAPI } from './controls';
import type { AiEvent } from '../llm/types';
import { describeTool } from './tools';

const t = window.UiLanguage.text;

export function bindConfirmation(els: AiControls, api: AiAPI) {
    let pendingConfirmId: string | null = null;

    function showConfirm(request: Extract<AiEvent, { type: 'confirm_request' }>) {
        pendingConfirmId = request.requestId;
        els.confirmDesc.textContent = describeTool(request.name, request.args) || request.description;
        els.confirmRisk.textContent =
            (request.foreign ? t('foreignUrl') : request.reason) ||
            (request.risk === 'high'
                ? t('highRisk')
                : '');
        if (request.args?.cue_count && ['translate_subtitles', 'download_with_translated_hardsub'].includes(request.name)) {
            els.confirmRisk.textContent = [request.foreign && t('foreignUrl'), t('translationHint')].filter(Boolean).join(' ');
        }
        els.confirmModal.style.display = 'flex';
        // Default focus is the safe choice so a stray Enter key does not approve anything.
        els.confirmDeny.focus();
    }

    function hideConfirm() {
        pendingConfirmId = null;
        els.confirmModal.style.display = 'none';
    }

    async function answerConfirm(approved: boolean) {
        const id = pendingConfirmId;
        if (!id) return;
        hideConfirm();
        await api.confirm(id, approved);
    }

    els.confirmAllow.addEventListener('click', () => answerConfirm(true));
    els.confirmDeny.addEventListener('click', () => answerConfirm(false));

    return { showConfirm, hideConfirm, answerConfirm };
}
