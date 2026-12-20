import type { IpcEvents } from '../types/ipc';
import { classicText } from './controls';

type PlaylistRequest = Extract<IpcEvents['classic-confirm'], { kind: 'playlist' }>;

function checkbox(parent: HTMLElement, text: string, duration?: string) {
    const row = document.createElement('label');
    row.className = 'cleanup-file-item';
    const input = document.createElement('input');
    input.type = 'checkbox';
    input.className = 'cleanup-file-checkbox';
    const label = document.createElement('span');
    label.className = 'cleanup-file-details cleanup-file-name';
    label.textContent = text;
    row.append(input, label);
    if (duration) {
        const time = document.createElement('span');
        time.className = 'cleanup-file-note';
        time.textContent = duration;
        row.append(time);
    }
    parent.append(row);
    return input;
}

export function createPlaylistPicker(entries: NonNullable<PlaylistRequest['entries']>,
    selected: PlaylistRequest['selected'], formats: boolean) {
    const element = document.createElement('div');
    element.className = 'playlist-picker';
    const all = checkbox(element, classicText('playlistSelect', { count: entries.length }));
    const list = document.createElement('div');
    list.className = 'cleanup-file-list';
    element.append(list);
    const boxes = entries.map(({ index, title, duration, upcoming }) => {
        const name = title.trim() || classicText('playlistMissingDetails');
        const detail = upcoming ? classicText('playlistUpcoming') : duration;
        const box = checkbox(list, '#' + index + '  ' + name, detail);
        box.checked = selected?.includes(index) ?? false;
        return box;
    });
    const selection = () => entries.filter((_, i) => boxes[i].checked).map(entry => entry.index);
    return {
        element, selection,
        focus: () => all.focus(),
        bind(accept: HTMLButtonElement) {
            function update() {
                const count = selection().length;
                all.checked = count === entries.length;
                all.indeterminate = count > 0 && !all.checked;
                accept.disabled = count === 0;
                accept.textContent = classicText(formats ? 'playlistListSelected' : 'playlistDownloadSelected', { count });
            }
            all.addEventListener('change', () => {
                for (const box of boxes) box.checked = all.checked;
                update();
            });
            list.addEventListener('change', update);
            update();
        }
    };
}
