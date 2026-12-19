import type { AiSettingsSnapshot } from '../llm/types';
import type { AiControls, AiAPI } from './controls';

const t = window.UiLanguage.text;

type Mode = AiSettingsSnapshot['mode'];

export function providerLabel(id: string, label: string) {
    if (id === 'openai-compatible') return t('compatibleProvider');
    if (id === 'ollama') return t('ollamaProvider');
    return label;
}

function displayMode(els: AiControls, next: Mode) {
    document.body.dataset.mode = next;
    const isAi = next === 'ai';
    els.classicBtn.classList.toggle('active', !isAi);
    els.aiBtn.classList.toggle('active', isAi);
    els.classicBtn.setAttribute('aria-pressed', String(!isAi));
    els.aiBtn.setAttribute('aria-pressed', String(isAi));
    els.settingsBtn.style.display = isAi ? '' : 'none';
}

export function previewModes(els: AiControls) {
    els.classicBtn.addEventListener('click', () => displayMode(els, 'classic'));
    els.aiBtn.addEventListener('click', () => displayMode(els, 'ai'));
    displayMode(els, 'ai');
}

export function bindMode(els: AiControls, api: AiAPI, isBusy: () => boolean) {
    let settings: AiSettingsSnapshot | null = null;
    let mode: Mode = 'classic';
    let noticeTimer: number | undefined;

    function showNotice(text: string) {
        els.notice.textContent = text || '';
        els.notice.title = text || '';
        window.clearTimeout(noticeTimer);
        if (text) {
            noticeTimer = window.setTimeout(() => {
                els.notice.textContent = '';
                els.notice.title = '';
            }, 5000);
        }
    }

    function currentProvider() {
        return settings ? settings.providers[settings.provider] : null;
    }

    function refreshModelHint() {
        const provider = currentProvider();
        if (!settings || !provider?.model) {
            els.modelHint.textContent = '';
            return;
        }
        const effort = provider.supportsReasoningEffort
            ? provider.reasoningEffort
            : provider.supportsThinkingLevel ? provider.thinkingLevel : null;
        const effortLabels: Record<string, string> = {
            none: 'effortNoneLabel', low: 'effortLow', medium: 'effortMedium', high: 'effortHigh', xhigh: 'effortExtraHigh'
        };
        const values = { provider: providerLabel(settings.provider, provider.label), model: provider.model };
        els.modelHint.textContent = effort
            ? t('usingModelEffort', { ...values, effort: effortLabels[effort] ? t(effortLabels[effort]) : effort })
            : t('usingModel', values);
    }

    function classicTaskRunning() {
        const controls = document.getElementById('cancelActionControls');
        return Boolean(controls && controls.style.display !== 'none' && controls.dataset.readOnly !== 'true');
    }

    function applyMode(next: Mode) {
        mode = next;
        displayMode(els, next);
        refreshBanner();
        if (next === 'ai') els.input.focus();
    }

    async function switchMode(next: Mode) {
        if (next === mode) return;
        if (classicTaskRunning()) {
            showNotice(t('classicBusy'));
            return;
        }
        if (isBusy()) {
            showNotice(t('assistantBusy'));
            return;
        }
        showNotice('');
        applyMode(next);
        const res = await api.setSettings({ mode: next });
        if (res.ok) {
            settings = res.settings;
            refreshModelHint();
        }
    }

    function refreshBanner() {
        const provider = currentProvider();
        let text = '';
        if (provider && settings) {
            const label = providerLabel(settings.provider, provider.label);
            if (provider.needsApiKey && !provider.hasApiKey) {
                text = t('missingKey', { provider: label });
            } else if (!provider.model) {
                text = t('missingModel', { provider: label });
            }
        }
        els.banner.style.display = mode === 'ai' && text ? 'flex' : 'none';
        els.bannerText.textContent = text;
        refreshModelHint();
    }

    els.classicBtn.addEventListener('click', () => switchMode('classic'));
    els.aiBtn.addEventListener('click', () => switchMode('ai'));

    document.addEventListener('ui-language-changed', () => {
        refreshBanner();
        showNotice('');
    });

    api.getSettings().then((res) => {
        if (!res.ok) return;
        settings = res.settings;
        applyMode(settings.mode);
    });

    return {
        get settings() { return settings; },
        updateSettings(value: AiSettingsSnapshot) {
            settings = value;
            refreshBanner();
        },
        showNotice
    };
}
