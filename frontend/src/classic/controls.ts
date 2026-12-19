export const classicText = window.UiLanguage.text;

export function classicElement<T extends HTMLElement = HTMLElement>(id: string): T {
    const element = document.getElementById(id);
    if (!element) throw new Error(`Missing Classic control: ${id}`);
    return element as T;
}

export function classicErrorMessage(error: unknown): string {
    if (error && typeof error === 'object' && 'message' in error && typeof error.message === 'string' && error.message) {
        return error.message;
    }
    return String(error);
}
