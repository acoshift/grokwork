<script lang="ts">
	import type { Snippet } from 'svelte';
	// One fact. Draws nothing when there is no value, so callers can list every
	// field a record might have.
	let { label, value, mono, children }: { label: string; value?: string | number; mono?: boolean; children?: Snippet } = $props();
</script>

{#if children || (value !== undefined && value !== '')}
	<div class="kv row">
		<span class="k">{label}</span>
		<span class={['v', { mono }]}>{#if children}{@render children()}{:else}{value}{/if}</span>
	</div>
{/if}

<style>
	.kv {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: 16px;
		padding: 10px var(--bleed) 10px 0;
		line-height: 22px;
	}
	.kv + :global(.row) {
		border-top: 1px solid var(--line);
	}
	.k {
		color: var(--sec);
	}
	.v {
		min-width: 0;
		text-align: right;
		overflow-wrap: anywhere;
	}
	:global([data-ui='mac']) .kv {
		display: grid;
		grid-template-columns: 90px minmax(0, 1fr);
		gap: 10px;
		padding: 4px 0;
		border: 0;
		line-height: 20px;
	}
	:global([data-ui='mac']) .v {
		text-align: left;
	}
</style>
