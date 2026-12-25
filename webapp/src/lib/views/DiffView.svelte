<script lang="ts">
	import type { DiffIndex } from '#lib/types.ts';
	import { plural } from '#lib/format.ts';
	import DiffFile from './DiffFile.svelte';
	import { Empty, Icon } from '#lib/ui/index.ts';
	// An index of files; each file's lines load when it comes near the screen.
	let { index, file }: { index: DiffIndex; file: (path: string) => string } = $props();
	let filter = $state('');
	const files = $derived(index.files.filter((f) => f.path.toLowerCase().includes(filter.trim().toLowerCase())));
	const id = (p: string) => 'f-' + encodeURIComponent(p);
</script>

{#if index.files.length}
	<div class="wrap">
		<nav aria-label="Files">
			<div class="sum">{plural(index.files.length, 'file')} <span class="add nums">+{index.totalAdds ?? 0}</span> <span class="del nums">−{index.totalDels ?? 0}</span></div>
			<label><Icon name="search" size={14} /><input type="search" placeholder="Filter files" aria-label="Filter files" bind:value={filter} /></label>
			<ul>
				{#each files as f (f.path)}
					<li>
						<button type="button" title={f.path} onclick={() => document.getElementById(id(f.path))?.scrollIntoView({ block: 'start' })}>
							<span class="name"><bdi>{f.path}</bdi></span>
							{#if f.binary}<span class="sec">binary</span>{:else}<span class="add nums">+{f.adds ?? 0}</span><span class="del nums">−{f.dels ?? 0}</span>{/if}
						</button>
					</li>
				{/each}
			</ul>
			{#if index.truncated}<p>Not every file is listed.</p>{/if}
		</nav>
		<div class="files">
			{#each files as f (f.path)}<DiffFile {f} id={id(f.path)} url={file(f.path)} />{/each}
		</div>
	</div>
{:else}
	<Empty icon="diff" title="No changes" />
{/if}

<style>
	.wrap {
		display: flex;
		flex-direction: column;
		gap: 18px;
	}
	nav {
		min-width: 0;
	}
	.sum {
		padding: 0 4px 10px;
		font-weight: 600;
	}
	label {
		display: flex;
		align-items: center;
		gap: 6px;
		margin-bottom: 8px;
		padding: 0 10px;
		border-radius: 12px;
		background: var(--fill);
		color: var(--sec);
	}
	input {
		flex: 1;
		min-width: 0;
		height: 38px;
		border: 0;
		outline: 0;
		background: none;
		font-size: 16px;
		color: var(--ink);
	}
	label:focus-within {
		outline: 3px solid color-mix(in srgb, var(--blue) 65%, transparent);
	}
	ul {
		max-height: 40dvh;
		padding: 0;
		overflow-y: auto;
		list-style: none;
		border-radius: 18px;
		background: var(--cell);
	}
	button {
		display: flex;
		gap: 8px;
		width: 100%;
		min-height: 40px;
		align-items: center;
		padding: 6px 14px;
		border: 0;
		background: none;
		font-size: 13px;
		text-align: left;
	}
	/* The end of a path says more than its start, so the start is what gets cut. */
	.name {
		flex: 1;
		min-width: 0;
		overflow: hidden;
		direction: rtl;
		text-align: left;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	p {
		padding: 8px 4px;
		color: var(--sec);
	}
	.files {
		display: flex;
		flex-direction: column;
		gap: 14px;
		min-width: 0;
	}
	@media (hover: hover) {
		button:hover {
			background: var(--fill);
		}
	}
	:global([data-ui='mac']) input {
		height: 26px;
		font-size: 13px;
	}
	:global([data-ui='mac']) label {
		border-radius: 6px;
	}
	:global([data-ui='mac']) ul {
		border-radius: 0;
	}
	:global([data-ui='mac']) button {
		min-height: 26px;
		padding: 3px 6px;
		border-radius: 5px;
		font-size: 12px;
	}
	@media (min-width: 1000px) {
		.wrap {
			display: grid;
			grid-template-columns: 250px minmax(0, 1fr);
			align-items: start;
		}
		nav {
			position: sticky;
			top: 16px;
		}
		:global([data-ui='pad']) nav {
			top: 76px;
		}
		ul {
			max-height: calc(100dvh - 210px);
		}
	}
</style>
