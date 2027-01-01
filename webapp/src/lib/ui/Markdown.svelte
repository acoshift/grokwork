<script module lang="ts">
	import DOMPurify from 'dompurify';
	import { Marked } from 'marked';
	import { fromServer, isExternal, prFromGitHub } from '#lib/nav.ts';
	import { fileURL, path } from '#lib/api.ts';
	import { colorBlock } from '#lib/highlight.svelte.ts';
	import { mentions, refInfo, refOf, watchRefs, type RefInfo } from '#lib/refs.svelte.ts';
	import type { GitHubRepoRef } from '#lib/types.ts';

	const marked = new Marked({ gfm: true, breaks: true });
	// The class that names a block's language is dropped below, with every other one.
	marked.use({
		renderer: {
			code({ text, lang }) {
				const pre = document.createElement('pre');
				const code = pre.appendChild(document.createElement('code'));
				const name = lang?.trim().split(/\s/)[0];
				if (name) code.dataset.lang = name;
				code.textContent = text + '\n';
				return pre.outerHTML;
			}
		}
	});
	const purify = DOMPurify();

	// GitHub keeps pasted images behind a login; the server fetches those. An image
	// from anywhere else becomes a link, because loading it would tell a stranger's
	// server who is reading.
	const GITHUB_IMAGE = /^https:\/\/(github\.com\/user-attachments\/assets\/|(private-)?user-images\.githubusercontent\.com\/)/;

	function render(text: string, project?: string, repos: GitHubRepoRef[] = []): HTMLElement {
		const html = marked.parse(text, { async: false });
		const body = purify.sanitize(html, {
			RETURN_DOM: true,
			FORBID_TAGS: ['style', 'form', 'input', 'button', 'textarea', 'select', 'video', 'audio', 'source', 'svg', 'math'],
			FORBID_ATTR: ['style', 'class', 'id', 'name', 'srcset', 'background', 'data-ref', 'data-kind']
		}) as HTMLElement;
		for (const img of body.querySelectorAll('img')) {
			const src = img.getAttribute('src') ?? '';
			if (project && GITHUB_IMAGE.test(src)) {
				img.src = fileURL(path('projects', project, 'github-images'), { u: src });
				img.loading = 'lazy';
				continue;
			}
			const a = document.createElement('a');
			a.href = src;
			a.textContent = img.alt || 'Image';
			img.replaceWith(a);
		}
		for (const a of body.querySelectorAll('a')) {
			let href = fromServer(a.getAttribute('href') ?? '');
			const pr = prFromGitHub(href, repos);
			if (pr) {
				// A bare address would still read as a link to GitHub.
				if (prFromGitHub(a.textContent, repos)) a.textContent = pr.label;
				href = pr.path;
			}
			if (!href) {
				a.removeAttribute('href');
				continue;
			}
			a.setAttribute('href', href);
			if (isExternal(href)) {
				a.target = '_blank';
				a.rel = 'noopener noreferrer';
			}
		}
		return body;
	}

	// Marks what may get a status: links, and numbers in the text. What they are is asked
	// later, so this depends on nothing but the text.
	function mark(body: HTMLElement, project: string, near: string[], repo: string) {
		// Which repository a plain number means, where something says so.
		const means = new Map<string, Set<string>>();
		const say = (ref: string) => {
			const n = /^[^:]+#(\d+)$/.exec(ref)?.[1];
			if (n) means.set(n, (means.get(n) ?? new Set()).add(ref.toLowerCase()));
		};
		for (const href of near) say(refOf(fromServer(href), project));
		for (const a of body.querySelectorAll('a[href]')) {
			const ref = refOf(a.getAttribute('href')!, project);
			if (!ref || a.querySelector('img')) continue;
			a.setAttribute('data-ref', ref);
			say(ref);
		}
		if (!project) return;
		const texts = document.createTreeWalker(body, NodeFilter.SHOW_TEXT);
		const found: Text[] = [];
		while (texts.nextNode()) {
			const node = texts.currentNode as Text;
			if (node.data.includes('#') && !node.parentElement?.closest('a, code, pre')) found.push(node);
		}
		for (const node of found) {
			const parts: (string | Node)[] = [];
			let end = 0;
			for (const m of mentions(node.data)) {
				let ref = m.ref;
				if (/^~?#/.test(ref)) {
					const those = means.get(m.n);
					if (those && those.size > 1) continue;
					if (those) ref = [...those][0];
					else if (repo) ref = ref.replace('#', repo + '#');
				}
				const span = document.createElement('span');
				span.textContent = m.text;
				span.dataset.ref = ref;
				if (m.kind) span.dataset.kind = m.kind;
				parts.push(node.data.slice(end, m.at), span);
				end = m.at + m.text.length;
			}
			if (end) node.replaceWith(...parts, node.data.slice(end));
		}
	}

	// Writes what is known into the page. It changes only the inside of what mark found,
	// so a status that arrives later moves no selection and loads no image again.
	function paint(el: HTMLElement, project: string) {
		const seen = new Set<string>();
		for (const ref of el.querySelectorAll<HTMLElement>('[data-ref]')) {
			let info: RefInfo | undefined = refInfo(project, ref.dataset.ref!);
			let on = ref;
			if (ref.tagName !== 'A') {
				if (!info?.href || info.missing || (ref.dataset.kind && ref.dataset.kind !== info.kind)) info = undefined;
				const a = ref.querySelector('a');
				if (info && !a) {
					on = document.createElement('a');
					on.setAttribute('href', info.href!);
					on.append(...ref.childNodes);
					ref.append(on);
				} else if (a && !info) {
					chip(a);
					a.replaceWith(...a.childNodes);
				} else if (a) on = a;
			}
			if (info?.title) on.title = info.title;
			// Once for each thing. A report about one pull request names it many times.
			const show = info?.status && !seen.has(info.key) ? info : undefined;
			if (show) seen.add(show.key);
			chip(on, show);
		}
	}

	function chip(a: HTMLElement, info?: RefInfo) {
		let el = a.querySelector('.ref-status');
		if (!info) return el?.remove();
		if (!el) {
			el = document.createElement('span');
			// The last word and the chip stay on one line, or the end of a long address.
			const last = a.lastChild;
			const word = last instanceof Text ? /(?<!\S)\S{1,24}$|\S{1,6}$/.exec(last.data) : null;
			if (word) {
				const keep = document.createElement('span');
				keep.className = 'ref-end';
				keep.append((last as Text).splitText(word.index), el);
				a.append(keep);
			} else (a.querySelector('.ref-end') ?? a).append(el);
		}
		el.className = 'ref-status ' + (info.tone ?? 'neutral');
		// The space is not drawn. It keeps a screen reader from reading one word.
		el.textContent = ' ' + info.status;
	}

	function color(body: HTMLElement) {
		for (const code of body.querySelectorAll<HTMLElement>('pre > code[data-lang]')) {
			const lines = colorBlock(code.dataset.lang!, code.textContent);
			if (!lines) continue;
			code.replaceChildren(
				...lines.flatMap((line, i) => [
					...(i ? ['\n'] : []),
					...line.map(([kind, text]) => {
						if (!kind) return text;
						const span = document.createElement('span');
						span.className = 'tok-' + kind;
						span.textContent = text;
						return span;
					})
				])
			);
		}
	}
</script>

<script lang="ts">
	interface Props {
		text?: string;
		project?: string;
		/** Link their pull requests to the page here, not to GitHub. */
		repos?: GitHubRepoRef[];
		/** Addresses of what this is about. They say which repository a #42 is in. */
		near?: (string | undefined)[];
		/** The repository (owner/name) of a plain #42, when the project has several. */
		repo?: string;
		/** No status beside the links, because the text is still being written or says it. */
		plain?: boolean;
	}
	let { text, project, repos, near, repo, plain }: Props = $props();
	// As one string, because the list is a new one after each read.
	const about = $derived((near ?? []).filter(Boolean).join(' '));
	const html = $derived.by(() => {
		const body = render(text ?? '', project, repos);
		if (!plain) mark(body, project ?? '', about ? about.split(' ') : [], repo ?? '');
		color(body);
		return body.innerHTML;
	});
	let el: HTMLElement;
	$effect(() => {
		void html;
		const refs = new Set([...el.querySelectorAll<HTMLElement>('[data-ref]')].map((r) => r.dataset.ref!));
		if (refs.size) return watchRefs(project ?? '', [...refs]);
	});
	$effect(() => {
		void html;
		paint(el, project ?? '');
	});
</script>

<div class="md" bind:this={el}>{@html html}</div>
