import { renderTransfer } from '../transfer';
import type { AiControls, AiAPI } from './controls';
import type { AiEvent, AiSendResult } from '../llm/types';
import type { bindConfirmation } from './confirmation';
import { createMessages } from './messages';
import { describeTool, summarizeResult } from './tools';

const t = window.UiLanguage.text;

type AiFailure = Extract<AiSendResult, { ok: false }>['error'];
type ToolStep = { el: HTMLDivElement; title: HTMLDivElement; detail: HTMLDivElement; description: string };

function createExpander(label: string) {
    const details = document.createElement('details');
    details.className = 'ai-step-expander';
    const summary = document.createElement('summary');
    summary.textContent = label;
    details.append(summary);
    return details;
}

function appendPlaylist(parent: HTMLElement, result: Record<string, unknown>) {
    const { entries, playlist_count: total, known_total: known } = result;
    if (!Array.isArray(entries) || !entries.length || typeof total !== 'number') return;

    const count = known ? String(total) : `${total}+`;
    const details = createExpander(t('viewPlaylist', { count }));
    details.classList.add('ai-playlist');
    if (!known || entries.length < total) {
        const note = document.createElement('div');
        note.textContent = t('playlistPreview', { shown: entries.length, count });
        details.append(note);
    }

    const list = document.createElement('ol');
    list.tabIndex = 0;
    for (const entry of entries) {
        const row = document.createElement('li');
        row.value = entry.index;
        const title = document.createElement('span');
        title.textContent = entry.title?.trim() || t('playlistMissingDetails');
        row.append(title);
        if (entry.upcoming || entry.duration) {
            const detail = document.createElement('span');
            detail.textContent = entry.upcoming ? t('playlistUpcoming') : entry.duration;
            row.append(detail);
        }
        list.append(row);
    }
    details.append(list);
    parent.append(details);
}

export function bindChat(
    els: AiControls,
    api: AiAPI,
    confirmation: ReturnType<typeof bindConfirmation>,
    openSettings: () => void
) {
    const { showConfirm, hideConfirm } = confirmation;
    const messages = createMessages(els);
    const template = document.querySelector<HTMLTemplateElement>('#aiTransferTemplate')!;
    const transfer = template.content.firstElementChild!.cloneNode(true) as HTMLElement;
    const { append, renderEmptyHint, scrollMessagesToBottom } = messages;
    let busy = false;
    let retryTimer: number | null = null;
    const steps = new Map<string, ToolStep>();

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
        const contextKeys: Record<string, string> = { folder: 'missingAiFolder', browser: 'invalidAiBrowser', proxy: 'invalidAiProxy' };
        const needsSettings = !error.contextField && ['auth', 'not_found', 'settings'].includes(error.kind);
        return {
            text: error.contextField && contextKeys[error.contextField] ? t(contextKeys[error.contextField]) : error.message,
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
        messages.startTurn(text);
        els.input.value = '';
        setBusy(true);
        els.progress.textContent = t('thinking');
        scrollMessagesToBottom();
        try {
            const res = await api.send(text);
            if (!res.ok) {
                messages.discardStream();
                addError(res.error);
            } else if (res.stoppedBecause === 'aborted') {
                messages.discardStream();
                messages.addMessage('assistant', t('aiStopped'));
            } else {
                messages.finishTurn(res.text);
            }
        } catch (err) {
            messages.discardStream();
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
        messages.discardStream();
        renderEmptyHint();
    }

    function handleEvent(event: AiEvent) {
        switch (event.type) {
            case 'assistant_text':
                clearRetryProgress();
                if (event.text) messages.completeAssistantText(event.text.trim());
                break;
            case 'assistant_delta':
                clearRetryProgress();
                if (event.text && busy) messages.appendDelta(event.text);
                break;
            case 'progress':
                clearRetryProgress();
                if (renderTransfer(transfer, event.text)) {
                    if (transfer.parentElement !== els.progress) els.progress.replaceChildren(transfer);
                } else {
                    const batches = /^Translating subtitles (\(\d+\/\d+\))…$/.exec(event.text);
                    els.progress.textContent = batches ? `${t('translateCaptions')} ${batches[1]}…`
                        : event.text === 'Reading subtitles…' ? t('fetchingSubtitles')
                        : event.text === 'Downloading video…' ? t('downloading')
                        : event.text === 'Rendering translated subtitles…' ? t('renderCaptions')
                        : event.text;
                }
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

                if (!failed && event.name === 'get_online_video_info' && event.result.is_playlist) {
                    appendPlaylist(step.el, event.result);
                }
                if (event.name === 'list_formats' && event.result && typeof event.result.output === 'string' && event.result.output.trim()) {
                    const expander = createExpander(t('fullFormatList'));
                    const pre = document.createElement('pre');
                    pre.tabIndex = 0;
                    pre.textContent = event.result.output.trim();
                    expander.append(pre);
                    step.el.append(expander);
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

    api.onEvent(handleEvent);
    document.addEventListener('ui-language-changed', () => {
        if (els.messages.querySelector('.ai-empty-hint')) renderEmptyHint();
    });

    renderEmptyHint();

    return { clearChat, isBusy: () => busy };
}
