import { bindAboutDialog } from './classic/about';
import { bindClassicConfirmations } from './classic/confirmations';
import { runCommand, updateFormatCodeVisibility } from './classic/downloads';
import { chooseFolder, setupInitialDownloadFolder, setupPreferences } from './classic/preferences';
import { checkForAppUpdate, showUpdateModal } from './classic/updates';

window.chooseFolder = chooseFolder;
window.checkUpdate = () => checkForAppUpdate();
window.runCommand = runCommand;
window.showUpdateModal = showUpdateModal;

document.addEventListener('DOMContentLoaded', async () => {
    const chooseFolderBtn = document.getElementById('chooseFolderBtn');
    if (chooseFolderBtn) chooseFolderBtn.addEventListener('click', () => window.chooseFolder());

    const runCommandBtn = document.getElementById('runCommandBtn');
    if (runCommandBtn) runCommandBtn.addEventListener('click', () => window.runCommand());

    const checkUpdateBtn = document.getElementById('checkUpdateBtn');
    if (checkUpdateBtn) checkUpdateBtn.addEventListener('click', () => window.checkUpdate());

    const actionSelect = document.getElementById('action') as HTMLSelectElement | null;
    if (actionSelect) {
        actionSelect.addEventListener('change', updateFormatCodeVisibility);
        updateFormatCodeVisibility();
    }

    if (!window.vidButler) {
        for (const button of [chooseFolderBtn, runCommandBtn, checkUpdateBtn, document.getElementById('appInfoBtn')]) {
            if (button instanceof HTMLButtonElement) button.disabled = true;
        }
    }

    const folder = await setupPreferences();
    const initialFolderSetup = setupInitialDownloadFolder(folder);
    bindClassicConfirmations();
    bindAboutDialog(checkUpdateBtn);
    void initialFolderSetup.then(() => checkForAppUpdate(true));
});
