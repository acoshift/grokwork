<script lang="ts">
	import { SvelteSet } from 'svelte/reactivity';
	import { device } from '#lib/device.svelte.ts';
	import type { DiffFile as File, DiffIndex } from '#lib/types.ts';
	import { plural } from '#lib/format.ts';
	import DiffFile from './DiffFile.svelte';
	import { Btn, Empty, Icon } from '#lib/ui/index.ts';
	// An index of files; each file's lines load when it comes near the screen.
	let { index, file, review }: { index: DiffIndex; file: (f: File) => string; review: string } = $props();
	let filter = $state('');
	const files = $derived(index.files.filter((f) => f.path.toLowerCase().includes(filter.trim().toLowerCase())));
	const id = (p: string) => 'f-' + encodeURIComponent(p);
	const at = (p: string) => document.getElementById(id(p));

	// Which files the reader is done with, kept in this browser.
	const slot = $derived('gw-viewed:' + review);
	const viewed = $derived(new SvelteSet<string>(stored(slot)));
	const done = $derived(index.files.filter((f) => viewed.has(f.path)).length);
	function stored(name: string): string[] {
		try {
			return JSON.parse(localStorage.getItem(name) ?? '[]');
		} catch {
			return [];
		}
	}
	function view(p: string, on: boolean) {
		if (on) viewed.add(p);
		else viewed.delete(p);
		localStorage.setItem(slot, JSON.stringify([...viewed]));
	}

	const cards: Record<string, DiffFile | undefined> = $state({});
	let current = $state('');
	let box = $state<HTMLInputElement>();
	function go(p: string) {
		current = p;
		at(p)?.scrollIntoView({ block: 'start' });
	}
	function mark(p: string, on: boolean) {
		view(p, on);
		cards[p]?.fold(on);
	}
	function key(ev: KeyboardEvent) {
		if ((ev.target as Element).closest?.('input, textarea, select, dialog, [popover]')) {
			if (ev.key === 'Escape' && ev.target === box) box?.blur();
			return;
		}
		if (ev.metaKey || ev.ctrlKey || ev.altKey) return;
		const i = files.findIndex((f) => f.path === current);
		if (ev.key === '/') box?.focus();
		else if (ev.key === 'j' && files.length) go(files[Math.min(i + 1, files.length - 1)].path);
		else if (ev.key === 'k' && files.length) go(files[Math.max(i - 1, 0)].path);
		else if (ev.key === 'o' && i >= 0) cards[current]?.fold();
		else if (ev.key === 'v' && i >= 0) {
			const on = !viewed.has(current);
			mark(current, on);
			if (on && files[i + 1]) go(files[i + 1].path);
		} else return;
		ev.preventDefault();
	}
</script>

<svelte:window onkeydown={key} />

{#if index.files.length}
	<div class="wrap">
		<nav aria-label="Files">
			<div class="sum">{plural(index.files.length, 'file')} <span class="add nums">+{index.totalAdds ?? 0}</span> <span class="del nums">−{index.totalDels ?? 0}</span></div>
			<div class="done"><progress max={index.files.length} value={done} aria-label="Files viewed"></progress><span class="nums">{done} of {index.files.length} viewed</span></div>
			<label><Icon name="search" size={14} /><input type="search" placeholder="Filter files" aria-label="Filter files" bind:this={box} bind:value={filter} /></label>
			<ul>
				{#each files as f (f.path)}
					<li>
						<button type="button" title={f.path} class={{ on: f.path === current, viewed: viewed.has(f.path) }} onclick={() => go(f.path)}>
							<span class="name"><bdi>{f.path}</bdi></span>
							{#if f.binary}<span class="sec">binary</span>{:else}<span class="add nums">+{f.adds ?? 0}</span><span class="del nums">−{f.dels ?? 0}</span>{/if}
						</button>
					</li>
				{/each}
			</ul>
			<div class="all">
				<Btn onclick={() => files.forEach((f) => cards[f.path]?.expand())}>Expand all</Btn>
				<Btn onclick={() => files.forEach((f) => cards[f.path]?.fold(true))}>Collapse all</Btn>
			</div>
			{#if device.mac}<p>Keys: j and k move between files, v marks one viewed, o folds it, / filters.</p>{/if}
			{#if index.truncated}<p>Not every file is listed.</p>{/if}
		</nav>
		<div class="files">
			{#each files as f (f.path)}<DiffFile bind:this={cards[f.path]} {f} id={id(f.path)} url={file(f)} viewed={viewed.has(f.path)} onview={(on) => view(f.path, on)} current={f.path === current} />{/each}
		</div>
	</div>
{:else}
	<Empty icon="diff" title="No changes" />
{/if}

<style>
	.wrap {
		display: flex;
		flex-direction: column;
		gap: 22px;
	}
	nav {
		min-width: 0;
	}
	.sum {
		padding-bottom: 8px;
		font-size: 20px;
		line-height: 25px;
		font-weight: 700;
		letter-spacing: -0.01em;
	}
	.done {
		display: flex;
		align-items: center;
		gap: 12px;
		padding-bottom: 14px;
		font-size: var(--sub);
		color: var(--sec);
	}
	progress {
		flex: 1;
		min-width: 0;
		height: 6px;
		appearance: none;
		border: 0;
		border-radius: 3px;
		overflow: hidden;
		background: var(--off);
	}
	progress::-webkit-progress-bar {
		background: var(--off);
	}
	progress::-webkit-progress-value {
		background: var(--ink);
	}
	progress::-moz-progress-bar {
		background: var(--ink);
	}
	.all {
		display: flex;
		gap: 8px;
		padding-top: 12px;
	}
	.on {
		background: var(--fill);
	}
	.viewed .name {
		color: var(--sec);
	}
	label {
		display: flex;
		align-items: center;
		gap: 8px;
		margin-bottom: 8px;
		padding: 0 16px;
		border-radius: 22px;
		background: var(--fill);
		color: var(--sec);
	}
	input {
		flex: 1;
		min-width: 0;
		height: 44px;
		border: 0;
		outline: 0;
		background: none;
		font-size: 17px;
		color: var(--ink);
	}
	label:focus-within {
		outline: 3px solid color-mix(in srgb, var(--run) 65%, transparent);
	}
	ul {
		max-height: 40dvh;
		margin-inline: -12px;
		padding: 0;
		overflow-y: auto;
		list-style: none;
	}
	button {
		display: flex;
		gap: 8px;
		width: 100%;
		min-height: 44px;
		align-items: center;
		padding: 6px 12px;
		border: 0;
		border-radius: 16px;
		background: none;
		font-size: 15px;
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
		padding: 10px 0 0;
		font-size: 13px;
		line-height: 18px;
		color: var(--sec);
	}
	.files {
		display: flex;
		flex-direction: column;
		min-width: 0;
	}
	@media (hover: hover) {
		button:hover {
			background: var(--fill);
		}
	}
	:global([data-ui='mac']) .sum {
		font-size: 17px;
		line-height: 22px;
	}
	:global([data-ui='mac']) input {
		height: 34px;
		font-size: 14px;
	}
	:global([data-ui='mac']) button {
		min-height: 30px;
		padding: 3px 12px;
		border-radius: 15px;
		font-size: 13px;
	}
	@media (min-width: 1000px) {
		.wrap {
			display: grid;
			grid-template-columns: 270px minmax(0, 1fr);
			gap: 32px;
			align-items: start;
		}
		.files {
			--bleed: 0px;
		}
		.files > :global(section:first-child) {
			border-top: 0;
		}
		nav {
			position: sticky;
			top: 76px;
		}
		ul {
			max-height: calc(100dvh - 330px);
		}
	}
</style>
