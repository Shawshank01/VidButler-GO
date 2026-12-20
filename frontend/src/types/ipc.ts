import type { AiEvent, AiSendResult, AiSettingsSnapshot, AiSettingsUpdate, AiTestConnectionOptions } from '../llm/types.js';
import type { AppInfo, ClassicPreferences, ClassicResult, DeleteResult, DependencyReport, SubtitleListing, UpdateCheck } from '../../bindings/github.com/Shawshank01/VidButler-GO/internal/desktop/models';

type DownloadAction = 'formats' | 'thumbnail' | 'download' | 'download-to-reencode';

interface HardsubOptions {
    url: string;
    subtitleLang: string;
    subtitleType: string;
    codec: string;
    subtitlePosition: string;
}

type ClassicUpdate = Partial<Omit<ClassicPreferences, 'systemLanguage' | 'initialDownloadFolder' | 'downloadFolder'>>;
type AiSettingsResponse = { ok: true; settings: AiSettingsSnapshot } | { ok: false; error: string; historyTarget?: string; historyServer?: string };
type AiKeyResponse = { ok: true; settings: AiSettingsSnapshot; persisted: boolean } | { ok: false; error: string };

interface Invocations {
    'choose-folder': [[], string];
    'run-command': [[action: DownloadAction, url: string, format: string], ClassicResult];
    'check-app-update': [[onLaunch: boolean], UpdateCheck];
    'download-app-update': [[version: string], void];
    'install-app-update': [[version: string], void];
    'get-current-version': [[], string];
    'get-app-info': [[], AppInfo];
    'delete-local-data': [[], DeleteResult];
    'check-dependencies': [[], DependencyReport];
    're-encode-files': [[files: string[]], ClassicResult];
    'open-external': [[url: string], boolean];
    'list-subtitles': [[url: string], SubtitleListing];
    'download-with-hardsub': [[options: HardsubOptions], ClassicResult];
    'cancel-command': [[], boolean];
    'confirm-classic': [[requestId: string, allow: boolean], boolean];
    'confirm-classic-choice': [[requestId: string, choice: string], boolean];
    'delete-temporary-files': [[paths: string[]], void];
    'get-settings': [[], ClassicPreferences];
    'set-settings': [[updates: ClassicUpdate], ClassicPreferences];
    'ai-get-settings': [[], AiSettingsResponse];
    'ai-set-settings': [[update: AiSettingsUpdate], AiSettingsResponse];
    'ai-set-api-key': [[type: string, apiKey: string], AiKeyResponse];
    'ai-remove-api-key': [[type: string], AiSettingsResponse];
    'ai-test-connection': [[overrides?: AiTestConnectionOptions], { ok: boolean; message: string }];
    'ai-send': [[message: string], AiSendResult];
    'ai-cancel': [[], boolean];
    'ai-reset': [[], boolean];
    'ai-confirm-response': [[requestId: string, approved: boolean], boolean];
}

export interface IpcEvents {
    'download-progress': string;
    'classic-confirm':
        | {
              requestId: string;
              kind: 'hardsub' | 'reencode';
              file: string;
          }
        | {
              requestId: string;
              kind: 'playlist';
              action: 'download' | 'download-to-reencode' | 'thumbnail' | 'formats';
              count: number;
              knownTotal: boolean;
              entries?: { index: number; title: string; duration?: string; upcoming?: boolean }[] | null;
              selected?: number[] | null;
              title?: string;
          };
    'app-update-progress': {
        written: number;
        total: number;
    };
    'ai-event': AiEvent;
}

export type InvokeChannel = keyof Invocations;
export type InvokeArgs<C extends InvokeChannel> = Invocations[C][0];
export type InvokeResult<C extends InvokeChannel> = Invocations[C][1];
export type InvokeMethod<C extends InvokeChannel> = (...args: InvokeArgs<C>) => Promise<InvokeResult<C>>;
export type EventMethod<C extends keyof IpcEvents> = (callback: (payload: IpcEvents[C]) => void) => () => void;
