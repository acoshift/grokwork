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
		min-height: 46px;
		padding: 11px 16px;
	}
	.kv + :global(.row) {
		border-top: 0.5px solid var(--line);
	}
	.v {
		min-width: 0;
		color: var(--sec);
		text-align: right;
		overflow-wrap: anywhere;
	}
	:global([data-ui='pad']) .kv {
		min-height: 42px;
	}
	:global([data-ui='mac']) .kv {
		display: grid;
		grid-template-columns: 92px minmax(0, 1fr);
		gap: 10px;
		min-height: 0;
		padding: 4px 0;
		border: 0;
	}
	:global([data-ui='mac']) .kv:first-child {
		padding-top: 10px;
	}
	:global([data-ui='mac']) .k {
		text-align: right;
		color: var(--sec);
	}
	:global([data-ui='mac']) .v {
		text-align: left;
		color: var(--ink);
	}
</style>
