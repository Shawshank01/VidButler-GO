import * as Native from '../bindings/github.com/Shawshank01/VidButler-GO/internal/desktop/desktop';
import { Events } from '@wailsio/runtime';
import type { AISettingsSnapshot, ClassicRequest } from '../bindings/github.com/Shawshank01/VidButler-GO/internal/desktop/models';
import type { DesktopAPI } from './types/desktop';
import type { InvokeArgs, InvokeResult } from './types/ipc';

const platform = /Mac/.test(navigator.platform) ? 'darwin' : /Win/.test(navigator.platform) ? 'win32' : 'linux';
let pendingSettings: Promise<unknown> = Promise.resolve();
function errorMessage(error: unknown): string {
    return error instanceof Error ? error.message : String(error);
}

type MediaRequest =
    | { action: InvokeArgs<'run-command'>[0]; url: string; format: string }
    | { action: 'reencode'; files: string[] }
    | { action: 'subtitle'; url: string; lang: string; subtitleType: string }
    | { action: 'hardsub'; url: string; lang: string; subtitleType: string; codec: string; position: string };

async function classic(request: MediaRequest) {
    await pendingSettings;
    const payload: ClassicRequest = { url:'', format:'', subtitleType:'', lang:'', codec:'', position:'', ...request };
    return Native.Classic(payload);
}
async function settingsResult(call: Promise<AISettingsSnapshot>): Promise<InvokeResult<'ai-get-settings'>> {
    try {
        const settings = await call;
        const { historyTarget, historyServer, mode, providers } = settings;
        if (historyTarget) return { ok:false, error:'', historyTarget, historyServer };
        if (!providers || (mode !== 'ai' && mode !== 'classic')) throw new Error('Invalid AI settings response');
        return { ok:true, settings: { ...settings, mode, providers } };
    } catch (error) {
        return { ok:false, error:errorMessage(error) };
    }
}

const bridge: DesktopAPI = {
    platform,
    getCurrentVersion: Native.CurrentVersion,
    getAppInfo: Native.GetAppInfo,
    checkAppUpdate: Native.CheckAppUpdate,
    downloadAppUpdate: Native.DownloadAppUpdate,
    installAppUpdate: Native.InstallAppUpdate,
    onUpdateProgress: cb => Events.On('app-update-progress', event => cb(event.data as Parameters<typeof cb>[0])),
    deleteLocalData: Native.DeleteData,
    checkDependencies: Native.Dependencies,
    chooseFolder: Native.ChooseFolder,
    setupDownloadFolder: Native.SetupDownloadFolder,
    runCommand: (action,url,format) => classic({action,url,format}),
    reEncodeFiles: files => classic({action:'reencode',files}),
    listSubtitles: async url => { await pendingSettings; return Native.ListSubtitles(url); },
    downloadWithHardsub: o => classic({action:'hardsub',url:o.url,lang:o.subtitleLang,subtitleType:o.subtitleType,codec:o.codec,position:o.subtitlePosition}),
    downloadSubtitle: (url,lang,subtitleType) => classic({action:'subtitle',url,lang,subtitleType}),
    deleteTemporaryFiles: Native.Cleanup,
    openExternal: Native.OpenExternal,
    openFilesAndFoldersSettings: async () =>
        await Native.OpenExternal('x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_FilesAndFolders') ||
        await Native.OpenExternal('x-apple.systempreferences:com.apple.preference.security?Privacy_FilesAndFolders'),
    getSettings: Native.ClassicSettings,
    setSettings: (updates) => {
        const save = pendingSettings.then(() => Native.SaveClassic(updates));
        // The caller sees the save error. Later operations only wait for the attempt to finish.
        pendingSettings = save.catch(() => {});
        return save;
    },
    cancelCommand: Native.Cancel,
    cancelClassicQuery: Native.CancelClassicQuery,
    confirmClassic: Native.Confirm,
    confirmClassicChoice: Native.ConfirmChoice,
    onClassicConfirm: cb => Events.On('classic-confirm', event => cb(event.data as Parameters<typeof cb>[0])),
    onProgress: cb => Events.On('download-progress', event => cb(String(event.data))),
    ai: {
        getSettings: () => settingsResult(Native.AISettings()),
        setSettings: update => settingsResult(Native.SaveAI({ mode:'',provider:'',confirmMode:'',providerConfig:null,historyMode:'',historyTarget:'',...update })),
        setApiKey: async (id,key) => {
            try { const persisted = await Native.SaveKey(id,key); return {...await settingsResult(Native.AISettings()), persisted}; }
            catch (error) { return {ok:false,error:errorMessage(error)}; }
        },
        removeApiKey: async id => { try { await Native.RemoveKey(id); return settingsResult(Native.AISettings()); } catch(error) { return {ok:false,error:errorMessage(error)}; } },
        testConnection: async options => {
            try {
                const message = await Native.TestConnection({type:'',apiKey:'',...options});
                return {ok:true,message};
            }
            catch(error) { return {ok:false,message:errorMessage(error)}; }
        },
        send: async text => {
            await pendingSettings;
            const reply = await Native.Chat(text);
            if (reply.ok) return { ...reply, ok:true };
            if (!reply.error) throw new Error('Missing chat error detail');
            return { ok:false, error:reply.error };
        },
        reset: Native.Reset,
        cancel: Native.Cancel,
        confirm: Native.Confirm,
        onEvent: cb => Events.On('ai-event', event => cb(event.data as Parameters<typeof cb>[0])),
    },
};
// A standalone file preview has no native owner for a command or confirmation.
if (location.protocol !== 'file:') window.vidButler = bridge;
