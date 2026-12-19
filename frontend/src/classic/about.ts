import { classicErrorMessage, classicText } from './controls';

export function bindAboutDialog(checkUpdateBtn: HTMLElement | null) {
    const appInfoBtn = document.getElementById('appInfoBtn');
    const appInfoModal = document.getElementById('appInfoModal');
    const appInfoCloseBtn = document.getElementById('appInfoCloseBtn');
    const appInfoDoneBtn = document.getElementById('appInfoDoneBtn');
    const checkDependenciesBtn = document.getElementById('checkDependenciesBtn') as HTMLButtonElement | null;
    const deleteLocalDataBtn = document.getElementById('deleteLocalDataBtn') as HTMLButtonElement | null;
    const depCheckResult = document.getElementById('depCheckResult');
    const appInfoDeveloperLink = document.querySelector<HTMLAnchorElement>('#appInfoDeveloper');
    const appInfoGithubLink = document.querySelector<HTMLAnchorElement>('#appInfoGithubLink');

    for (const link of [appInfoDeveloperLink, appInfoGithubLink]) {
        link?.addEventListener('click', (e) => {
            e.preventDefault();
            if (link.href && window.vidButler?.openExternal) {
                void window.vidButler.openExternal(link.href);
            }
        });
    }

    deleteLocalDataBtn?.addEventListener('click', async () => {
        if (!depCheckResult) return;
        deleteLocalDataBtn.disabled = true;
        try {
            const result = await window.vidButler.deleteLocalData();
            if (result.ok || result.cancelled) return;
            depCheckResult.textContent = result.error ?? '';
        } catch {
            depCheckResult.textContent = classicText('deleteLocalDataFailed');
        } finally {
            deleteLocalDataBtn.disabled = false;
        }
        depCheckResult.style.display = 'block';
    });

    async function loadAppInfo() {
        if (!window.vidButler?.getAppInfo) return;
        try {
            const info = await window.vidButler.getAppInfo();
            if (info) {
                const titleEl = document.getElementById('appInfoTitle');
                if (titleEl && info.name) titleEl.textContent = info.name;
                const versionBadge = document.getElementById('appInfoVersion');
                if (versionBadge && info.version) versionBadge.textContent = `v${info.version}`;
                const updateVerBadge = document.getElementById('updateModalVersion');
                if (updateVerBadge && info.version) updateVerBadge.textContent = `v${info.version}`;
                if (appInfoDeveloperLink) {
                    appInfoDeveloperLink.href = 'https://michifumi.de/';
                    appInfoDeveloperLink.textContent = info.developer;
                }
                if (appInfoGithubLink) {
                    appInfoGithubLink.href = info.repository;
                    appInfoGithubLink.textContent = new URL(info.repository).pathname.slice(1);
                }
                const bundledTools = info.bundledTools ?? {};
                const tools = [['yt-dlp', 'toolVerYtdlp'], ['ffmpeg', 'toolVerFfmpeg'], ['deno', 'toolVerDeno']];
                let hasBundledTools = false;
                for (const [tool, id] of tools) {
                    const value = document.getElementById(id);
                    const version = bundledTools[tool];
                    if (value) value.textContent = version ?? '';
                    const row = value?.closest<HTMLElement>('.app-info-row');
                    if (row) row.style.display = version ? '' : 'none';
                    if (version) hasBundledTools = true;
                }
                const section = document.getElementById('bundledToolsSection');
                if (section) section.style.display = hasBundledTools ? '' : 'none';
                if (checkDependenciesBtn) {
                    checkDependenciesBtn.style.display = info.isPackaged ? 'none' : '';
                }
                if (checkUpdateBtn) checkUpdateBtn.style.display = info.isStoreBuild ? 'none' : '';
            }
        } catch (err) {
            console.error('Failed to load app info:', err);
        }
    }

    if (appInfoBtn && appInfoModal) {
        appInfoBtn.addEventListener('click', async () => {
            await loadAppInfo();
            appInfoModal.style.display = 'flex';
            appInfoCloseBtn?.focus();
        });

        const closeInfoModal = () => {
            appInfoModal.style.display = 'none';
            appInfoBtn.focus();
        };

        if (appInfoCloseBtn) appInfoCloseBtn.addEventListener('click', closeInfoModal);
        if (appInfoDoneBtn) appInfoDoneBtn.addEventListener('click', closeInfoModal);

        appInfoModal.addEventListener('click', (e) => {
            if (e.target === appInfoModal) closeInfoModal();
        });

        document.addEventListener('keydown', (e) => {
            if (e.key === 'Escape' && appInfoModal.style.display === 'flex') {
                const updateModal = document.getElementById('updateModal');
                if (updateModal && updateModal.style.display === 'flex') return;
                closeInfoModal();
            }
        });
    }

    if (checkDependenciesBtn && depCheckResult) {
        checkDependenciesBtn.addEventListener('click', async () => {
            checkDependenciesBtn.disabled = true;
            window.UiLanguage.label(checkDependenciesBtn, 'checking');
            depCheckResult.style.display = 'block';
            depCheckResult.textContent = classicText('checkingDependencies');

            try {
                const res = await window.vidButler.checkDependencies();
                if (!res || !res.success) {
                    depCheckResult.textContent = `❌ ${classicText('dependencyCheckFailed')}`;
                } else {
                    const lines = [];
                    for (const dep of res.dependencies || []) {
                        if (dep.installed) {
                            lines.push(`✅ ${dep.name}: ${dep.version}`);
                            if (dep.name === 'ffmpeg' && dep.hasSubtitlesFilter === false) {
                                lines.push('   ⚠️ ' + classicText('missingLibass'));
                            }
                        } else {
                            lines.push('❌ ' + classicText('missingDependency', { name: dep.name }));
                        }
                    }
                    for (const manager of Object.values(res.packageManagers || {})) {
                        if (manager?.installed) lines.push(`✅ ${manager.name}${manager.version ? `: ${manager.version}` : ''}`);
                    }
                    if (res.allInstalled) {
                        lines.push('\n🎉 ' + classicText('dependenciesOk'));
                    } else if (res.missing && res.missing.length > 0) {
                        lines.push('\n⚠️ ' + classicText('missingDependencies', { names: res.missing.join(', ') }));
                    }
                    depCheckResult.textContent = lines.join('\n');
                }
            } catch (err) {
                depCheckResult.textContent = '❌ ' + classicText('errorDetail', { detail: classicErrorMessage(err) });
            } finally {
                checkDependenciesBtn.disabled = false;
                window.UiLanguage.label(checkDependenciesBtn, 'checkDependencies');
            }
        });
    }
}
