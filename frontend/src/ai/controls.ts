import type { DesktopAPI } from '../types/desktop';

export type AiAPI = DesktopAPI['ai'];
export type AiControls = ReturnType<typeof getControls>;

function $<T extends HTMLElement = HTMLElement>(id: string): T {
    const element = document.getElementById(id);
    if (!element) throw new Error(`Missing AI control: ${id}`);
    return element as T;
}

export function getControls() {
    return {
        classicBtn: $('modeClassicBtn'),
        aiBtn: $('modeAiBtn'),
        notice: $('modeNotice'),
        settingsBtn: $<HTMLButtonElement>('aiSettingsBtn'),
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
        thinkingHint: $('aiThinkingHint'),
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
}
