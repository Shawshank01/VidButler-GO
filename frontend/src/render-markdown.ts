export function renderMarkdown(el: HTMLElement, text: string) {
    const markdown = window.MarkdownLite;
    if (markdown) {
        try {
            const content = markdown.render(text, document, {
                onLink(url) {
                    if (markdown.isSafeUrl(url)) window.vidButler.openExternal(url);
                }
            });
            el.replaceChildren(content);
            el.classList.add('md');
            return;
        } catch (err) {
            console.error('Markdown rendering failed, showing plain text:', err);
        }
    }
    el.classList.remove('md');
    el.textContent = text;
}
