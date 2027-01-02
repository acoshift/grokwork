/** What a file is, from its bytes and then its name. The type it was uploaded with is
 * never asked, because that is what somebody else claims. type is set where the browser
 * needs one, and only ever to something that cannot run as a page. */
export type Kind =
	| { is: 'pdf' | 'svg' | 'markdown' | 'table' | 'text' | 'empty' }
	| { is: 'image' | 'audio' | 'video'; type: string }
	| { is: 'other'; why: string };

const OFFICE = /^(docx?|xlsx?|pptx?|odt|ods|odp|rtf|pages|numbers|key)$/;

export const extension = (name: string) => /\.([^./\\]+)$/.exec(name.toLowerCase())?.[1] ?? '';

/** Images and media, by the bytes they start with. */
function media(head: string, ext: string): { is: 'image' | 'audio' | 'video'; type: string } | undefined {
	const at = (s: string, i = 0) => head.startsWith(s, i);
	if (at('\x89PNG\r\n')) return { is: 'image', type: 'image/png' };
	if (at('\xff\xd8\xff')) return { is: 'image', type: 'image/jpeg' };
	if (at('GIF8')) return { is: 'image', type: 'image/gif' };
	if (at('RIFF') && at('WEBP', 8)) return { is: 'image', type: 'image/webp' };
	if (at('RIFF') && at('WAVE', 8)) return { is: 'audio', type: 'audio/wav' };
	if (at('BM') && ext === 'bmp') return { is: 'image', type: 'image/bmp' };
	if (at('\0\0\x01\0') && ext === 'ico') return { is: 'image', type: 'image/x-icon' };
	if (at('ftyp', 4)) {
		const brand = head.slice(8, 12);
		if (/^avi[fs]$/.test(brand)) return { is: 'image', type: 'image/avif' };
		if (/^(hei[cxms]|hev[cx]|mif1|msf1)$/.test(brand)) return { is: 'image', type: 'image/heic' };
		if (/^M4[AB] $/.test(brand)) return { is: 'audio', type: 'audio/mp4' };
		return { is: 'video', type: brand === 'qt  ' ? 'video/quicktime' : 'video/mp4' };
	}
	if (at('\x1aE\xdf\xa3')) return ext === 'weba' ? { is: 'audio', type: 'audio/webm' } : { is: 'video', type: 'video/webm' };
	if (at('OggS')) return ext === 'ogv' ? { is: 'video', type: 'video/ogg' } : { is: 'audio', type: 'audio/ogg' };
	if (at('fLaC')) return { is: 'audio', type: 'audio/flac' };
	if (at('ID3') || (/^(mp3|aac)$/.test(ext) && head[0] === '\xff' && (head.charCodeAt(1) & 0xe0) === 0xe0)) return { is: 'audio', type: ext === 'aac' ? 'audio/aac' : 'audio/mpeg' };
}

export async function kindOf(name: string, blob: Blob): Promise<Kind> {
	if (!blob.size) return { is: 'empty' };
	const ext = extension(name);
	const head = new Uint8Array(await blob.slice(0, 8192).arrayBuffer());
	const start = String.fromCharCode(...head.subarray(0, 64));
	if (start.startsWith('%PDF-') || ext === 'pdf') return { is: 'pdf' };
	const m = media(start, ext);
	if (m) return m;
	if (OFFICE.test(ext)) return { is: 'other', why: 'Office files can’t be shown here.' };
	if (!/^(\xff\xfe|\xfe\xff)/.test(start)) {
		const odd = head.reduce((n, b) => n + (b < 9 || (b > 13 && b < 32 && b !== 27) ? 1 : 0), 0);
		if (head.includes(0) || odd > head.length / 20) return { is: 'other', why: 'This kind of file can’t be shown here.' };
	}
	if (ext === 'svg') return { is: 'svg' };
	if (/^(md|markdown|mdown)$/.test(ext)) return { is: 'markdown' };
	if (/^(csv|tsv)$/.test(ext)) return { is: 'table' };
	return { is: 'text' };
}

/** The text of the first bytes of a file, up to the end of a line. */
export async function textOf(blob: Blob, limit: number): Promise<string> {
	const bytes = new Uint8Array(await blob.slice(0, limit).arrayBuffer());
	const code = bytes[0] === 0xff && bytes[1] === 0xfe ? 'utf-16le' : bytes[0] === 0xfe && bytes[1] === 0xff ? 'utf-16be' : 'utf-8';
	const more = blob.size > limit;
	const text = new TextDecoder(code).decode(bytes, { stream: more });
	const end = more ? text.lastIndexOf('\n') : -1;
	return end > 0 ? text.slice(0, end) : text;
}

/** The rows of a CSV or TSV file. */
export function rowsOf(text: string, name: string): string[][] {
	const first = text.slice(0, (text.indexOf('\n') + 1 || text.length + 1) - 1);
	const many = (c: string) => first.split(c).length;
	const by = extension(name) === 'tsv' ? '\t' : [',', ';', '\t'].reduce((a, b) => (many(b) > many(a) ? b : a));
	const rows: string[][] = [];
	let row: string[] = [];
	let cell = '';
	let quoted = false;
	const end = () => {
		row.push(cell);
		rows.push(row);
		row = [];
		cell = '';
	};
	for (let i = 0; i < text.length; i++) {
		const c = text[i];
		if (quoted) {
			if (c !== '"') cell += c;
			else if (text[i + 1] === '"') cell += text[++i];
			else quoted = false;
		} else if (c === '"' && !cell) quoted = true;
		else if (c === by) {
			row.push(cell);
			cell = '';
		} else if (c === '\n') end();
		else if (c !== '\r') cell += c;
	}
	if (cell || row.length) end();
	return rows;
}
