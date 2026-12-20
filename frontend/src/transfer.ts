const t = window.UiLanguage.text;

type TransferInfo = { title?: string; current?: number; total?: number; index?: number; downloaded?: string };

export function progressText(line: string) {
    const status = line.split('\t', 1)[0];
    if (status === '[merging]') return t('mergingStreams');
    if (status === '[converting]') return t('convertingMedia');
    return status;
}

// yt-dlp sends the selected position separately from the original playlist index.
// FFmpeg reports elapsed time in place of downloaded bytes.
export function renderTransfer(container: HTMLElement, line: string, encodingTitle = 'encodingProgress', suffix = '') {
    const [status, metadata] = line.split('\t', 2);
    const match = status.match(/^\[(download|ffmpeg)\](?:\s+([\d.]+)%)?(?:\s+of\s+(\S+))?(?:\s+\(([^)]+)\))?(?:\s+at\s+(\S+))?(?:\s+\(([^)]+)\))?(?:\s+ETA\s+(\S+))?/);
    const processing = status === '[merging]' || status === '[converting]';
    if (!match && !processing) return false;

    let info: TransferInfo = {};
    if (metadata) {
        try { info = JSON.parse(metadata) ?? {}; } catch { /* Keep basic progress. */ }
    }
    const encoding = match?.[1] === 'ffmpeg';
    const indeterminate = !match?.[2];
    const pct = Math.min(100, Math.max(0, Number(match?.[2] ?? 0)));
    const total = match?.[3];
    const current = match?.[4] || info.downloaded || (pct === 100 ? total : '');
    const size = current && total ? current + ' / ' + (encoding ? total.replace(/^~/, '') : total) : current || total;
    const parts = [size, match?.[6], match?.[5]].filter(Boolean);
    let heading = processing ? progressText(status) : encoding ? t(encodingTitle) + suffix : t('downloading');
    if (info.current && info.total && info.total > 1) heading += ` (${info.current}/${info.total})`;
    if (info.index && info.index > 0) heading += ' · ' + t('progressTrack', { index: info.index });

    const field = (name: string) => container.querySelector<HTMLElement>('.classic-progress-' + name)!;
    const title = field('name');
    if (!encoding) title.textContent = title.title = info.title || '';
    field('title').textContent = heading;
    field('status').textContent = parts.join(' · ');
    field('eta').textContent = match?.[7] ? t('eta', { time: match[7] }) : '';
    field('percent').textContent = indeterminate ? '' : pct.toFixed(1) + '%';
    field('fill').style.width = indeterminate ? '100%' : pct + '%';
    container.classList.toggle('processing', indeterminate);
    return true;
}
