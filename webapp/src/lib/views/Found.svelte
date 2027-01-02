<script lang="ts">
	// Text with the words that were searched for in bold. Only ever text: what it shows was
	// written by anyone.
	let { text, q }: { text: string; q: string } = $props();
	const parts = $derived.by(() => {
		const word = q.trim();
		if (!word) return [text];
		// The odd ones are what was found.
		return text.split(new RegExp(`(${word.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')})`, 'giu'));
	});
</script>

{#each parts as p, i (i)}{#if i % 2}<b>{p}</b>{:else}{p}{/if}{/each}

<style>
	b {
		font-weight: 700;
	}
</style>
