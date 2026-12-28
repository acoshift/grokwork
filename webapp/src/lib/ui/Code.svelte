<script lang="ts">
	import type { Token } from '#lib/highlight.svelte.ts';
	/** One line of code. tokens is missing while it has no color. */
	let { tokens, text = '' }: { tokens?: string[][] | Token[]; text?: string } = $props();
</script>

{#if tokens}{#each tokens as t, i (i)}{#if t[0]}<span class="tok-{t[0]}">{t[1]}</span>{:else}{t[1]}{/if}{/each}{:else}{text}{/if}
