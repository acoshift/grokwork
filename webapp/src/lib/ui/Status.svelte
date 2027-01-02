<script lang="ts">
	import { label, tone, type Tone } from '#lib/format.ts';
	// A status in plain words. The color repeats what the word says.
	let { text, as }: { text?: string; as?: Tone } = $props();
	const t = $derived(as ?? tone(text));
</script>

{#if text}<span class={['status', t]}>{label(text).replaceAll(' · ', ' ')}</span>{/if}

<style>
	.status {
		font-weight: 500;
		color: var(--sec);
	}
	.good {
		color: var(--ok);
	}
	.active {
		color: var(--run);
	}
	.warning {
		color: var(--wait);
	}
	.bad {
		color: var(--stop);
	}
</style>
