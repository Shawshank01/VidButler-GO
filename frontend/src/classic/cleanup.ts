import { classicElement, classicText } from './controls';

interface CleanupItem {
    value: string;
    label: string;
    checked: boolean;
    existing: boolean;
}

function cleanupFileName(target: string) {
    const parts = target.split(/[\\/]/);
    return parts[parts.length - 1] || target;
}

export function buildCleanupItems(tmpFiles: string[] | null, existingFiles: string[] | null): CleanupItem[] {
    const seen = new Set<string>();
    const items: CleanupItem[] = [];
    for (const [list, isNew] of [[tmpFiles || [], true], [existingFiles || [], false]] as const) {
        for (const raw of list) {
            if (!raw || seen.has(raw)) continue;
            seen.add(raw);
            items.push({
                value: raw,
                label: cleanupFileName(raw),
                checked: isNew,
                existing: !isNew
            });
        }
    }
    return items;
}

// Show cleanup modal with per-file checkboxes and return the selected paths to delete
export function showCleanupModal(message: string, items: CleanupItem[]) {
    return new Promise<string[]>((resolve) => {
        const modal = classicElement<HTMLDialogElement>('cleanupModal');
        const messageEl = classicElement('cleanupMessage');
        const fileList = classicElement('cleanupFileList');
        const keepBtn = classicElement<HTMLButtonElement>('keepFilesBtn');
        const deleteBtn = classicElement<HTMLButtonElement>('deleteFilesBtn');

        if (message) {
            messageEl.textContent = message;
        }

        const checkboxes: { value: string; input: HTMLInputElement }[] = [];
        const updateDeleteState = () => {
            deleteBtn.disabled = !checkboxes.some(({ input }) => input.checked);
        };

        fileList.replaceChildren();
        for (const item of items) {
            const row = document.createElement('label');
            row.className = 'cleanup-file-item';

            const checkbox = document.createElement('input');
            checkbox.type = 'checkbox';
            checkbox.className = 'cleanup-file-checkbox';
            checkbox.checked = item.checked;
            checkbox.addEventListener('change', updateDeleteState);

            const details = document.createElement('span');
            details.className = 'cleanup-file-details';

            const name = document.createElement('span');
            name.className = 'cleanup-file-name';
            name.textContent = item.label;
            details.appendChild(name);

            if (item.existing) {
                const note = document.createElement('span');
                note.className = 'cleanup-file-note';
                note.textContent = classicText('cleanupExistingNote');
                details.appendChild(note);
            }

            row.append(checkbox, details);
            fileList.appendChild(row);
            checkboxes.push({ value: item.value, input: checkbox });
        }
        updateDeleteState();

        let settled = false;
        const finish = (selected: string[]) => {
            if (settled) return;
            settled = true;
            cleanupListeners();
            if (modal.open) {
                modal.close();
            }
            modal.returnValue = '';
            resolve(selected);
        };

        const handleKeep = () => finish([]);
        const handleDelete = () => finish(
            checkboxes.filter(({ input }) => input.checked).map(({ value }) => value)
        );
        const handleClose = () => finish([]);

        const cleanupListeners = () => {
            keepBtn.removeEventListener('click', handleKeep);
            deleteBtn.removeEventListener('click', handleDelete);
            modal.removeEventListener('close', handleClose);
        };

        keepBtn.addEventListener('click', handleKeep);
        deleteBtn.addEventListener('click', handleDelete);
        modal.addEventListener('close', handleClose);

        modal.returnValue = '';
        modal.showModal();
    });
}
