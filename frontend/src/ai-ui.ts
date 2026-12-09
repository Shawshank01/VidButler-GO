// Classic / AI mode switch, chat panel, AI settings dialog and action confirmation dialog.
//
// Everything that comes from the model is rendered with textContent (never innerHTML), so model
// or website text can never inject markup. API keys are write-only here: the main process only
// tells us whether a key exists.
(function () {
    'use strict';

    type AiEvent = import('./llm/types.js').AiEvent;
    type AiFailure = Extract<import('./llm/types.js').AiSendResult, { ok: false }>['error'];
    type AiTestConnectionOptions = import('./llm/types.js').AiTestConnectionOptions;
    type ProviderConfig = NonNullable<import('./llm/types.js').AiSettingsUpdate['providerConfig']>;
    type Mode = AiSettings['mode'];
    type MessageKind = 'user' | 'assistant';
    type ToolStep = { el: HTMLDivElement; title: HTMLDivElement; detail: HTMLDivElement; description: string };

    const t = window.UiLanguage.text;
    const api = window.vidButler && window.vidButler.ai;

    function $<T extends HTMLElement = HTMLElement>(id: string): T {
        const element = document.getElementById(id);
        if (!element) throw new Error(`Missing AI control: ${id}`);
        return element as T;
    }

    if (!api) {
        // Phase 1 previews both layouts before native services are bound.
        const modes = ['classic', 'ai'] as const;
        const buttons = [$('modeClassicBtn'), $('modeAiBtn')];
        function preview(index: number) {
            document.body.dataset.mode = modes[index];
            buttons.forEach((button, i) => {
                button.classList.toggle('active', i === index);
                button.setAttribute('aria-pressed', String(i === index));
            });
            $('aiSettingsBtn').style.display = index === 1 ? '' : 'none';
        }
        buttons.forEach((button, i) => button.addEventListener('click', () => preview(i)));
        document.querySelectorAll<HTMLButtonElement>('button:not(.mode-btn)').forEach(button => button.disabled = true);
        $('modeNotice').textContent = 'Layout preview';
        preview(1);
        return;
    }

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
    const EXAMPLE_GROUPS = [
        {
            category: 'exampleDownload',
            items: [
                'example1080',
                'exampleAudio',
                'exampleExtract',
                'exampleClip'
            ]
        },
        {
            category: 'exampleSubtitles',
            items: [
                'exampleBurn',
                'exampleDownloadSubtitles',
                'exampleSubtitleType',
                'exampleSubtitlesTop'
            ]
        },
        {
            category: 'exampleInformation',
            items: [
                'exampleSummary',
                'exampleVideoInfo',
                'exampleFormats',
                'exampleThumbnail'
            ]
        },
        {
            category: 'exampleFiles',
            items: [
                'exampleListFiles',
                'exampleFileInfo',
                'exampleReencode',
                'exampleDelete'
            ]
        }
    ];

    const els = {
        classicBtn: $('modeClassicBtn'),
        aiBtn: $('modeAiBtn'),
        notice: $('modeNotice'),
        settingsBtn: $('aiSettingsBtn'),
        banner: $('aiSetupBanner'),
        bannerText: $('aiSetupText'),
        bannerBtn: $('aiSetupBtn'),
        messages: $('aiMessages'),
        progress: $('aiProgress'),
        modelHint: $('aiModelHint'),
        input: $<HTMLTextAreaElement>('aiInput'),
        sendBtn: $<HTMLButtonElement>('aiSendBtn'),
        stopBtn: $<HTMLButtonElement>('aiStopBtn'),
        newChatBtn: $<HTMLButtonElement>('aiNewChatBtn'),
        settingsModal: $('aiSettingsModal'),
        providerSelect: $<HTMLSelectElement>('aiProviderSelect'),
        modelInput: $<HTMLInputElement>('aiModelInput'),
        baseUrlField: $('aiBaseUrlField'),
        baseUrlInput: $<HTMLInputElement>('aiBaseUrlInput'),
        transcriptInputChars: $<HTMLInputElement>('aiTranscriptInputChars'),
        thinkingField: $('aiThinkingField'),
        thinkingSelect: $<HTMLSelectElement>('aiThinkingSelect'),
        keyField: $('aiKeyField'),
        keyInput: $<HTMLInputElement>('aiKeyInput'),
        keySaveBtn: $('aiKeySaveBtn'),
        keyRemoveBtn: $<HTMLButtonElement>('aiKeyRemoveBtn'),
        keyStatus: $('aiKeyStatus'),
        keyHelp: $('aiKeyHelp'),
        keyHelpLink: $('aiKeyHelpLink'),
        confirmSelect: $<HTMLSelectElement>('aiConfirmSelect'),
        privacyNote: $('aiPrivacyNote'),
        testResult: $('aiTestResult'),
        testBtn: $<HTMLButtonElement>('aiTestBtn'),
        settingsCancelBtn: $('aiSettingsCancelBtn'),
        settingsSaveBtn: $<HTMLButtonElement>('aiSettingsSaveBtn'),
        historySwitch: $<HTMLDialogElement>('aiHistorySwitch'),
        historySwitchMessage: $('aiHistorySwitchMessage'),
        confirmModal: $('aiConfirmModal'),
        confirmDesc: $('aiConfirmDescription'),
        confirmRisk: $('aiConfirmRisk'),
        confirmAllow: $('aiConfirmAllowBtn'),
        confirmDeny: $('aiConfirmDenyBtn')
    };

    let settings: AiSettings | null = null;
    let mode: Mode = 'classic';
    let busy = false;
    let noticeTimer: number | undefined;
    let pendingConfirmId: string | null = null;
    let assistantBubblesThisTurn = 0;
    let streamingBubble: HTMLDivElement | null = null;
    let streamingText = '';
    let lastAssistantText = '';
    let retryTimer: number | null = null;
    const steps = new Map<string, ToolStep>();

    // ------------------------------------------------------------------ helpers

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

    function providerLabel(id: string, label: string) {
        if (id === 'openai-compatible') return t('compatibleProvider');
        if (id === 'ollama') return t('ollamaProvider');
        return label;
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

    function getContext(): import('./llm/types.js').AiContext {
        return {
            downloadFolder: document.querySelector<HTMLInputElement>('#downloadFolder')?.value.trim() ?? '',
            browser: document.querySelector<HTMLSelectElement>('#browser')?.value ?? '',
            proxy: window.SharedContext.getProxyUrl()
        };
    }

    function classicTaskRunning() {
        const controls = document.getElementById('cancelActionControls');
        return Boolean(controls && controls.style.display !== 'none' && controls.dataset.readOnly !== 'true');
    }

    function scrollMessagesToBottom() {
        if (!els.messages) return;
        els.messages.scrollTop = els.messages.scrollHeight;
        if (typeof requestAnimationFrame === 'function') {
            requestAnimationFrame(() => {
                if (els.messages) els.messages.scrollTop = els.messages.scrollHeight;
            });
        }
    }

    function append(el: HTMLElement) {
        clearEmptyHint();
        els.messages.appendChild(el);
        scrollMessagesToBottom();
    }

    function openLink(url: string) {
        // Only http(s) links are ever rendered, but check again before handing a URL to the OS.
        if (window.MarkdownLite && window.MarkdownLite.isSafeUrl(url)) window.vidButler.openExternal(url);
    }

    // Assistant text is Markdown. It is rendered with DOM calls only (see markdown.ts), so model or
    // website text can never inject markup. If anything goes wrong we fall back to plain text.
    function fillMessage(el: HTMLElement, kind: MessageKind, text: string) {
        el.dataset.rawText = text;
        if (kind === 'assistant' && window.MarkdownLite) {
            try {
                el.classList.add('md');
                el.textContent = '';
                el.appendChild(window.MarkdownLite.render(text, document, { onLink: openLink }));
                return;
            } catch (err) {
                console.error('Markdown rendering failed, showing plain text:', err);
                el.classList.remove('md');
                el.textContent = '';
            }
        }
        el.textContent = text;
    }

    function addMessage(kind: MessageKind, text: string) {
        if (kind === 'assistant') {
            const last = els.messages.lastElementChild;
            if (last instanceof HTMLElement && last.dataset.rawText && last.dataset.rawText.trim() === String(text).trim()) {
                return last;
            }
        }
        const el = document.createElement('div');
        el.className = `ai-msg ${kind}`;
        fillMessage(el, kind, text);
        append(el);
        return el;
    }

    function updateStreamingMessage(text?: string, done = false) {
        if (!streamingBubble) {
            streamingBubble = document.createElement('div');
            streamingBubble.className = 'ai-msg assistant';
            append(streamingBubble);
        }
        if (text !== undefined) fillMessage(streamingBubble, 'assistant', text);
        scrollMessagesToBottom();
        if (done) {
            const finalText = (text ?? streamingText) || '';
            fillMessage(streamingBubble, 'assistant', finalText);
            lastAssistantText = finalText;
            assistantBubblesThisTurn += 1;
            streamingBubble = null;
            streamingText = '';
            scrollMessagesToBottom();
        }
    }

    function clearEmptyHint() {
        const hint = els.messages.querySelector('.ai-empty-hint');
        if (hint) hint.remove();
    }

    function renderEmptyHint() {
        els.messages.textContent = '';
        const hint = document.createElement('div');
        hint.className = 'ai-empty-hint';
        const title = document.createElement('div');
        title.className = 'ai-empty-title';
        title.textContent = t('examplesIntro');
        hint.appendChild(title);

        const groupsContainer = document.createElement('div');
        groupsContainer.className = 'ai-example-groups';

        for (const group of EXAMPLE_GROUPS) {
            const section = document.createElement('div');
            section.className = 'ai-example-group';

            const catTitle = document.createElement('div');
            catTitle.className = 'ai-example-cat';
            catTitle.textContent = t(group.category);
            section.appendChild(catTitle);

            const list = document.createElement('ul');
            list.className = 'ai-example-list';
            for (const exampleKey of group.items) {
                const example = t(exampleKey);
                const item = document.createElement('li');
                const btn = document.createElement('button');
                btn.type = 'button';
                btn.className = 'ai-example';
                btn.textContent = example;
                btn.addEventListener('click', () => {
                    els.input.value = example;
                    els.input.focus();
                });
                item.appendChild(btn);
                list.appendChild(item);
            }
            section.appendChild(list);
            groupsContainer.appendChild(section);
        }

        hint.appendChild(groupsContainer);
        els.messages.appendChild(hint);
    }

    // ------------------------------------------------------------------ mode switch

    function applyMode(next: Mode) {
        mode = next;
        document.body.dataset.mode = next;
        const isAi = next === 'ai';
        els.classicBtn.classList.toggle('active', !isAi);
        els.aiBtn.classList.toggle('active', isAi);
        els.classicBtn.setAttribute('aria-pressed', String(!isAi));
        els.aiBtn.setAttribute('aria-pressed', String(isAi));
        els.settingsBtn.style.display = isAi ? '' : 'none';
        refreshBanner();
        if (isAi) els.input.focus();
    }

    async function switchMode(next: Mode) {
        if (next === mode) return;
        if (classicTaskRunning()) {
            showNotice(t('classicBusy'));
            return;
        }
        if (busy) {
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

    // ------------------------------------------------------------------ chat

    function clearRetryProgress() {
        if (retryTimer) {
            window.clearInterval(retryTimer);
            retryTimer = null;
            els.progress.textContent = '';
        }
        els.progress.classList.remove('retrying');
    }

    function startRetryProgress(event: Extract<AiEvent, { type: 'retrying' }>) {
        clearRetryProgress();
        els.progress.classList.add('retrying');
        const startTime = Date.now();
        const deadline = startTime + Math.max(0, event.delayMs || 0);

        function tick() {
            const details = t('retryDetails', {
                provider: event.provider, reason: event.reason, attempt: event.attempt, total: event.retries
            });
            const now = Date.now();
            if (now < deadline) {
                const secondsLeft = Math.max(1, Math.ceil((deadline - now) / 1000));
                els.progress.textContent = t('retryIn', { seconds: secondsLeft, details });
            } else {
                const elapsedSinceRetry = Math.floor((now - deadline) / 1000);
                const elapsedText = elapsedSinceRetry > 0 ? ` (${elapsedSinceRetry}s)` : '';
                els.progress.textContent = t('retryNow', { details }) + elapsedText;
            }
        }

        tick();
        retryTimer = window.setInterval(tick, 250);
    }

    function setBusy(value: boolean) {
        busy = value;
        els.sendBtn.disabled = value;
        els.sendBtn.style.display = value ? 'none' : '';
        els.input.disabled = value;
        els.newChatBtn.disabled = value;
        els.stopBtn.style.display = value ? '' : 'none';
        els.stopBtn.disabled = false;
        window.UiLanguage.label(els.stopBtn, 'stop');
        if (!value) {
            clearRetryProgress();
            els.progress.textContent = '';
            hideConfirm();
            els.input.focus();
        }
        scrollMessagesToBottom();
    }

    function describeError(error: AiFailure) {
        const contextKeys = { folder: 'missingAiFolder', browser: 'invalidAiBrowser', proxy: 'invalidAiProxy' };
        const needsSettings = !error.contextField && ['auth', 'not_found', 'settings'].includes(error.kind);
        return {
            text: error.contextField ? t(contextKeys[error.contextField]) : error.message,
            needsSettings,
            needsFolder: error.contextField === 'folder',
            rateLimited: error.kind === 'rate_limit'
        };
    }

    function addError(error: AiFailure) {
        const info = describeError(error);
        const el = document.createElement('div');
        el.className = 'ai-msg error';
        el.setAttribute('role', 'alert');
        el.textContent = info.text;
        if (info.rateLimited) {
            const hint = document.createElement('div');
            hint.textContent = t('classicTip');
            el.appendChild(hint);
        }
        if (info.needsFolder) {
            const btn = document.createElement('button');
            btn.type = 'button';
            btn.textContent = t('chooseDownloadFolder');
            btn.addEventListener('click', () => {
                if (typeof window.chooseFolder === 'function') {
                    window.chooseFolder();
                } else {
                    const folderEl = document.getElementById('downloadFolder');
                    if (folderEl) folderEl.focus();
                }
            });
            el.appendChild(btn);
        }
        if (info.needsSettings) {
            const btn = document.createElement('button');
            btn.type = 'button';
            btn.textContent = t('openAiSettings');
            btn.addEventListener('click', openSettings);
            el.appendChild(btn);
        }
        append(el);
    }

    async function sendMessage() {
        const text = els.input.value.trim();
        if (!text || busy) return;

        clearRetryProgress();
        addMessage('user', text);
        els.input.value = '';
        assistantBubblesThisTurn = 0;
        lastAssistantText = '';
        streamingText = '';
        setBusy(true);
        els.progress.textContent = t('thinking');
        scrollMessagesToBottom();
        try {
            const res = await api.send(text, getContext());
            if (!res.ok) {
                if (streamingBubble) {
                    streamingBubble.remove();
                    streamingBubble = null;
                    streamingText = '';
                }
                addError(res.error);
            } else if (res.stoppedBecause === 'aborted') {
                if (streamingBubble) {
                    streamingBubble.remove();
                    streamingBubble = null;
                    streamingText = '';
                }
                addMessage('assistant', t('aiStopped'));
            } else {
                const answerText = (res.text || '').trim();
                if (streamingBubble) {
                    // Finalize the in-progress streaming bubble with the complete text
                    updateStreamingMessage(answerText || streamingText, true);
                } else if (assistantBubblesThisTurn === 0) {
                    // The answer normally arrives as an 'assistant_text' event. If it did not, show the
                    // returned text so the user is never left without a reply.
                    const fallbackText = answerText || t('noAssistantText');
                    lastAssistantText = fallbackText;
                    assistantBubblesThisTurn += 1;
                    addMessage('assistant', fallbackText);
                }
            }
        } catch (err) {
            if (streamingBubble) {
                streamingBubble.remove();
                streamingBubble = null;
                streamingText = '';
            }
            addError({ kind: 'unexpected', message: t('assistantError') });
            console.error(err);
        } finally {
            setBusy(false);
        }
    }

    async function stop() {
        clearRetryProgress();
        els.stopBtn.disabled = true;
        window.UiLanguage.label(els.stopBtn, 'stopping');
        hideConfirm();
        await api.cancel();
    }

    async function newChat() {
        if (busy) return;
        const ok = await api.reset();
        if (ok) clearChat();
    }

    function clearChat() {
        steps.clear();
        streamingBubble = null;
        streamingText = '';
        renderEmptyHint();
    }

    function summarizeResult(name: string, result: Record<string, unknown>) {
        if (!result) return '';
        if (result.errorKind === 'subtitle_unavailable') return t('noSubtitles');
        if (result.error) return String(result.error);
        if (name === 'get_video_transcript') {
            const { from, through } = result;
            return typeof from === 'string' && from && typeof through === 'string' && through
                ? t('captionRange', { from, through }) : '';
        }
        if (typeof result.deleted_count === 'number') {
            const skipped = typeof result.skipped_count === 'number' && result.skipped_count > 0
                ? ` (${t('skippedFiles', { count: result.skipped_count })})` : '';
            return t('deletedFiles', { count: result.deleted_count }) + skipped;
        }
        if (typeof result.subtitle_count === 'number') return t('subtitleCount', { count: result.subtitle_count });
        if (typeof result.total_files === 'number') return t('fileCount', { count: result.total_files });
        if (result.title) return String(result.title);
        if (result.message) return String(result.message);
        if (Array.isArray(result.files) && result.files.length > 0) {
            return t('savedFiles', { files: result.files.join(', ') });
        }
        if (name === 'list_formats') return t('formatsReady');
        return '';
    }

    function handleEvent(event: AiEvent) {
        switch (event.type) {
            case 'assistant_text':
                clearRetryProgress();
                if (event.text) {
                    const text = event.text.trim();
                    if (streamingBubble) {
                        updateStreamingMessage(text, true);
                        break;
                    }
                    if (text === lastAssistantText.trim()) break;
                    lastAssistantText = text;
                    assistantBubblesThisTurn += 1;
                    addMessage('assistant', text);
                }
                break;
            case 'assistant_delta':
                clearRetryProgress();
                if (event.text && busy) {
                    streamingText += event.text;
                    updateStreamingMessage(streamingText);
                }
                break;
            case 'progress':
                clearRetryProgress();
                els.progress.textContent = event.text;
                break;
            case 'retrying':
                startRetryProgress(event);
                break;
            case 'tool_start': {
                clearRetryProgress();
                const description = describeTool(event.name, event.args) || event.description;
                const el = document.createElement('div');
                el.className = 'ai-step running';
                const title = document.createElement('div');
                title.textContent = `⏳ ${description}`;
                const detail = document.createElement('div');
                detail.className = 'ai-step-detail';
                el.append(title, detail);
                steps.set(event.id, { el, title, detail, description });
                append(el);
                break;
            }
            case 'tool_result': {
                clearRetryProgress();
                const step = steps.get(event.id);
                if (!step) break;
                const failed = !event.ok || event.cancelled;
                step.el.className = `ai-step ${failed ? 'fail' : 'ok'}`;
                step.title.textContent = `${event.cancelled ? '⏹' : failed ? '✗' : '✓'} ${step.description}`;
                const summary = event.cancelled ? '' : summarizeResult(event.name, event.result);
                step.detail.textContent = summary.length > 300 ? `${summary.slice(0, 300)}…` : summary;

                if (event.name === 'list_formats' && event.result && typeof event.result.output === 'string' && event.result.output.trim()) {
                    const expander = document.createElement('details');
                    expander.className = 'ai-step-expander';
                    const summaryEl = document.createElement('summary');
                    summaryEl.textContent = t('fullFormatList');
                    const pre = document.createElement('pre');
                    pre.className = 'ai-step-raw';
                    pre.textContent = event.result.output.trim();
                    expander.append(summaryEl, pre);
                    step.detail.append(expander);
                }

                els.progress.textContent = t('thinking');
                scrollMessagesToBottom();
                break;
            }
            case 'tool_denied': {
                clearRetryProgress();
                const el = document.createElement('div');
                el.className = 'ai-step denied';
                el.textContent = '⊘ ' + t('actionDeclined', { description: describeTool(event.name, event.args) || event.description });
                append(el);
                hideConfirm();
                break;
            }
            case 'confirm_request':
                clearRetryProgress();
                showConfirm(event);
                break;
            default:
                break;
        }
    }

    // ------------------------------------------------------------------ confirmation dialog

    function describeTool(name: string, args: Record<string, unknown> = {}) {
        const url = String(args.url || t('toolVideoLabel'));
        const file = String(args.file || t('toolMediaLabel'));
        const lang = String(args.lang || t('toolSelected'));
        const format = !args.format || args.format === 'best' ? t('toolBest') : String(args.format);
        switch (name) {
            case 'get_online_video_info': return t('toolVideoInfo', { url });
            case 'list_formats': return t('toolFormats', { url });
            case 'list_subtitles': return t('toolSubtitles', { url });
            case 'get_video_transcript': return t('toolTranscript', { url });
            case 'download_video': return t(args.playlist === true ? 'toolPlaylist' : 'toolVideo', { url }) +
                (args.height ? ` (${args.height}p)` : '') + (args.max_height ? ` (${t('toolMaxHeight', { height: Number(args.max_height) })})` : '') +
                (args.format_code ? ` (${t('toolFormatCode', { code: String(args.format_code) })})` : '') + (args.compatible === true ? ` (${t('toolCompatible')})` : '') + (args.container ? ` [${args.container}]` : '');
            case 'download_audio': return t('toolAudio', { url, format });
            case 'download_thumbnail': return t('toolThumbnail', { url });
            case 'download_subtitles': return t('toolDownloadSubtitles', { url, lang });
            case 'download_section': return t('toolClip', { media: t(args.media_type === 'audio' ? 'toolAudioLabel' : 'toolVideoLabel'), start: String(args.start_time), end: String(args.end_time), url });
            case 'get_local_media_info': return t('toolLocalInfo', { file });
            case 'download_with_hardsub': return t('toolHardsub', { url, lang, codec: String(args.codec || 'h264'), position: t(args.position === 'top' ? 'toolPositionTop' : 'toolPositionBottom') });
            case 'reencode_mp4': return /\.mp4$/i.test(file) ? t('toolReencode', { file }) : `${t('reencode')} "${file}" → MP4 (H.264/AAC)`;
            case 'extract_audio_from_file': return t('toolExtractAudio', { file: String(args.file || t('toolVideoLabel')), format });
            case 'list_downloads': return t('toolFileList');
            case 'delete_files': {
                const files = Array.isArray(args.files) ? args.files : [];
                return t('toolDelete', { count: files.length, files: files.join(', ') });
            }
            default: return '';
        }
    }

    function showConfirm(request: Extract<AiEvent, { type: 'confirm_request' }>) {
        pendingConfirmId = request.requestId;
        els.confirmDesc.textContent = describeTool(request.name, request.args) || request.description;
        els.confirmRisk.textContent =
            (request.foreign ? t('foreignUrl') : request.reason) ||
            (request.risk === 'high'
                ? t('highRisk')
                : '');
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

    // ------------------------------------------------------------------ settings dialog

    let settingsReturnFocus: Element | null = null;

    function populateProviderSelect() {
        if (!settings) return;
        els.providerSelect.textContent = '';
        const ids = new Set([...PROVIDER_ORDER, ...Object.keys(settings.providers)]);
        for (const id of ids) {
            const info = settings.providers[id];
            if (!info) continue;
            const option = document.createElement('option');
            option.value = id;
            option.textContent = providerLabel(id, info.label);
            els.providerSelect.appendChild(option);
        }
        els.providerSelect.value = settings.provider;
    }

    let transcriptLimitEdited = false;

    function renderTranscriptLimit() {
        transcriptLimitEdited = false;
        const id = els.providerSelect.value;
        const info = settings?.providers[id];
        let value: number | undefined;
        if (info) {
            try {
                const base = els.baseUrlInput.value.trim() || info.defaultBaseUrl;
                const url = base ? new URL(base) : undefined;
                const server = url ? url.origin + url.pathname.replace(/\/+$/, '') : '';
                const model = els.modelInput.value.trim() || info.defaultModel;
                value = settings?.transcriptLimits?.[`${id}\n${server}\n${model}`];
            } catch { /* The server URL is validated when saved. */ }
        }
        els.transcriptInputChars.value = value ? String(value) : '';
    }

    function renderProviderFields() {
        const id = els.providerSelect.value;
        const info = settings?.providers[id];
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
        $('aiThinkingHint').textContent = info.supportsReasoningEffort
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
        if (!settings) return;
        const id = els.providerSelect.value;
        const info = settings.providers[id];
        if (!info) return;
        const parts = [];
        parts.push(info.hasApiKey ? t('keySaved') : info.needsApiKey ? t('noKeySaved') : t('noOptionalKey'));
        if (!settings.keyStorageSecure) {
            parts.push(t('noSecureStorage'));
        }
        els.keyStatus.textContent = parts.join(' ');
        els.keyStatus.classList.toggle('warn', !settings.keyStorageSecure);
        els.keyRemoveBtn.disabled = !info.hasApiKey;
    }

    async function openSettings() {
        const res = await api.getSettings();
        if (!res.ok) {
            showNotice([t('loadAiFailed'), res.error].filter(Boolean).join(' '));
            return;
        }
        settings = res.settings;
        populateProviderSelect();
        els.confirmSelect.value = settings.confirmMode;
        renderProviderFields();
        refreshModelHint();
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
        const info = settings?.providers[id];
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
        settings = res.settings;
        els.keyInput.value = '';
        renderKeyStatus();
        els.testResult.className = 'ai-test-result ok';
        els.testResult.textContent = res.persisted ? '✓ ' + t('keySavedSecurely') : '✓ ' + t('sessionKey');
        return true;
    }

    async function removeKey() {
        const res = await api.removeApiKey(els.providerSelect.value);
        if (res.ok) {
            settings = res.settings;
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
        const info = settings?.providers[id];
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
            settings = res.settings;
            if (historyMode === 'fresh') clearChat();
            refreshModelHint();
            refreshBanner();
            if (typedKey && !(await saveKey(id, typedKey))) return;
            closeSettings();
            refreshBanner();
        } finally {
            els.settingsSaveBtn.disabled = false;
        }
    }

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

    // ------------------------------------------------------------------ wiring

    els.classicBtn.addEventListener('click', () => switchMode('classic'));
    els.aiBtn.addEventListener('click', () => switchMode('ai'));
    els.settingsBtn.addEventListener('click', openSettings);
    els.bannerBtn.addEventListener('click', openSettings);

    els.sendBtn.addEventListener('click', sendMessage);
    els.stopBtn.addEventListener('click', stop);
    els.newChatBtn.addEventListener('click', newChat);
    els.input.addEventListener('keydown', (e) => {
        // Do not send while an IME (Chinese/Japanese/Korean input) is composing text.
        if (e.key === 'Enter' && !e.shiftKey && !e.isComposing && e.keyCode !== 229) {
            e.preventDefault();
            sendMessage();
        }
    });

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

    els.confirmAllow.addEventListener('click', () => answerConfirm(true));
    els.confirmDeny.addEventListener('click', () => answerConfirm(false));

    document.addEventListener('keydown', (e) => {
        if (els.historySwitch.open) return;
        if (els.confirmModal.style.display !== 'none') {
            if (e.key === 'Escape') answerConfirm(false);
            else trapFocus(e, els.confirmModal);
        } else if (els.settingsModal.style.display !== 'none') {
            if (e.key === 'Escape') closeSettings();
            else trapFocus(e, els.settingsModal);
        }
    });

    api.onEvent(handleEvent);
    document.addEventListener('ui-language-changed', () => {
        refreshBanner();
        showNotice('');
        if (els.messages.querySelector('.ai-empty-hint')) renderEmptyHint();
    });

    renderEmptyHint();
    api.getSettings().then((res) => {
        if (!res.ok) return;
        settings = res.settings;
        applyMode(settings.mode);
        refreshModelHint();
    });
})();
