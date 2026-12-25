<script lang="ts">
	import { device } from '#lib/device.svelte.ts';
	import { label, tone, type Tone } from '#lib/format.ts';
	// A chip on touch layouts, a dot and a word on the Mac. The word carries the
	// meaning in both.
	let { text, as }: { text?: string; as?: Tone } = $props();
	const t = $derived(as ?? tone(text));
</script>

{#if text}
	<span class={['status', t, { chip: !device.mac }]}><span class="trunc">{label(text)}</span></span>
{/if}

<style>
	.status {
		--c: var(--sec);
		white-space: nowrap;
	}
	.good {
		--c: var(--green);
	}
	.active {
		--c: var(--blue);
	}
	.warning {
		--c: var(--orange);
	}
	.bad {
		--c: var(--red);
	}
	.merged {
		--c: var(--purple);
	}
	.chip {
		display: inline-block;
		padding: 3px 8px;
		border-radius: 99px;
		font-size: 12px;
		line-height: 16px;
		font-weight: 500;
		color: var(--c);
		background: color-mix(in srgb, var(--c) 13%, transparent);
	}
	.status:not(.chip) {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		max-width: 100%;
		vertical-align: top;
	}
	.status:not(.chip)::before {
		content: '';
		flex: none;
		width: 8px;
		height: 8px;
		border-radius: 50%;
		background: var(--c);
	}
	/* On a selected row the ink fill leaves no contrast for a hue. */
	:global(tr.selected) .status::before {
		background: currentColor;
	}
</style>
