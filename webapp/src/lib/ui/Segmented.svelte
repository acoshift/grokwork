<script lang="ts">
	let { label, options, value, onpick }: { label: string; options: { value: string; label: string }[]; value: string; onpick: (v: string) => void } = $props();
</script>

<div class="seg" role="group" aria-label={label}>
	{#each options as o (o.value)}
		<button type="button" aria-pressed={o.value === value} onclick={() => onpick(o.value)}>{o.label}</button>
	{/each}
</div>

<style>
	.seg {
		display: flex;
		flex: none;
		height: 36px;
		padding: 3px;
		border-radius: 99px;
		background: var(--fill);
	}
	button {
		padding: 0 14px;
		border: 0;
		border-radius: 99px;
		background: none;
		font-size: 14px;
		white-space: nowrap;
	}
	[aria-pressed='true'] {
		background: var(--ctl);
		font-weight: 600;
		box-shadow:
			0 0 0 0.5px var(--line),
			0 1px 3px rgba(0, 0, 0, 0.1);
	}
	:global([data-ui='mac']) .seg {
		height: 28px;
		padding: 2px;
		border-radius: 8px;
	}
	:global([data-ui='mac']) button {
		padding: 0 12px;
		border-radius: 6px;
		font-size: 13px;
	}
</style>
