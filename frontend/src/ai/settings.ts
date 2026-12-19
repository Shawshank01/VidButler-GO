import type { AiControls, AiAPI } from './controls';
import { providerLabel, type bindMode } from './mode';
import type { AiSettingsUpdate, AiTestConnectionOptions } from '../llm/types';

const t = window.UiLanguage.text;

type ProviderConfig = NonNullable<AiSettingsUpdate['providerConfig']>;

// Where to get an API key, per provider (shown as a link under the key field).
const KEY_HELP: Record<string, { url: string; label: string }> = {
    gemini: { url: 'https://aistudio.google.com/apikey', label: 'geminiKeyHelp' },
    'vertex-ai': {
        url: 'https://docs.cloud.google.com/gemini-enterprise-agent-platform/models/start/express-mode/overview#view-and-manage-api-keys',
        label: 'vertexAiKeyHelp'
    },
    xai: { url: 'https://console.x.ai', label: 'xaiKeyHelp' },
    cohere: { url: 'https://dashboard.cohere.com/api-keys', label: 'cohereKeyHelp' }
};
const KEYLESS_PROVIDERS = new Set(['ollama']);
const PROVIDER_ORDER = ['cohere', 'gemini', 'vertex-ai', 'xai', 'ollama', 'openai-compatible'];

// API keys are write-only. The provider snapshot only reports whether a key exists.
export function bindSettings(els: AiControls, api: AiAPI, mode: ReturnType<typeof bindMode>, clearChat: () => void) {
    let settingsReturnFocus: Element | null = null;

    function populateProviderSelect() {
        if (!mode.settings) return;
        els.providerSelect.textContent = '';
        const ids = new Set([...PROVIDER_ORDER, ...Object.keys(mode.settings.providers)]);
        for (const id of ids) {
            const info = mode.settings.providers[id];
            if (!info) continue;
            const option = document.createElement('option');
            option.value = id;
            option.textContent = providerLabel(id, info.label);
            els.providerSelect.appendChild(option);
        }
        els.providerSelect.value = mode.settings.provider;
    }

    let transcriptLimitEdited = false;

    function renderTranscriptLimit() {
        transcriptLimitEdited = false;
        const id = els.providerSelect.value;
        const info = mode.settings?.providers[id];
        let value: number | undefined;
        if (info) {
            try {
                const base = els.baseUrlInput.value.trim() || info.defaultBaseUrl;
                const url = base ? new URL(base) : undefined;
                const server = url ? url.origin + url.pathname.replace(/\/+$/, '') : '';
                const model = els.modelInput.value.trim() || info.defaultModel;
                value = mode.settings?.transcriptLimits?.[`${id}\n${server}\n${model}`];
            } catch { /* The server URL is validated when saved. */ }
        }
        els.transcriptInputChars.value = value ? String(value) : '';
    }

    function renderProviderFields() {
        const id = els.providerSelect.value;
        const info = mode.settings?.providers[id];
        if (!info) return;
        els.modelInput.value = info.model || '';
        els.modelInput.placeholder = info.defaultModel || t('modelName');
        els.baseUrlField.style.display = info.editableBaseUrl ? '' : 'none';
        els.baseUrlInput.value = info.baseUrl || '';
        renderTranscriptLimit();
        els.baseUrlInput.placeholder = info.defaultBaseUrl || 'http://...';
        els.thinkingField.style.display = info.supportsThinkingLevel || info.supportsReasoningEffort ? '' : 'none';
        els.thinkingSelect.textContent = '';
        const efforts = info.supportsReasoningEffort
            ? [
                ['none', t('effortNone')],
                ['low', t('effortLow')],
                ['medium', t('effortMedium')],
                ['high', t('effortHigh')],
                ['xhigh', t('effortExtraHigh')]
            ]
            : [
                ['low', t('effortFast')],
                ['medium', t('effortBalanced')],
                ['high', t('effortThorough')]
            ];
        for (const [value, label] of efforts) {
            const option = document.createElement('option');
            option.value = value;
            option.textContent = label;
            els.thinkingSelect.appendChild(option);
        }
        els.thinkingSelect.value = info.supportsReasoningEffort ? info.reasoningEffort : info.thinkingLevel;
        els.thinkingHint.textContent = info.supportsReasoningEffort
            ? t('xaiEffortHint')
            : t('geminiEffortHint');

        const usesKey = !KEYLESS_PROVIDERS.has(id);
        els.keyField.style.display = usesKey ? '' : 'none';
        els.keyInput.value = '';
        const help = KEY_HELP[id];
        els.keyHelp.style.display = help ? '' : 'none';
        if (help) {
            window.UiLanguage.label(els.keyHelpLink, help.label);
            els.keyHelpLink.dataset.url = help.url;
        }
        renderKeyStatus();

        const notes: Record<string, string> = {
            gemini: 'privacyGemini',
            'vertex-ai': 'privacyVertexAi',
            xai: 'privacyXai',
            cohere: 'privacyCohere',
            ollama: 'privacyOllama',
            'openai-compatible': 'privacyCompatible'
        };
        els.privacyNote.textContent = notes[id] ? t(notes[id]) : '';
        els.testResult.textContent = '';
        els.testResult.className = 'ai-test-result';
    }

    function renderKeyStatus() {
        if (!mode.settings) return;
        const id = els.providerSelect.value;
        const info = mode.settings.providers[id];
        if (!info) return;
        const parts = [];
        parts.push(info.hasApiKey ? t('keySaved') : info.needsApiKey ? t('noKeySaved') : t('noOptionalKey'));
        if (!mode.settings.keyStorageSecure) {
            parts.push(t('noSecureStorage'));
        }
        els.keyStatus.textContent = parts.join(' ');
        els.keyStatus.classList.toggle('warn', !mode.settings.keyStorageSecure);
        els.keyRemoveBtn.disabled = !info.hasApiKey;
    }

    async function openSettings() {
        const res = await api.getSettings();
        if (!res.ok) {
            mode.showNotice([t('loadAiFailed'), res.error].filter(Boolean).join(' '));
            return;
        }
        mode.updateSettings(res.settings);
        populateProviderSelect();
        els.confirmSelect.value = res.settings.confirmMode;
        renderProviderFields();
        settingsReturnFocus = document.activeElement;
        els.settingsModal.style.display = 'flex';
        els.providerSelect.focus();
    }

    function closeSettings() {
        els.settingsModal.style.display = 'none';
        els.keyInput.value = '';
        if (settingsReturnFocus instanceof HTMLElement || settingsReturnFocus instanceof SVGElement) settingsReturnFocus.focus();
    }

    function formOverrides(): AiTestConnectionOptions {
        const id = els.providerSelect.value;
        const info = mode.settings?.providers[id];
        const overrides: AiTestConnectionOptions = { type: id, model: els.modelInput.value.trim() };
        if (info?.editableBaseUrl) overrides.baseUrl = els.baseUrlInput.value.trim();
        if (info?.supportsReasoningEffort) overrides.reasoningEffort = els.thinkingSelect.value as AiTestConnectionOptions['reasoningEffort'];
        const typedKey = els.keyInput.value.trim();
        if (typedKey) overrides.apiKey = typedKey;
        return overrides;
    }

    async function testConnection() {
        els.testBtn.disabled = true;
        els.testResult.className = 'ai-test-result';
        els.testResult.textContent = t('testing');
        try {
            const startedAt = performance.now();
            const result = await api.testConnection(formOverrides());
            const elapsed = new Intl.NumberFormat(document.documentElement.lang || undefined, {
                style: 'unit', unit: 'millisecond', maximumFractionDigits: 0
            }).format(performance.now() - startedAt);
            els.testResult.className = `ai-test-result ${result.ok ? 'ok' : 'fail'}`;
            const message = result.ok
                ? `✓ ${t('connectionOk')} ${result.message}`.trim()
                : `✗ ${t('connectionFailed', { detail: result.message })}`;
            els.testResult.textContent = `${message} (${elapsed})`;
        } catch {
            els.testResult.className = 'ai-test-result fail';
            els.testResult.textContent = '✗ ' + t('testFailed');
        } finally {
            els.testBtn.disabled = false;
        }
    }

    async function saveKey(id = els.providerSelect.value, value = els.keyInput.value.trim()) {
        if (!value) {
            els.testResult.className = 'ai-test-result fail';
            els.testResult.textContent = t('pasteKey');
            return false;
        }
        const res = await api.setApiKey(id, value);
        if (!res.ok) {
            els.testResult.className = 'ai-test-result fail';
            els.testResult.textContent = [t('saveKeyFailed'), res.error].filter(Boolean).join(' ');
            return false;
        }
        mode.updateSettings(res.settings);
        els.keyInput.value = '';
        renderKeyStatus();
        els.testResult.className = 'ai-test-result ok';
        els.testResult.textContent = res.persisted ? '✓ ' + t('keySavedSecurely') : '✓ ' + t('sessionKey');
        return true;
    }

    async function removeKey() {
        const res = await api.removeApiKey(els.providerSelect.value);
        if (res.ok) {
            mode.updateSettings(res.settings);
            renderKeyStatus();
            els.testResult.className = 'ai-test-result';
            els.testResult.textContent = t('keyRemoved');
        }
    }

    function chooseChatHistory(destination: string) {
        els.historySwitchMessage.textContent = t('switchAiHistoryDisclosure', { destination });
        els.historySwitch.returnValue = 'cancel';
        return new Promise<'continue' | 'fresh' | undefined>((resolve) => {
            els.historySwitch.addEventListener('close', () => {
                const choice = els.historySwitch.returnValue;
                resolve(choice === 'continue' || choice === 'fresh' ? choice : undefined);
            }, { once: true });
            els.historySwitch.showModal();
        });
    }

    async function saveSettings() {
        if (els.settingsSaveBtn.disabled) return;
        const id = els.providerSelect.value;
        const info = mode.settings?.providers[id];
        if (!info) return;
        const model = els.modelInput.value.trim();
        if (!model) {
            els.testResult.className = 'ai-test-result fail';
            els.testResult.textContent = t('enterModel');
            els.modelInput.focus();
            return;
        }

        const typedKey = els.keyInput.value.trim();
        const providerConfig: ProviderConfig = { type: id, model };
        if (transcriptLimitEdited) {
            if (!els.transcriptInputChars.validity.valid) {
                els.testResult.className = 'ai-test-result fail';
                els.testResult.textContent = t('invalidTranscriptBatchSize');
                els.transcriptInputChars.focus();
                return;
            }
            providerConfig.transcriptInputChars = Number(els.transcriptInputChars.value);
        }
        if (info.editableBaseUrl) providerConfig.baseUrl = els.baseUrlInput.value.trim();
        if (info.supportsThinkingLevel) providerConfig.thinkingLevel = els.thinkingSelect.value as ProviderConfig['thinkingLevel'];
        if (info.supportsReasoningEffort) providerConfig.reasoningEffort = els.thinkingSelect.value as ProviderConfig['reasoningEffort'];

        const update = {
            provider: id,
            confirmMode: els.confirmSelect.value,
            providerConfig
        };
        els.settingsSaveBtn.disabled = true;
        try {
            let res = await api.setSettings(update);
            let historyMode: 'continue' | 'fresh' | undefined;
            while (!res.ok && res.historyTarget) {
                const label = providerLabel(id, info.label);
                const destination = res.historyServer ? `${label} (${res.historyServer})` : label;
                historyMode = await chooseChatHistory(destination);
                if (!historyMode) return;
                res = await api.setSettings({ ...update, historyMode, historyTarget: res.historyTarget });
            }
            if (!res.ok) {
                els.testResult.className = 'ai-test-result fail';
                els.testResult.textContent = [t('saveSettingsFailed'), res.error].filter(Boolean).join(' ');
                return;
            }
            mode.updateSettings(res.settings);
            if (historyMode === 'fresh') clearChat();
            if (typedKey && !(await saveKey(id, typedKey))) return;
            closeSettings();
        } finally {
            els.settingsSaveBtn.disabled = false;
        }
    }

    els.settingsBtn.addEventListener('click', openSettings);
    els.bannerBtn.addEventListener('click', openSettings);

    els.providerSelect.addEventListener('change', renderProviderFields);
    els.modelInput.addEventListener('input', renderTranscriptLimit);
    els.baseUrlInput.addEventListener('input', renderTranscriptLimit);
    els.transcriptInputChars.addEventListener('input', () => { transcriptLimitEdited = true; });
    els.testBtn.addEventListener('click', testConnection);
    els.keySaveBtn.addEventListener('click', () => saveKey());
    els.keyRemoveBtn.addEventListener('click', removeKey);
    els.settingsSaveBtn.addEventListener('click', saveSettings);
    els.settingsCancelBtn.addEventListener('click', closeSettings);
    els.keyHelpLink.addEventListener('click', (e) => {
        e.preventDefault();
        const url = els.keyHelpLink.dataset.url;
        if (url) window.vidButler.openExternal(url);
    });
    els.settingsModal.addEventListener('mousedown', (e) => {
        if (e.target === els.settingsModal) closeSettings();
    });

    return { openSettings, closeSettings };
}
