import type { AiControls } from './controls';

const t = window.UiLanguage.text;

type MessageKind = 'user' | 'assistant';

const EXAMPLE_GROUPS = [
    {
        category: 'exampleDownload',
        items: [
            'example1080',
            'exampleAudio',
            'examplePlaylist',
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

export function createMessages(els: AiControls) {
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
                    // Keep the spaces around each localized placeholder for typing or pasting.
                    const parts = example.split(/<[^<>]+>/);
                    const position = parts[0].length;
                    els.input.value = parts.join('');
                    els.input.focus();
                    els.input.setSelectionRange(position, position);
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

    let streamingBubble: HTMLDivElement | null = null;
    let streamingText = '';
    let lastAssistantText: string | null = null;

    function discardStream() {
        streamingBubble?.remove();
        streamingBubble = null;
        streamingText = '';
    }

    function startTurn(text: string) {
        discardStream();
        lastAssistantText = null;
        addMessage('user', text);
    }

    function appendDelta(chunk: string) {
        streamingText += chunk;
        if (!streamingBubble) {
            streamingBubble = document.createElement('div');
            streamingBubble.className = 'ai-msg assistant';
            append(streamingBubble);
        }
        fillMessage(streamingBubble, 'assistant', streamingText);
        scrollMessagesToBottom();
    }

    function completeAssistantText(text: string) {
        if (streamingBubble) {
            fillMessage(streamingBubble, 'assistant', text);
            streamingBubble = null;
            streamingText = '';
            scrollMessagesToBottom();
        } else {
            if (!text || text === lastAssistantText) return;
            addMessage('assistant', text);
        }
        lastAssistantText = text;
    }

    // A turn may finish through the native reply before its final text event arrives.
    function finishTurn(reply: string) {
        if (streamingBubble) {
            completeAssistantText(reply.trim() || streamingText);
        } else if (lastAssistantText === null) {
            completeAssistantText(reply.trim() || t('noAssistantText'));
        }
    }

    return {
        append, addMessage, renderEmptyHint, scrollMessagesToBottom,
        startTurn, appendDelta, completeAssistantText, finishTurn, discardStream
    };
}
