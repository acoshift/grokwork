import type { HLJSApi } from 'highlight.js';

/** A run of one line's text and its color class: kw, str, com, num, typ, or none. The
 * server colors a code file with the same ones (highlight.go). */
export type Token = [string, string];

// It is as large as the rest of a page, so it loads when there is code to color. Until
// then callers show plain text, and this being state makes them draw again.
let engine = $state.raw<HLJSApi>();
let loading = false;
async function load() {
	if (loading) return;
	loading = true;
	try {
		const [{ default: hljs }, { default: dockerfile }, { default: protobuf }] = await Promise.all([
			import('highlight.js/lib/common'),
			import('highlight.js/lib/languages/dockerfile'),
			import('highlight.js/lib/languages/protobuf')
		]);
		hljs.registerLanguage('dockerfile', dockerfile);
		hljs.registerLanguage('protobuf', protobuf);
		engine = hljs;
	} catch {
		loading = false; // Plain text is fine, and the next code tries again.
	}
}

/** Names highlight.js does not know. */
const ALSO = new Map(Object.entries({
	svelte: 'xml', vue: 'xml', mts: 'typescript', cts: 'typescript', mod: 'go', gotmpl: 'xml', tmpl: 'xml', proto: 'protobuf',
	conf: 'ini', env: 'ini', webmanifest: 'json', jsonl: 'json', zsh: 'bash', shell: 'bash', console: 'bash'
}));
const NAMED = new Map(Object.entries({ dockerfile: 'dockerfile', containerfile: 'dockerfile', makefile: 'makefile', gnumakefile: 'makefile' }));

/** A file's language, by its name. */
function ofFile(file: string): string {
	const name = (file.split('/').pop() ?? '').toLowerCase();
	return NAMED.get(name.split('.')[0]) ?? (name.includes('.') ? name.split('.').pop()! : '');
}

const CLASS: Record<string, string> = {
	keyword: 'kw', literal: 'kw', name: 'kw', 'selector-tag': 'kw', section: 'kw', meta: 'kw',
	string: 'str', regexp: 'str', code: 'str', link: 'str', 'template-tag': 'str',
	comment: 'com', quote: 'com',
	number: 'num', symbol: 'num', bullet: 'num',
	type: 'typ', title: 'typ', built_in: 'typ', attr: 'typ', attribute: 'typ', 'selector-class': 'typ', 'selector-id': 'typ'
};
const ENTITY: Record<string, string> = { '&amp;': '&', '&lt;': '<', '&gt;': '>', '&quot;': '"', '&#x27;': "'" };

/** Turns highlight.js output into tokens by line. Its spans can cover several lines. */
function byLine(html: string): Token[][] {
	const lines: Token[][] = [[]];
	const open: string[] = [''];
	for (const m of html.matchAll(/<span class="([^"]*)">|<\/span>|([^<]+)/g)) {
		if (m[1] !== undefined) {
			const scope = m[1].split(' ')[0].replace(/^hljs-/, '');
			// Code inside of a string (a template) or another language is plain again.
			open.push(scope === 'subst' || m[1].startsWith('language-') ? '' : (CLASS[scope] ?? open.at(-1)!));
		} else if (m[2] === undefined) open.pop();
		else {
			m[2].replace(/&(?:amp|lt|gt|quot|#x27);/g, (e) => ENTITY[e]).split('\n').forEach((text, i) => {
				if (i) lines.push([]);
				if (text) lines.at(-1)!.push([open.at(-1)!, text]);
			});
		}
	}
	return lines;
}

/** Longer code stays plain, so that a page does not freeze over it. */
const MAX = 300_000;

function color(language: string, text: string): Token[][] | undefined {
	language = ALSO.get(language) ?? language;
	if (!language || !text || text.length > MAX) return;
	if (!engine) return void load();
	if (!engine.getLanguage(language)) return;
	return byLine(engine.highlight(text, { language, ignoreIllegals: true }).value);
}

/** The lines of a file in color, or nothing when it is not code or not loaded yet. */
export const colorFile = (file: string, text: string) => color(ofFile(file), text);
/** The same for a code block that names its language. */
export const colorBlock = (language: string, text: string) => color(language.toLowerCase(), text);

/** The lines of one diff hunk in color, each with its leading mark. The old and the new
 * text are colored apart: together they are not code. */
export function colorHunk(file: string, lines: string[]): (Token[] | undefined)[] {
	const side = (skip: string) => {
		const at = lines.flatMap((l, i) => (l[0] === skip || l[0] === '\\' ? [] : [i]));
		const rows = colorFile(file, at.map((i) => lines[i].slice(1)).join('\n'));
		return new Map(rows ? at.map((i, n) => [i, rows[n]]) : []);
	};
	const before = side('+');
	const after = side('-');
	return lines.map((l, i) => {
		const row = after.get(i) ?? before.get(i);
		return row && [['', l[0] ?? ''], ...row];
	});
}
