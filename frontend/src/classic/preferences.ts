import { classicElement, classicErrorMessage, classicText } from './controls';
import { showConfirmModal } from './confirmations';

export async function chooseFolder() {
    if (!window.vidButler) return;
    try {
        const folder = await window.vidButler.chooseFolder();
        if (folder) classicElement<HTMLInputElement>('downloadFolder').value = folder;
    } catch (error) {
        window.alert(classicText('errorDetail', { detail: classicErrorMessage(error) }));
    }
}

export async function setupInitialDownloadFolder(path: unknown) {
    if (typeof path !== 'string' || !path || !window.vidButler) return;
    const choice = await showConfirmModal({
        title: classicText('welcome'),
        message: classicText('initialFolder', { path }),
        confirmText: classicText('createDefaultFolder'),
        secondaryText: classicText('selectExistingFolder')
    });
    const api = window.vidButler;
    try {
        const folder = await api.setupDownloadFolder(choice === true ? 'create' : choice === 'secondary' ? 'choose' : 'cancel');
        if (folder) classicElement<HTMLInputElement>('downloadFolder').value = folder;
    } catch (error) {
        window.alert(classicText('errorDetail', { detail: classicErrorMessage(error) }));
    }
}

export async function setupPreferences() {
    const proxyToggle = document.getElementById('proxyEnabled') as HTMLInputElement | null;
    const proxyType = document.getElementById('proxyType') as HTMLSelectElement | null;
    const proxyInput = document.getElementById('proxyAddress') as HTMLTextAreaElement | null;
    const browserEl = document.getElementById('browser') as HTMLSelectElement | null;
    if (window.vidButler?.platform !== 'darwin') {
        browserEl?.querySelector('option[value="safari"]')?.remove();
    }

    // Restore persisted user settings
    let saved: Partial<import('../types/ipc.ts').InvokeResult<'get-settings'>> = {};
    if (window.vidButler?.getSettings) {
        try {
            saved = await window.vidButler.getSettings();

            // Browser for Cookies
            if (browserEl && typeof saved.browser === 'string'
                && Array.from(browserEl.options).some((option) => option.value === saved.browser)) {
                browserEl.value = saved.browser;
            }

            // Download folder
            const folderEl = document.getElementById('downloadFolder') as HTMLInputElement | null;
            if (folderEl && typeof saved.downloadFolder === 'string' && saved.downloadFolder) {
                folderEl.value = saved.downloadFolder;
            }

            if (proxyToggle && typeof saved.proxyEnabled === 'boolean') {
                proxyToggle.checked = saved.proxyEnabled;
            }
            if (proxyType) proxyType.value = saved.proxyType === 'http' ? 'http' : 'socks5';
            if (proxyInput && typeof saved.proxyAddress === 'string') {
                proxyInput.value = saved.proxyAddress.replace(/[\r\n]/g, '');
            }

            // Subtitle Position
            const subtitlePosSaved = document.getElementById('subtitlePosition') as HTMLSelectElement | null;
            if (subtitlePosSaved && typeof saved.subtitlePosition === 'string') {
                subtitlePosSaved.value = saved.subtitlePosition;
            }
        } catch (e) {
            console.warn('Could not load saved settings:', e);
        }
    }

    window.UiLanguage.restore(saved);
    // Persist settings on change
    if (browserEl) {
        browserEl.addEventListener('change', () => {
            window.vidButler?.setSettings({ browser: browserEl.value }).catch(console.error);
        });
    }

    // Subtitle Position persistence
    const subtitlePosEl = document.getElementById('subtitlePosition') as HTMLSelectElement | null;
    if (subtitlePosEl) {
        subtitlePosEl.addEventListener('change', () => {
            window.vidButler?.setSettings({ subtitlePosition: subtitlePosEl.value }).catch(console.error);
        });
    }

    if (proxyToggle && proxyType && proxyInput) {
        const updateProxyFields = () => {
            proxyType.disabled = !proxyToggle.checked;
            proxyInput.disabled = !proxyToggle.checked;
        };
        updateProxyFields();
        proxyToggle.addEventListener('change', () => {
            updateProxyFields();
            window.vidButler?.setSettings({ proxyEnabled: proxyToggle.checked }).catch(console.error);
        });
        proxyType.addEventListener('change', () => {
            window.vidButler?.setSettings({ proxyType: proxyType.value }).catch(console.error);
        });
        // Wrap the display without allowing line breaks in the endpoint itself.
        proxyInput.addEventListener('beforeinput', (event) => {
            if (event.inputType === 'insertLineBreak') event.preventDefault();
        });
        proxyInput.addEventListener('input', () => {
            if (proxyInput.value.includes('\n')) {
                proxyInput.value = proxyInput.value.replace(/\n/g, '');
            }
        });
        proxyInput.addEventListener('change', () => {
            window.vidButler?.setSettings({ proxyAddress: proxyInput.value.trim() }).catch(console.error);
        });
    }

    return saved.initialDownloadFolder;
}
