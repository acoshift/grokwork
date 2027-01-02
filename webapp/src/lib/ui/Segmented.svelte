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
		height: 44px;
		padding: 3px;
		border-radius: 22px;
		background: var(--fill);
	}
	button {
		flex: 1;
		padding: 0 14px;
		border: 0;
		border-radius: 19px;
		background: none;
		font-size: 15px;
		font-weight: 500;
		white-space: nowrap;
	}
	[aria-pressed='true'] {
		background: light-dark(#fff, #48484d);
		font-weight: 600;
		box-shadow: 0 1px 4px rgba(0, 0, 0, 0.14);
	}
	:global([data-ui='mac']) .seg {
		height: 34px;
		border-radius: 17px;
	}
	:global([data-ui='mac']) button {
		padding: 0 16px;
		font-size: 14px;
	}
</style>
