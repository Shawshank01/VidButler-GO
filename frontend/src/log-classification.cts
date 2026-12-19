function createLogClassification() {
    // Rule list for log noise reduction
    const CLASSIC_NOISE_PATTERNS = [
        /^\s*Duration:\s*[\d:.]+/i,
        /^Extract(?:ing|ed)\s+(?:\d+\s+)?cookies from/i,
        /\[jsc:[^\]]+\]\s+Solving JS challenges/i,
        /^\[SubtitlesConvertor\]/i
    ];

    function isProgressLine(line: string) {
        const trimmed = line.trim();
        if (trimmed.startsWith('[download]')) {
            if (trimmed.includes('%') || trimmed.includes('ETA')) {
                return true;
            }
            if (/\s+[\d.]+\s*[kKmMgGtT]?i?B\s+at\s+/i.test(trimmed) || /\bat\s+\S*B\/s/i.test(trimmed)) {
                return true;
            }
            return false;
        }
        if ((/^(?:frame|size)=\s*\S+/i.test(trimmed) && trimmed.includes('time=')) ||
            (/^time=\S+/i.test(trimmed) && trimmed.includes('bitrate='))) {
            return true;
        }
        return false;
    }

    function isExtractorOrNoiseLine(line: string) {
        const trimmed = line.trim();
        return CLASSIC_NOISE_PATTERNS.some((pattern) => pattern.test(trimmed)) ||
            /^\[[^\]]+\]\s+Extracting URL:/i.test(trimmed) ||
            /^\[(?!download\])[^\]]+\]\s+(?:.*:\s+)?Downloading\s+/i.test(trimmed);
    }

    return { isProgressLine, isExtractorOrNoiseLine };
}

(globalThis as typeof globalThis & Pick<Window, 'LogClassification'>).LogClassification = createLogClassification();
