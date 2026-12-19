interface Window {
    showUpdateModal: typeof import('../classic/updates').showUpdateModal;
    LogClassification: {
        isProgressLine(line: string): boolean;
        isExtractorOrNoiseLine(line: string): boolean;
    };
    MarkdownLite?: {
        isSafeUrl(url: string): boolean;
        render(text: string, doc: Document, options?: { onLink?: (url: string) => void }): DocumentFragment;
    };
}
