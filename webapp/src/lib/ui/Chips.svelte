<script lang="ts">
	// Filters with their counts, one of them on. They scroll sideways on a phone.
	interface Option {
		value: string;
		label: string;
		count?: number;
	}
	let { label, options, value, onpick }: { label: string; options: Option[]; value: string; onpick: (v: string) => void } = $props();
</script>

<div class="chips" role="group" aria-label={label}>
	{#each options as o (o.value)}
		<button type="button" aria-pressed={o.value === value} onclick={() => onpick(o.value)}>{o.label}{#if o.count !== undefined}{' '}<span>{o.count}</span>{/if}</button>
	{/each}
</div>

<style>
	.chips {
		display: flex;
		gap: 8px;
		margin-right: calc(-1 * var(--bleed));
		padding: 3px var(--bleed) 3px 3px;
		margin-left: -3px;
		overflow-x: auto;
		scrollbar-width: none;
	}
	button {
		flex: none;
		height: 44px;
		padding: 0 17px;
		border: 0;
		border-radius: 22px;
		background: var(--fill);
		font-size: 15px;
		font-weight: 600;
		white-space: nowrap;
	}
	[aria-pressed='true'] {
		background: var(--ink);
		color: var(--inv);
	}
	:global([data-ui='mac']) button {
		height: 32px;
		padding: 0 14px;
		font-size: 14px;
	}
</style>
