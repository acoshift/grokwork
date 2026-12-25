<script lang="ts">
	import { device } from '#lib/device.svelte.ts';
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
	// Which optional pages a project has is only worth asking once it is open.
	const overview = new Resource<ProjectOverview>(() => (open ? path('projects', p.name) : null), { live: ['config'] });
	const at = $derived(here());
	const base = $derived(path('projects', p.name));
	const isAt = (suffix: string) => at === base + suffix || (suffix !== '' && at.startsWith(base + suffix + '/'));
</script>

<button type="button" class={['item folder', { open, inactive: p.inactive }]} aria-expanded={open} onclick={toggle}>
	<span class="tri"><Icon name={open ? 'down' : 'chev'} size={11} weight={2.6} /></span>
	<Icon name="folder" size={device.mac ? 16 : 19} weight={1.7} />
	<span class="grow trunc">{p.name}</span>
	{#if p.running}<span class="note run">{p.running} running</span>{/if}
</button>
{#if open}
	{#each projectNav(p.name, overview.data) as n (n.suffix)}
		<a class="item sub" href={to(base + n.suffix)} aria-current={isAt(n.suffix) ? 'page' : undefined}>
			<Icon name={n.icon} size={device.mac ? 16 : 18} weight={1.7} /><span class="grow">{n.label}</span>
		</a>
	{/each}
{/if}

<style>
	/* The sidebar sets its own .item padding per layout. These have to outrank it. */
	:global(.side) .item.folder,
	:global([data-ui='mac'] .side) .item.folder {
		gap: 5px;
		padding-left: 4px;
	}
	.inactive {
		color: var(--sec);
	}
	.inactive.open {
		font-weight: 500;
	}
	.open {
		font-weight: 600;
	}
	.tri {
		display: flex;
		color: var(--sec);
	}
	/* Lines the icons up with the project's name. */
	:global(.side) .item.sub {
		padding-left: 44px;
	}
	:global([data-ui='mac'] .side) .item.sub {
		padding-left: 41px;
	}
	.run {
		color: var(--blue);
	}
</style>
