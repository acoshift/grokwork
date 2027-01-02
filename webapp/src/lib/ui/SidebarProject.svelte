<script lang="ts">
	import { here, to } from '#lib/nav.ts';
	import { path } from '#lib/api.ts';
	import { projectNav } from '#lib/projects.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ProjectName, ProjectOverview } from '#lib/types.ts';
	import Icon from './Icon.svelte';

	let { p, current }: { p: ProjectName; current: boolean } = $props();

	const slot = $derived('open:' + p.name);
	// svelte-ignore state_referenced_locally
	let open = $state(localStorage.getItem(slot) === '1');
	$effect(() => {
		if (current) open = true;
	});
	function toggle() {
		open = !open;
		if (open) localStorage.setItem(slot, '1');
		else localStorage.removeItem(slot);
	}
	// Which optional pages a project has, and what is open in them, is only worth asking once it is open.
	const overview = new Resource<ProjectOverview>(() => (open ? path('projects', p.name) : null), { live: ['config', 'ship', 'cases', 'schedules', 'deploy'] });
	const at = $derived(here());
	const base = $derived(path('projects', p.name));
	const isAt = (suffix: string) => at === base + suffix || (suffix !== '' && at.startsWith(base + suffix + '/'));
</script>

<div class="folder">
	<a class={['item', { inactive: p.inactive }]} href={to(base)} aria-current={at === base ? 'page' : undefined}>
		<span class="grow trunc">{p.name}</span>
		{#if p.running}<span class="note">{p.running} running</span>{/if}
	</a>
	<button type="button" aria-expanded={open} aria-label="Pages of {p.name}" title="Pages of {p.name}" onclick={toggle}><Icon name={open ? 'down' : 'chev'} size={13} weight={2.2} /></button>
</div>
{#if open}
	{#each projectNav(p.name, overview.data).slice(1) as n (n.suffix)}
		<a class="item sub" href={to(base + n.suffix)} aria-current={isAt(n.suffix) ? 'page' : undefined}><span class="grow">{n.label}</span>{#if n.count}<span class="note">{n.count}</span>{/if}</a>
	{/each}
{/if}

<style>
	.folder {
		display: flex;
		align-items: center;
	}
	.folder .item {
		flex: 1;
		min-width: 0;
	}
	.inactive {
		color: var(--sec);
	}
	button {
		display: flex;
		align-items: center;
		justify-content: center;
		width: 44px;
		height: 44px;
		padding: 0;
		border: 0;
		border-radius: 22px;
		background: none;
		color: var(--sec);
	}
	:global([data-ui='mac']) button {
		width: 28px;
		height: 28px;
	}
	/* The sidebar sets its own .item padding per layout. This has to outrank it. */
	:global(.side) .item.sub {
		padding-left: 30px;
	}
	:global([data-ui='mac'] .side) .item.sub {
		padding-left: 24px;
	}
	@media (hover: hover) {
		button:hover {
			background: var(--pick);
			color: var(--ink);
		}
	}
</style>
