<script lang="ts">
	import { Code } from '#lib/ui/index.ts';
	import type { Token } from '#lib/highlight.svelte.ts';
	/** One line of a diff. Its mark is drawn by CSS and is no text, so that what somebody
	 * copies is code. tokens are of the line without the mark. */
	let { text, tokens }: { text: string; tokens?: Token[] } = $props();
	const code = $derived(text.slice(1));
</script>

<span class="mark" data-mark={'+-'.includes(text[0] || ' ') ? text[0] : ' '}></span>{#if code}<Code {tokens} text={code} />{:else}<br />{/if}

<style>
	.mark::before {
		content: attr(data-mark);
		white-space: pre;
	}
</style>
