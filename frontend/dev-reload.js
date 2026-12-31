// Loaded only by the development server, after the application scripts.
(() => {
    const loaded = document.currentScript.dataset;
    let active = 0;
    // Navigating the WebView cancels native work owned by this window.
    function track(owner, method) {
        const run = owner?.[method];
        if (!run) return;
        owner[method] = async function (...args) {
            active++;
            try {
                return await run.apply(this, args);
            } finally {
                active--;
            }
        };
    }
    track(window, 'runCommand');
    track(window.vidButler?.ai, 'send');
    track(window.vidButler, 'downloadAppUpdate');

    async function check() {
        try {
            const response = await fetch('/dev-version', { cache: 'no-store' });
            const { page, style } = await response.json();
            if (page !== Number(loaded.page) && !active) {
                location.reload();
                return;
            }
            if (style !== Number(loaded.style)) {
                document.querySelector('link[rel="stylesheet"]').href = '/styles.css?v=' + style;
                loaded.style = String(style);
            }
        } catch {
            // The dev server may be restarting with the Go backend.
        }
        setTimeout(check, 750);
    }
    setTimeout(check, 750);
})();
