import type { AiSettingsSnapshot } from '../llm/types.js';
import type { EventMethod, InvokeMethod, InvokeResult } from './ipc.ts';

interface AiApi {
    getSettings: InvokeMethod<'ai-get-settings'>;
    setSettings: InvokeMethod<'ai-set-settings'>;
    setApiKey: InvokeMethod<'ai-set-api-key'>;
    removeApiKey: InvokeMethod<'ai-remove-api-key'>;
    testConnection: InvokeMethod<'ai-test-connection'>;
    send: InvokeMethod<'ai-send'>;
    cancel: InvokeMethod<'ai-cancel'>;
    reset: InvokeMethod<'ai-reset'>;
    confirm: InvokeMethod<'ai-confirm-response'>;
    onEvent: EventMethod<'ai-event'>;
}

export interface DesktopAPI {
    ai: AiApi;
    chooseFolder: InvokeMethod<'choose-folder'>;
    setupDownloadFolder: (choice: 'create' | 'choose' | 'cancel') => Promise<string>;
    runCommand: (action: string, url: string, format: string) => Promise<InvokeResult<'run-command'>>;
    downloadSubtitle: (url: string, lang: string, subtitleType: string) => Promise<InvokeResult<'run-command'>>;
    onProgress: EventMethod<'download-progress'>;
    getCurrentVersion: InvokeMethod<'get-current-version'>;
    getAppInfo: InvokeMethod<'get-app-info'>;
    checkAppUpdate: InvokeMethod<'check-app-update'>;
    downloadAppUpdate: InvokeMethod<'download-app-update'>;
    installAppUpdate: InvokeMethod<'install-app-update'>;
    onUpdateProgress: EventMethod<'app-update-progress'>;
    deleteLocalData: InvokeMethod<'delete-local-data'>;
    checkDependencies: InvokeMethod<'check-dependencies'>;
    reEncodeToMp4: InvokeMethod<'re-encode-to-mp4'>;
    reEncodeFiles: InvokeMethod<'re-encode-files'>;
    openExternal: InvokeMethod<'open-external'>;
    openFilesAndFoldersSettings: () => Promise<InvokeResult<'open-external'>>;
    platform: string;
    listSubtitles: InvokeMethod<'list-subtitles'>;
    downloadWithHardsub: InvokeMethod<'download-with-hardsub'>;
    /** Resolves to true if a task was running and has been cancelled. */
    cancelCommand: InvokeMethod<'cancel-command'>;
    cancelClassicQuery(): Promise<boolean>;
    confirmClassic: InvokeMethod<'confirm-classic'>;
    confirmClassicChoice: InvokeMethod<'confirm-classic-choice'>;
    onClassicConfirm: EventMethod<'classic-confirm'>;
    deleteTemporaryFiles: InvokeMethod<'delete-temporary-files'>;
    getSettings: InvokeMethod<'get-settings'>;
    setSettings: InvokeMethod<'set-settings'>;
}

declare global {
    type AiSettings = AiSettingsSnapshot;

    interface Window {
        vidButler: DesktopAPI;
        chooseFolder: () => Promise<void>;
        checkUpdate: () => Promise<void>;
        runCommand: () => Promise<void>;
    }
}
