<script lang="ts">
	import type { Snippet } from 'svelte';
	import { device } from '#lib/device.svelte.ts';
	import SessionList from './SessionList.svelte';
	// List and session side by side; one at a time on a phone.
	let { project, selected, children }: { project?: string; selected?: string; children?: Snippet } = $props();
</script>

{#if device.phone}
	{#if selected}{@render children?.()}{:else}<SessionList {project} />{/if}
{:else}
	<div class="frame">
		<div class="list"><SessionList {project} {selected} /></div>
		<div class="one">{@render children?.()}</div>
	</div>
{/if}

<style>
	.frame {
		display: flex;
		height: 100%;
	}
	.list {
		flex: 0 0 340px;
		min-width: 0;
		border-right: 1px solid var(--line);
	}
	.one {
		flex: 1;
		min-width: 0;
		height: 100%;
	}
	/* Nothing is picked yet. */
	.one > :global(.empty) {
		padding: calc(28px + var(--safe-t)) 28px;
	}
	:global([data-ui='mac']) .list {
		flex-basis: 320px;
	}
	@media (max-width: 1023px) {
		.list,
		:global([data-ui='mac']) .list {
			flex-basis: 280px;
		}
	}
</style>
