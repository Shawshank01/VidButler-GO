const t = window.UiLanguage.text;

export function summarizeResult(name: string, result: Record<string, unknown>) {
    if (!result) return '';
    if (result.errorKind === 'subtitle_unavailable') return t('noSubtitles');
    if (result.error) return String(result.error);
    if (name === 'get_video_transcript') {
        const { from, through } = result;
        return typeof from === 'string' && from && typeof through === 'string' && through
            ? t('captionRange', { from, through }) : '';
    }
    if (typeof result.deleted_count === 'number') {
        const skipped = typeof result.skipped_count === 'number' && result.skipped_count > 0
            ? ` (${t('skippedFiles', { count: result.skipped_count })})` : '';
        return t('deletedFiles', { count: result.deleted_count }) + skipped;
    }
    if (typeof result.subtitle_count === 'number') return t('subtitleCount', { count: result.subtitle_count });
    if (typeof result.total_files === 'number') return t('fileCount', { count: result.total_files });
    if (result.title) return String(result.title);
    if (result.message) return String(result.message);
    if (Array.isArray(result.files) && result.files.length > 0) {
        return t('savedFiles', { files: result.files.join(', ') });
    }
    if (name === 'list_formats') return t('formatsReady');
    return '';
}

export function describeTool(name: string, args: Record<string, unknown> = {}) {
    const url = String(args.url || t('toolVideoLabel'));
    const file = String(args.file || t('toolMediaLabel'));
    const lang = String(args.lang || t('toolSelected'));
    const format = !args.format || args.format === 'best' ? t('toolBest') : String(args.format);
    switch (name) {
        case 'get_online_video_info': return t('toolVideoInfo', { url });
        case 'list_formats': return t('toolFormats', { url });
        case 'list_subtitles': return t('toolSubtitles', { url });
        case 'get_video_transcript': return t('toolTranscript', { url });
        case 'download_video': return t(args.playlist === true ? 'toolPlaylist' : 'toolVideo', { url }) +
            (args.height ? ` (${args.height}p)` : '') + (args.max_height ? ` (${t('toolMaxHeight', { height: Number(args.max_height) })})` : '') +
            (args.format_code ? ` (${t('toolFormatCode', { code: String(args.format_code) })})` : '') + (args.compatible === true ? ` (${t('toolCompatible')})` : '') + (args.container ? ` [${args.container}]` : '');
        case 'download_audio': return t('toolAudio', { url, format });
        case 'download_thumbnail': return t('toolThumbnail', { url });
        case 'download_subtitles': return t('toolDownloadSubtitles', { url, lang });
        case 'download_section': return t('toolClip', { media: t(args.media_type === 'audio' ? 'toolAudioLabel' : 'toolVideoLabel'), start: String(args.start_time), end: String(args.end_time), url });
        case 'get_local_media_info': return t('toolLocalInfo', { file });
        case 'translate_subtitles':
        case 'download_with_translated_hardsub': {
            const outputs = [];
            if (name === 'download_with_translated_hardsub') {
                const position = t(args.position === 'top' ? 'toolPositionTop' : 'toolPositionBottom');
                outputs.push(`MP4 (${args.codec || 'h264'}, ${position})`);
            }
            if (!outputs.length || args.keep_subtitles) outputs.push(String(args.subtitle_format || 'srt').toUpperCase());
            if (args.keep_original_subtitles) outputs.push(`${args.source_lang || ''} VTT`);
            if (args.keep_original_video) outputs.push(t('toolVideoLabel'));
            if (args.end_time) outputs.unshift(`${args.start_time || '0'} – ${args.end_time}`);
            const details = args.cue_count ? [args.duration, t('translationCues', { count: Number(args.cue_count) }), args.provider] : [];
            return [`${t('translateCaptions')} (${args.source_lang || t('transcriptBatchAuto')} → ${args.target_lang})`,
                outputs.join(' + '), ...details, url].filter(Boolean).join(' · ');
        }
        case 'download_with_hardsub': return t('toolHardsub', { url, lang, codec: String(args.codec || 'h264'), position: t(args.position === 'top' ? 'toolPositionTop' : 'toolPositionBottom') });
        case 'reencode_mp4': return /\.mp4$/i.test(file) ? t('toolReencode', { file }) : `${t('reencode')} "${file}" → MP4 (H.264/AAC)`;
        case 'extract_audio_from_file': return t('toolExtractAudio', { file: String(args.file || t('toolVideoLabel')), format });
        case 'list_downloads': return t('toolFileList');
        case 'delete_files': {
            const files = Array.isArray(args.files) ? args.files : [];
            return t('toolDelete', { count: files.length, files: files.join(', ') });
        }
        default: return '';
    }
}
