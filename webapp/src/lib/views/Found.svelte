<script lang="ts">
	// Text with the words that were searched for in bold. Only ever text: what it shows was
	// written by anyone.
	let { text, q }: { text: string; q: string } = $props();
	const parts = $derived.by(() => {
		const word = q.trim();
		if (!word) return [text];
		// "webapp 128" is a way to ask for webapp#128.
		const ref = /^(\S+?)(?: #?|#)(\d+)$/.exec(word);
		const safe = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
		// The odd ones are what was found.
		return text.split(new RegExp(`(${ref ? `${safe(ref[1])}(?: #?|#)${ref[2]}` : safe(word)})`, 'giu'));
	});
</script>

{#each parts as p, i (i)}{#if i % 2}<b>{p}</b>{:else}{p}{/if}{/each}

<style>
	b {
		font-weight: 700;
	}
</style>
