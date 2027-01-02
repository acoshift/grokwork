// Messages that were not sent yet, by the name that their box has. A tab keeps its own.
const slot = (name: string) => 'draft:' + name;

export const readDraft = (name: string) => sessionStorage.getItem(slot(name)) ?? '';

export function writeDraft(name: string, text: string) {
	if (text) sessionStorage.setItem(slot(name), text);
	else sessionStorage.removeItem(slot(name));
}

/** Gives a message to another box. What was waiting there stays, before it. */
export function moveDraft(from: string, to: string) {
	const text = readDraft(from);
	if (!text.trim() || from === to) return;
	const there = readDraft(to).trimEnd();
	writeDraft(to, there ? `${there}\n\n${text}` : text);
	writeDraft(from, '');
}
