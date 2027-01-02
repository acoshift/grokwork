<script lang="ts">
	import { bytes } from '#lib/format.ts';
	import Icon from './Icon.svelte';
	import Thumb from './Thumb.svelte';
	// The files that will go along with a message or a form.
	let { files = $bindable() }: { files: File[] } = $props();
</script>

{#if files.length}
	<ul aria-label="Attached files">
		{#each files as f (f)}
			<li>
				<Thumb file={f} />
				<span class="trunc">{f.name}</span><span class="size">{bytes(f.size)}</span>
				<button type="button" aria-label="Remove {f.name}" onclick={() => (files = files.filter((x) => x !== f))}><Icon name="close" size={14} weight={2.4} /></button>
			</li>
		{/each}
	</ul>
{/if}

<style>
	ul {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
		min-width: 0;
		padding: 0;
		list-style: none;
	}
	li {
		display: flex;
		align-items: center;
		gap: 8px;
		max-width: 100%;
		min-height: 44px;
		padding-left: 6px;
		border-radius: 14px;
		background: var(--fill);
		font-size: 13px;
	}
	.size {
		flex: none;
		color: var(--sec);
	}
	button {
		display: flex;
		align-items: center;
		justify-content: center;
		flex: none;
		width: 44px;
		height: 44px;
		margin-left: -8px;
		border: 0;
		border-radius: 14px;
		background: none;
	}
	:global([data-ui='mac']) li {
		min-height: 34px;
		border-radius: 12px;
	}
	:global([data-ui='mac']) button {
		width: 32px;
		height: 32px;
	}
</style>
