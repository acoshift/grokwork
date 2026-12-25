<script module lang="ts">
	import DOMPurify from 'dompurify';
	import { Marked } from 'marked';
	import { fromServer, isExternal } from '#lib/nav.ts';
	import { fileURL, path } from '#lib/api.ts';

	const marked = new Marked({ gfm: true, breaks: true });
	const purify = DOMPurify();

	// GitHub keeps pasted images behind a login; the server fetches those. An image
	// from anywhere else becomes a link, because loading it would tell a stranger's
	// server who is reading.
	const GITHUB_IMAGE = /^https:\/\/(github\.com\/user-attachments\/assets\/|(private-)?user-images\.githubusercontent\.com\/)/;

	export function render(text: string, project?: string): string {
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
			const href = fromServer(a.getAttribute('href') ?? '');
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
		return body.innerHTML;
	}
</script>

<script lang="ts">
	let { text, project }: { text?: string; project?: string } = $props();
	const html = $derived(render(text ?? '', project));
</script>

<div class="md">{@html html}</div>
