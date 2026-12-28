<script module lang="ts">
	import DOMPurify from 'dompurify';
	import { Marked } from 'marked';
	import { fromServer, isExternal, prFromGitHub } from '#lib/nav.ts';
	import { fileURL, path } from '#lib/api.ts';
	import { colorBlock } from '#lib/highlight.svelte.ts';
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

	export function render(text: string, project?: string, repos: GitHubRepoRef[] = []): string {
		const html = marked.parse(text, { async: false });
		const body = purify.sanitize(html, {
			RETURN_DOM: true,
			FORBID_TAGS: ['style', 'form', 'input', 'button', 'textarea', 'select', 'video', 'audio', 'source', 'svg', 'math'],
			FORBID_ATTR: ['style', 'class', 'id', 'name', 'srcset', 'background']
		})!;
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
		return body.innerHTML;
	}
</script>

<script lang="ts">
	/** repos: link their pull requests to the page here, not to GitHub. */
	let { text, project, repos }: { text?: string; project?: string; repos?: GitHubRepoRef[] } = $props();
	const html = $derived(render(text ?? '', project, repos));
</script>

<div class="md">{@html html}</div>
