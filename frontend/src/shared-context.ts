// Shared by Classic and AI mode; validation remains in the main process.
window.SharedContext = {
    getProxyUrl() {
        const enabled = document.getElementById('proxyEnabled') as HTMLInputElement | null;
        const input = document.getElementById('proxyAddress') as HTMLInputElement | HTMLTextAreaElement | null;
        const address = enabled?.checked && input ? input.value.trim() : '';
        const scheme = (document.getElementById('proxyType') as HTMLSelectElement | null)?.value === 'http' ? 'http' : 'socks5';
        return address ? `${scheme}://${address.replace(/\/$/, '')}/` : '';
    }
};
