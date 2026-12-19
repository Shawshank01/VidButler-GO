import { bindChat } from './ai/chat';
import { bindConfirmation } from './ai/confirmation';
import { getControls, type AiAPI } from './ai/controls';
import { createMessages } from './ai/messages';
import { bindMode, previewModes } from './ai/mode';
import { bindSettings } from './ai/settings';

function trapFocus(event: KeyboardEvent, container: HTMLElement) {
    if (event.key !== 'Tab') return;
    const focusable = [...container.querySelectorAll<HTMLElement>('button, input, select, textarea, a[href]')].filter(
        (el) => !('disabled' in el && el.disabled) && el.offsetParent !== null
    );
    if (focusable.length === 0) return;
    const first = focusable[0];
    const last = focusable[focusable.length - 1];
    if (event.shiftKey && document.activeElement === first) {
        event.preventDefault();
        last.focus();
    } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault();
        first.focus();
    }
}

function initializeAI(api: AiAPI) {
    const els = getControls();
    const confirmation = bindConfirmation(els, api);
    const chat = bindChat(els, api, confirmation, () => { void settings.openSettings(); });
    const mode = bindMode(els, api, chat.isBusy);
    const settings = bindSettings(els, api, mode, chat.clearChat);

    document.addEventListener('keydown', (e) => {
        if (els.historySwitch.open) return;
        if (els.confirmModal.style.display !== 'none') {
            if (e.key === 'Escape') confirmation.answerConfirm(false);
            else trapFocus(e, els.confirmModal);
        } else if (els.settingsModal.style.display !== 'none') {
            if (e.key === 'Escape') settings.closeSettings();
            else trapFocus(e, els.settingsModal);
        }
    });
}

if (window.vidButler?.ai) {
    initializeAI(window.vidButler.ai);
} else {
    const els = getControls();
    for (const button of [els.settingsBtn, els.newChatBtn, els.sendBtn, els.stopBtn]) {
        button.disabled = true;
    }
    previewModes(els);
    createMessages(els).renderEmptyHint();
}
